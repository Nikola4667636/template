package container

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/Nikola4667636/template/internal/config"
	"github.com/Nikola4667636/template/internal/consumer/tripcommands"
	"github.com/Nikola4667636/template/internal/gateway/push"
	pushapi "github.com/Nikola4667636/template/internal/generated/push/v1"
	grpcserver "github.com/Nikola4667636/template/internal/grpc"
	grpctrip "github.com/Nikola4667636/template/internal/grpc/trip"
	transport "github.com/Nikola4667636/template/internal/http"
	"github.com/Nikola4667636/template/internal/http/health"
	"github.com/Nikola4667636/template/internal/http/middleware"
	"github.com/Nikola4667636/template/internal/http/ready"
	createhandler "github.com/Nikola4667636/template/internal/http/trip/create"
	createpositionhandler "github.com/Nikola4667636/template/internal/http/trip/create_position"
	finishhandler "github.com/Nikola4667636/template/internal/http/trip/finish"
	gethandler "github.com/Nikola4667636/template/internal/http/trip/get"
	listpositionshandler "github.com/Nikola4667636/template/internal/http/trip/list_positions"
	kafkainfra "github.com/Nikola4667636/template/internal/infra/kafka"
	"github.com/Nikola4667636/template/internal/infra/positionstream"
	"github.com/Nikola4667636/template/internal/infra/postgres"
	"github.com/Nikola4667636/template/internal/infra/postgres/transaction"
	"github.com/Nikola4667636/template/internal/infra/rpc"
	"github.com/Nikola4667636/template/internal/infra/telemetry"
	triprepository "github.com/Nikola4667636/template/internal/repository/trip"
	"github.com/Nikola4667636/template/internal/usecase/trip/create"
	createcommand "github.com/Nikola4667636/template/internal/usecase/trip/create_command"
	createposition "github.com/Nikola4667636/template/internal/usecase/trip/create_position"
	"github.com/Nikola4667636/template/internal/usecase/trip/finish"
	"github.com/Nikola4667636/template/internal/usecase/trip/get"
	listpositions "github.com/Nikola4667636/template/internal/usecase/trip/list_positions"
	"github.com/Nikola4667636/template/internal/worker/positions"
)

type Container struct {
	pool                  *pgxpool.Pool
	server                httpServer
	telemetry             *telemetry.Runtime
	positions             positionWorker
	pushTransport         *http.Transport
	grpcServer            httpServer
	pushConn              *grpc.ClientConn
	consumer              *kafkainfra.Consumer
	publisher             *kafkainfra.Publisher
	streams               *positionstream.Hub
	shutdownTimeout       time.Duration
	positionCheckInterval time.Duration
	closeOnce             sync.Once
	closeErr              error
}

type pushGateway interface {
	RequestPosition(context.Context, uuid.UUID, uuid.UUID) error
}

func NewContainer(ctx context.Context, cfg config.Config) (_ *Container, buildErr error) {
	runtime, err := telemetry.New(ctx, &cfg)
	if err != nil {
		return nil, fmt.Errorf("initialize telemetry: %w", err)
	}
	c := &Container{
		telemetry: runtime, shutdownTimeout: cfg.SHUTDOWN_TIMEOUT,
		positionCheckInterval: cfg.POSITION_CHECK_INTERVAL,
	}
	defer func() {
		if buildErr != nil {
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cfg.SHUTDOWN_TIMEOUT)
			defer cancel()
			buildErr = errors.Join(buildErr, c.Close(cleanupCtx))
		}
	}()
	tracer, err := postgres.NewTracer(runtime.Traces, runtime.Meters)
	if err != nil {
		return nil, err
	}
	dbPool, err := postgres.NewPool(ctx, &cfg, tracer)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to postgres: %w", err)
	}
	c.pool = dbPool

	txManager := transaction.NewTxManager(dbPool, cfg.DATABASE_QUERY_TIMEOUT)
	tripRepo := triprepository.NewTripRepository(dbPool, cfg.DATABASE_QUERY_TIMEOUT, cfg.POSITION_STALE_AFTER)
	metrics, err := telemetry.NewTripMetrics(runtime.Meters.Meter("trip-service/trips"), runtime.Logger, tripRepo)
	if err != nil {
		return nil, err
	}
	rawCreateTrip := create.New(tripRepo, txManager, time.Now)
	createTrip := telemetry.ObserveCreate(rawCreateTrip, metrics)
	getTrip := get.New(tripRepo)
	finishObserved := telemetry.ObserveFinish(finish.New(tripRepo, txManager, time.Now), metrics)
	listPositions := listpositions.New(tripRepo)

	logger := runtime.Logger
	brokers := strings.Split(cfg.BROKER_BROKERS, ",")
	for i := range brokers {
		brokers[i] = strings.TrimSpace(brokers[i])
	}
	c.streams = positionstream.New(cfg.SUBSCRIBER_BUFFER_SIZE)
	c.publisher, err = kafkainfra.NewPublisher(brokers, cfg.TRIP_EVENTS_TOPIC, cfg.BROKER_REQUEST_TIMEOUT, runtime.Meters.Meter("trip-service/kafka"), runtime.Traces.Tracer("trip-service/kafka"))
	if err != nil {
		return nil, fmt.Errorf("initialize event publisher: %w", err)
	}
	finishTrip := telemetry.ObserveFinishEvents(finishObserved, c.publisher, c.streams, logger)
	commandUseCase := createcommand.New(tripRepo, txManager, rawCreateTrip, metrics.RecordCreated)
	c.consumer, err = kafkainfra.NewConsumer(brokers, cfg.TRIP_COMMANDS_TOPIC, cfg.TRIP_COMMANDS_DLQ_TOPIC, cfg.CONSUMER_GROUP, cfg.BROKER_REQUEST_TIMEOUT, tripcommands.New(commandUseCase), logger, runtime.Meters.Meter("trip-service/kafka"), runtime.Traces.Tracer("trip-service/kafka"), cfg.CONSUMER_WORKERS)
	if err != nil {
		return nil, fmt.Errorf("initialize command consumer: %w", err)
	}
	rpcMetrics, err := rpc.New(logger, runtime.Meters.Meter("trip-service/grpc"), runtime.Traces.Tracer("trip-service/grpc"))
	if err != nil {
		return nil, fmt.Errorf("initialize grpc telemetry: %w", err)
	}
	var pushClient pushGateway
	if cfg.PUSH_TRANSPORT == "http" {
		pushTransport := http.DefaultTransport.(*http.Transport).Clone()
		pushTransport.DialContext = (&net.Dialer{Timeout: cfg.PUSH_REQUEST_TIMEOUT, KeepAlive: cfg.PUSH_TCP_KEEPALIVE}).DialContext
		pushTransport.TLSHandshakeTimeout = cfg.PUSH_REQUEST_TIMEOUT
		pushTransport.ResponseHeaderTimeout = cfg.PUSH_REQUEST_TIMEOUT
		pushTransport.MaxIdleConnsPerHost = cfg.POSITION_WORKERS
		pushTransport.MaxConnsPerHost = cfg.POSITION_WORKERS
		c.pushTransport = pushTransport
		pushHTTP := &http.Client{Timeout: cfg.PUSH_REQUEST_TIMEOUT, Transport: otelhttp.NewTransport(pushTransport,
			otelhttp.WithTracerProvider(runtime.Traces), otelhttp.WithMeterProvider(metricnoop.NewMeterProvider()),
			otelhttp.WithPropagators(propagation.TraceContext{}), otelhttp.WithSpanNameFormatter(func(_ string, _ *http.Request) string { return "POST /api/v1/push" }))}
		pushClient = push.New(cfg.PUSH_HTTP_URL, pushHTTP, cfg.PUSH_REQUEST_TIMEOUT)
	} else {
		c.pushConn, err = grpc.NewClient(cfg.PUSH_GRPC_ADDR, grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithChainUnaryInterceptor(rpcMetrics.UnaryClient))
		if err != nil {
			return nil, fmt.Errorf("initialize push grpc client: %w", err)
		}
		pushClient = push.NewGRPC(pushapi.NewPushServiceClient(c.pushConn), cfg.PUSH_REQUEST_TIMEOUT)
	}
	c.positions, err = positions.New(tripRepo, pushClient, cfg.POSITION_WORKERS, cfg.POSITION_QUEUE_SIZE, logger,
		positions.WithTelemetry(runtime.Meters.Meter("trip-service/positions"), runtime.Traces.Tracer("trip-service/positions")),
		positions.WithRequestTimeout(cfg.PUSH_REQUEST_TIMEOUT))
	if err != nil {
		return nil, fmt.Errorf("initialize positions worker pool: %w", err)
	}
	createPosition, err := telemetry.ObservePosition(createposition.New(tripRepo, txManager, time.Now), c.positions,
		runtime.Meters.Meter("trip-service/positions"), c.streams)
	if err != nil {
		return nil, err
	}
	createHandler := createhandler.New(createTrip, logger)
	getHandler := gethandler.New(getTrip, logger)
	finishHandler := finishhandler.New(finishTrip, logger)
	healthHandler := health.New()
	readyHandler := ready.New(dbPool, cfg.DATABASE_QUERY_TIMEOUT)
	positionHandler := createpositionhandler.New(createPosition, logger)
	listPositionsHandler := listpositionshandler.New(listPositions, logger)
	httpMetrics, err := middleware.NewHTTPMetrics(runtime.Meters.Meter("trip-service/http"))
	if err != nil {
		return nil, err
	}
	router := transport.NewRouter(
		createHandler, getHandler, finishHandler, healthHandler, readyHandler, positionHandler, listPositionsHandler,
		logger, runtime.Traces, httpMetrics,
	)
	c.server = transport.NewServer(&cfg, router, logger)
	c.grpcServer = grpcserver.New(cfg.GRPC_ADDR, grpctrip.New(createTrip, getTrip, finishTrip, createPosition, listPositions, c.streams), rpcMetrics)
	return c, nil
}

func (c *Container) Run(ctx context.Context) error {
	if err := c.positions.Start(context.WithoutCancel(ctx), c.positionCheckInterval); err != nil {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.shutdownTimeout)
		defer cancel()
		return errors.Join(fmt.Errorf("start positions worker pool: %w", err), c.Close(cleanupCtx))
	}
	if c.consumer != nil {
		if err := c.consumer.Start(context.WithoutCancel(ctx)); err != nil {
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.shutdownTimeout)
			defer cancel()
			return errors.Join(fmt.Errorf("start command consumer: %w", err), c.Close(cleanupCtx))
		}
	}
	c.telemetry.Logger.InfoContext(ctx, "service started")
	errCh := make(chan error, 1)
	go func() { errCh <- c.server.Run(ctx) }()
	var grpcErrCh chan error
	if c.grpcServer != nil {
		grpcErrCh = make(chan error, 1)
		go func() { grpcErrCh <- c.grpcServer.Run(ctx) }()
	}
	var runErr error
	var serverExited bool
	select {
	case runErr = <-errCh:
		serverExited = true
	case runErr = <-grpcErrCh:
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.shutdownTimeout)
	defer cancel()
	// Cleanup can block inside a dependency. Keep the deadline observer separate
	// so Run returns to main, which logs the error and exits the process with 1.
	stopped := make(chan error, 1)
	go func() {
		stopped <- c.shutdown(shutdownCtx, errCh, serverExited)
	}()
	select {
	case shutdownErr := <-stopped:
		if shutdownCtx.Err() != nil {
			return c.shutdownDeadlineError(shutdownCtx)
		}
		if err := errors.Join(runErr, shutdownErr); err != nil {
			return fmt.Errorf("stop application: %w", err)
		}
	case <-shutdownCtx.Done():
		return c.shutdownDeadlineError(shutdownCtx)
	}
	c.telemetry.Logger.InfoContext(shutdownCtx, "service stopped")
	return nil
}

func (c *Container) shutdown(ctx context.Context, errCh <-chan error, serverExited bool) error {
	var grpcDone chan error
	if c.grpcServer != nil {
		if c.streams != nil {
			c.streams.Close()
		}
		grpcDone = make(chan error, 1)
		go func() { grpcDone <- c.grpcServer.Shutdown(ctx) }()
	}
	shutdownErr := c.server.Shutdown(ctx)
	var grpcErr error
	if grpcDone != nil {
		select {
		case grpcErr = <-grpcDone:
		case <-ctx.Done():
			grpcErr = ctx.Err()
		}
	}
	var runErr error
	if !serverExited {
		select {
		case runErr = <-errCh:
		case <-ctx.Done():
			runErr = ctx.Err()
		}
	}
	return errors.Join(runErr, shutdownErr, grpcErr, c.Close(ctx))
}

func (c *Container) shutdownDeadlineError(ctx context.Context) error {
	// The error is logged once by main before os.Exit(1).
	return fmt.Errorf("shutdown budget exceeded (SHUTDOWN_TIMEOUT=%s): %w", c.shutdownTimeout, ctx.Err())
}

func (c *Container) Close(ctx context.Context) error {
	c.closeOnce.Do(func() {
		if c.streams != nil {
			c.streams.Close()
		}
		if c.consumer != nil {
			c.closeErr = errors.Join(c.closeErr, c.consumer.Shutdown(ctx))
		}
		if c.positions != nil {
			c.closeErr = errors.Join(c.closeErr, c.positions.Shutdown(ctx))
		}
		if c.pushConn != nil {
			c.closeErr = errors.Join(c.closeErr, c.pushConn.Close())
		}
		if c.publisher != nil {
			c.closeErr = errors.Join(c.closeErr, c.publisher.Close())
		}
		if c.pushTransport != nil {
			c.pushTransport.CloseIdleConnections()
		}
		if err := c.telemetry.Shutdown(ctx); err != nil {
			c.telemetry.Logger.WarnContext(ctx, "telemetry shutdown incomplete", "error", err)
			c.closeErr = errors.Join(c.closeErr, err)
		}
		if c.pool != nil {
			closed := make(chan struct{})
			go func() { c.pool.Close(); close(closed) }()
			select {
			case <-closed:
			case <-ctx.Done():
				c.closeErr = errors.Join(c.closeErr, ctx.Err())
			}
		}
	})
	return c.closeErr
}
