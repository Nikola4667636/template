package positions

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/Nikola4667636/template/internal/domain/trip"
)

type task struct {
	trip        trip.StaleTrip
	spanContext trace.SpanContext
}

type taskStatus struct {
	Status string
}

const (
	StatusDuplicate = "duplicate"
	StatusQueued    = "queued"
	StatusDropped   = "dropped"
	StatusCancelled = "cancelled"
	StatusSuccess   = "success"
	StatusError     = "error"
)

type WorkerPool struct {
	repo           tripRepository
	push           pushGateway
	workers        int
	queue          chan *task
	pending        map[uuid.UUID]*task
	logger         *slog.Logger
	requestTimeout time.Duration
	tickerFactory  func(time.Duration) ticker
	telemetry      instruments
	activeWorkers  atomic.Int64

	mu        sync.Mutex
	accepting bool
	workerWG  sync.WaitGroup

	lifecycleMu   sync.Mutex
	started       bool
	stopped       bool
	cancelScanner context.CancelFunc
	cancelWorkers context.CancelFunc
	done          chan struct{}
}

func New(repo tripRepository, push pushGateway, workers, queueSize int, logger *slog.Logger, options ...Option) (*WorkerPool, error) {
	if workers <= 0 || queueSize <= 0 {
		return nil, fmt.Errorf("position workers and queue size must be positive")
	}
	if repo == nil || push == nil || logger == nil {
		return nil, fmt.Errorf("position worker dependencies must be provided")
	}

	settings := defaultSettings()
	for _, option := range options {
		option(&settings)
	}
	if settings.requestTimeout <= 0 || settings.tickerFactory == nil {
		return nil, fmt.Errorf("position request timeout must be positive and ticker factory must be provided")
	}

	p := &WorkerPool{
		repo:           repo,
		push:           push,
		workers:        workers,
		queue:          make(chan *task, queueSize),
		pending:        make(map[uuid.UUID]*task),
		logger:         logger,
		requestTimeout: settings.requestTimeout,
		tickerFactory:  settings.tickerFactory,
		accepting:      true,
		done:           make(chan struct{}),
	}
	if err := p.initTelemetry(settings); err != nil {
		return nil, err
	}
	return p, nil
}

func (p *WorkerPool) enqueue(ctx context.Context, staleTrip trip.StaleTrip) taskStatus {
	p.mu.Lock()
	defer p.mu.Unlock()

	if !p.accepting {
		return taskStatus{Status: StatusDropped}
	}
	if _, exists := p.pending[staleTrip.ID]; exists {
		return taskStatus{Status: StatusDuplicate}
	}

	newTask := &task{trip: staleTrip, spanContext: trace.SpanContextFromContext(ctx)}
	p.pending[staleTrip.ID] = newTask
	select {
	case p.queue <- newTask:
		return taskStatus{Status: StatusQueued}
	default:
		delete(p.pending, staleTrip.ID)
		return taskStatus{Status: StatusDropped}
	}
}

// Cancel invalidates a queued task after a coordinate transaction commits.
// A task already claimed by a worker is allowed to finish its current request.
func (p *WorkerPool) Cancel(tripID uuid.UUID) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.pending, tripID)
}

func (p *WorkerPool) process(ctx context.Context, queuedTask *task) (status taskStatus, err error) {
	options := []trace.SpanStartOption{
		trace.WithNewRoot(),
		trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithAttributes(attribute.String("trip_id", queuedTask.trip.ID.String())),
	}
	if queuedTask.spanContext.IsValid() {
		options = append(options, trace.WithLinks(trace.Link{SpanContext: queuedTask.spanContext}))
	}
	ctx, span := p.telemetry.tracer.Start(ctx, "positions.request", options...)
	defer span.End()
	var startedAt time.Time
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("panic during position task: %v", recovered)
			status = taskStatus{Status: StatusError}
			p.telemetry.recordResult(ctx, StatusError)
			if !startedAt.IsZero() {
				p.telemetry.recordDuration(ctx, time.Since(startedAt), StatusError)
			}
			span.RecordError(err)
			span.SetStatus(codes.Error, "position task panicked")
			span.SetAttributes(attribute.String("result", StatusError))
			p.logger.ErrorContext(ctx, "position task panicked", "trip_id", queuedTask.trip.ID,
				"error", err, "stack", string(debug.Stack()))
		}
	}()

	p.mu.Lock()
	actual := p.pending[queuedTask.trip.ID] == queuedTask
	p.mu.Unlock()
	if !actual {
		p.telemetry.recordResult(ctx, StatusCancelled)
		span.SetAttributes(attribute.String("result", StatusCancelled))
		return taskStatus{Status: StatusCancelled}, nil
	}
	defer p.removePending(queuedTask)

	requestCtx, cancel := context.WithTimeout(ctx, p.requestTimeout)
	defer cancel()
	startedAt = time.Now()
	p.activeWorkers.Add(1)
	defer p.activeWorkers.Add(-1)
	err = p.push.RequestPosition(requestCtx, queuedTask.trip.ID, queuedTask.trip.DriverID)

	result := StatusSuccess
	if err != nil {
		result = StatusError
		span.RecordError(err)
		span.SetStatus(codes.Error, "push position request failed")
	}
	p.telemetry.recordResult(ctx, result)
	p.telemetry.recordDuration(ctx, time.Since(startedAt), result)
	span.SetAttributes(attribute.String("result", result))
	if err != nil {
		p.logger.WarnContext(ctx, "position request failed", "trip_id", queuedTask.trip.ID, "error", err)
		return taskStatus{Status: result}, fmt.Errorf("request position: %w", err)
	}
	return taskStatus{Status: result}, nil
}

func (p *WorkerPool) removePending(queuedTask *task) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pending[queuedTask.trip.ID] == queuedTask {
		delete(p.pending, queuedTask.trip.ID)
	}
}

func (p *WorkerPool) runWorker(ctx context.Context) {
	for {
		// Do not start another external request after the shutdown budget expires.
		if ctx.Err() != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case nextTask, ok := <-p.queue:
			if !ok {
				return
			}
			// process records the outcome and logs failures in its task span.
			_, _ = p.process(ctx, nextTask)
		}
	}
}
