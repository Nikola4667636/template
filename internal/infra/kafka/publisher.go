package kafka

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	kafkago "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"github.com/Nikola4667636/template/internal/domain/trip"
)

type Publisher struct {
	writer   messageWriter
	topic    string
	timeout  time.Duration
	tracer   trace.Tracer
	duration metric.Float64Histogram
	events   metric.Int64Counter
}

type completedEvent struct {
	EventID    string    `json:"event_id"`
	EventType  string    `json:"event_type"`
	TripID     uuid.UUID `json:"trip_id"`
	UserID     uuid.UUID `json:"user_id"`
	DriverID   uuid.UUID `json:"driver_id"`
	Price      int64     `json:"price"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	OccurredAt time.Time `json:"occurred_at"`
}

func NewPublisher(brokers []string, topic string, timeout time.Duration, meter metric.Meter, tracer trace.Tracer) (*Publisher, error) {
	duration, err := meter.Float64Histogram("messaging.publish.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, err
	}
	events, err := meter.Int64Counter("tripgo.events.published")
	if err != nil {
		return nil, err
	}
	return &Publisher{writer: &kafkago.Writer{Addr: kafkago.TCP(brokers...), Balancer: &kafkago.Hash{}, RequiredAcks: kafkago.RequireAll, MaxAttempts: 1, ReadTimeout: timeout, WriteTimeout: timeout}, topic: topic, timeout: timeout, tracer: tracer, duration: duration, events: events}, nil
}

func (p *Publisher) Publish(ctx context.Context, completed *trip.Trip) error {
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	ctx, span := p.tracer.Start(ctx, "publish "+p.topic, trace.WithSpanKind(trace.SpanKindProducer), trace.WithAttributes(attribute.String("messaging.destination.name", p.topic)))
	defer span.End()
	start := time.Now()
	result := "error"
	defer func() {
		p.duration.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(attribute.String("messaging.destination.name", p.topic)))
		p.events.Add(ctx, 1, metric.WithAttributes(attribute.String("event_type", "trip.completed"), attribute.String("result", result)))
	}()
	if completed == nil || completed.FinishedAt == nil {
		return fmt.Errorf("completed trip has no finish time")
	}
	event := completedEvent{EventID: uuid.NewString(), EventType: "trip.completed", TripID: completed.ID, UserID: completed.UserID, DriverID: completed.DriverID, Price: completed.Price, StartedAt: completed.StartedAt.UTC(), FinishedAt: completed.FinishedAt.UTC(), OccurredAt: time.Now().UTC()}
	payload, err := json.Marshal(event)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "encode event")
		return fmt.Errorf("encode completed event: %w", err)
	}
	message := kafkago.Message{Topic: p.topic, Key: []byte(completed.ID.String()), Value: payload, Headers: []kafkago.Header{{Key: "event_type", Value: []byte(event.EventType)}, {Key: "event_id", Value: []byte(event.EventID)}, {Key: "content-type", Value: []byte("application/json")}}}
	carrier := propagation.MapCarrier{}
	propagation.TraceContext{}.Inject(ctx, carrier)
	for key, value := range carrier {
		message.Headers = append(message.Headers, kafkago.Header{Key: key, Value: []byte(value)})
	}
	if err := p.writer.WriteMessages(ctx, message); err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "publish failed")
		return fmt.Errorf("publish completed event: %w", err)
	}
	result = "ok"
	return nil
}

func (p *Publisher) Close() error { return p.writer.Close() }
