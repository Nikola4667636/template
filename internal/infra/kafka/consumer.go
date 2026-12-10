//go:generate go tool mockgen -source ${GOFILE} -destination mocks_consumer_test.go -package ${GOPACKAGE}
package kafka

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"

	kafkago "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

type commandHandler interface {
	Execute(context.Context, []byte, []byte) (string, error)
}

type Consumer struct {
	brokers             []string
	topic, dlq, groupID string
	timeout             time.Duration
	handler             commandHandler
	logger              *slog.Logger
	tracer              trace.Tracer
	consumed            metric.Int64Counter
	duration            metric.Float64Histogram
	writer              messageWriter
	mu                  sync.Mutex
	lag                 map[int]int64
	readers             map[int]*kafkago.Reader
	inflight            map[int]bool
	workers             chan struct{}
	cancel              context.CancelFunc
	cancelWork          context.CancelFunc
	done                chan struct{}
}

func NewConsumer(brokers []string, topic, dlq, group string, timeout time.Duration, handler commandHandler, logger *slog.Logger, meter metric.Meter, tracer trace.Tracer, limits ...int) (*Consumer, error) {
	counts, err := meter.Int64Counter("tripgo.commands.consumed")
	if err != nil {
		return nil, err
	}
	duration, err := meter.Float64Histogram("messaging.publish.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, err
	}
	lag, err := meter.Int64ObservableGauge("tripgo.consumer.lag")
	if err != nil {
		return nil, err
	}
	limit := 4
	if len(limits) > 0 {
		limit = limits[0]
	}
	if limit <= 0 {
		return nil, fmt.Errorf("consumer workers must be greater than zero")
	}
	c := &Consumer{brokers: brokers, topic: topic, dlq: dlq, groupID: group, timeout: timeout, handler: handler, logger: logger, tracer: tracer, consumed: counts, duration: duration, lag: make(map[int]int64), readers: make(map[int]*kafkago.Reader), inflight: make(map[int]bool), workers: make(chan struct{}, limit), done: make(chan struct{}), writer: &kafkago.Writer{Addr: kafkago.TCP(brokers...), Balancer: &kafkago.Hash{}, RequiredAcks: kafkago.RequireAll, MaxAttempts: 1, ReadTimeout: timeout, WriteTimeout: timeout}}
	_, err = meter.RegisterCallback(func(ctx context.Context, obs metric.Observer) error {
		c.mu.Lock()
		readers := make(map[int]*kafkago.Reader, len(c.readers))
		for partition, reader := range c.readers {
			readers[partition] = reader
		}
		c.mu.Unlock()
		for partition, reader := range readers {
			readCtx, cancel := context.WithTimeout(ctx, c.timeout)
			lag, err := reader.ReadLag(readCtx)
			cancel()
			if err == nil {
				c.mu.Lock()
				if c.readers[partition] == reader {
					if c.inflight[partition] {
						lag++
					}
					c.lag[partition] = lag
				}
				c.mu.Unlock()
			}
		}
		c.mu.Lock()
		var total int64
		for _, n := range c.lag {
			total += n
		}
		c.mu.Unlock()
		obs.ObserveInt64(lag, total)
		return nil
	}, lag)
	if err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Consumer) Start(ctx context.Context) error {
	group, err := kafkago.NewConsumerGroup(kafkago.ConsumerGroupConfig{ID: c.groupID, Brokers: c.brokers, Topics: []string{c.topic}, StartOffset: kafkago.FirstOffset, Timeout: c.timeout, Dialer: &kafkago.Dialer{Timeout: c.timeout}})
	if err != nil {
		return fmt.Errorf("start consumer group: %w", err)
	}
	readCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	workCtx, cancelWork := context.WithCancel(context.WithoutCancel(ctx))
	c.cancel, c.cancelWork = cancel, cancelWork
	go func() {
		defer close(c.done)
		defer cancelWork()
		defer group.Close()
		c.logger.InfoContext(ctx, "command consumer started")
		defer c.logger.InfoContext(ctx, "command consumer stopped")
		for {
			generation, err := group.Next(readCtx)
			if err != nil {
				if readCtx.Err() != nil {
					return
				}
				c.logger.WarnContext(readCtx, "consumer group unavailable", "error", err)
				continue
			}
			for _, assignment := range generation.Assignments[c.topic] {
				assignment := assignment
				generation.Start(func(generationCtx context.Context) { c.readPartition(generationCtx, workCtx, generation, assignment) })
			}
		}
	}()
	return nil
}

func (c *Consumer) readPartition(fetchCtx, workCtx context.Context, generation *kafkago.Generation, assignment kafkago.PartitionAssignment) {
	wait := c.timeout / 2
	if wait <= 0 {
		wait = c.timeout
	}
	reader := kafkago.NewReader(kafkago.ReaderConfig{Brokers: c.brokers, Topic: c.topic, Partition: assignment.ID, Dialer: &kafkago.Dialer{Timeout: c.timeout}, MaxWait: wait, ReadBatchTimeout: wait})
	defer reader.Close()
	c.mu.Lock()
	c.readers[assignment.ID] = reader
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		if c.readers[assignment.ID] == reader {
			delete(c.readers, assignment.ID)
			delete(c.lag, assignment.ID)
			delete(c.inflight, assignment.ID)
		}
		c.mu.Unlock()
	}()
	if err := reader.SetOffset(assignment.Offset); err != nil {
		c.logger.ErrorContext(fetchCtx, "set partition offset failed", "error", err)
		return
	}
	for {
		message, err := reader.FetchMessage(fetchCtx)
		if err != nil {
			if fetchCtx.Err() == nil {
				c.logger.WarnContext(fetchCtx, "read command failed", "error", err)
			}
			return
		}
		c.setLag(message.Partition, message.HighWaterMark-message.Offset)
		c.mu.Lock()
		c.inflight[message.Partition] = true
		c.mu.Unlock()
		select {
		case c.workers <- struct{}{}:
		case <-fetchCtx.Done():
			return
		}
		err = c.process(workCtx, message)
		<-c.workers
		if err != nil {
			c.logger.ErrorContext(workCtx, "command not acknowledged", "partition", message.Partition, "offset", message.Offset, "error", err)
			return
		}
		if err := generation.CommitOffsets(map[string]map[int]int64{message.Topic: {message.Partition: message.Offset + 1}}); err != nil {
			c.logger.ErrorContext(workCtx, "commit command offset failed", "error", err)
			return
		}
		c.mu.Lock()
		c.inflight[message.Partition] = false
		c.mu.Unlock()
		c.setLag(message.Partition, message.HighWaterMark-message.Offset-1)
	}
}

func (c *Consumer) setLag(partition int, lag int64) {
	if lag < 0 {
		lag = 0
	}
	c.mu.Lock()
	c.lag[partition] = lag
	c.mu.Unlock()
}

func (c *Consumer) process(ctx context.Context, message kafkago.Message) error {
	carrier := propagation.MapCarrier{}
	for _, header := range message.Headers {
		carrier[header.Key] = string(header.Value)
	}
	ctx = propagation.TraceContext{}.Extract(ctx, carrier)
	ctx, span := c.tracer.Start(ctx, "consume "+message.Topic, trace.WithSpanKind(trace.SpanKindConsumer), trace.WithAttributes(attribute.String("messaging.destination.name", message.Topic)))
	defer span.End()
	workCtx, cancelWork := context.WithTimeout(ctx, c.timeout)
	result, err := c.handler.Execute(workCtx, message.Value, message.Key)
	cancelWork()
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "command failed")
		dlqCtx, cancelDLQ := context.WithTimeout(ctx, c.timeout)
		writeErr := c.publishDLQ(dlqCtx, message, result, err)
		cancelDLQ()
		if writeErr != nil {
			return writeErr
		}
		c.logger.ErrorContext(ctx, "command sent to DLQ", "reason", result, "partition", message.Partition, "offset", message.Offset, "error", err)
		result = "dlq"
	}
	c.consumed.Add(ctx, 1, metric.WithAttributes(attribute.String("result", result)))
	return nil
}

func (c *Consumer) publishDLQ(ctx context.Context, original kafkago.Message, reason string, cause error) error {
	ctx, span := c.tracer.Start(ctx, "publish "+c.dlq, trace.WithSpanKind(trace.SpanKindProducer), trace.WithAttributes(attribute.String("messaging.destination.name", c.dlq)))
	defer span.End()
	started := time.Now()
	defer func() {
		c.duration.Record(ctx, time.Since(started).Seconds(), metric.WithAttributes(attribute.String("messaging.destination.name", c.dlq)))
	}()
	message := kafkago.Message{Topic: c.dlq, Key: original.Key, Value: original.Value, Headers: append([]kafkago.Header(nil), original.Headers...)}
	message.Headers = append(message.Headers,
		kafkago.Header{Key: "dlq.reason", Value: []byte(reason)}, kafkago.Header{Key: "dlq.error", Value: []byte(cause.Error())},
		kafkago.Header{Key: "dlq.original_topic", Value: []byte(original.Topic)}, kafkago.Header{Key: "dlq.original_partition", Value: []byte(strconv.Itoa(original.Partition))},
		kafkago.Header{Key: "dlq.original_offset", Value: []byte(strconv.FormatInt(original.Offset, 10))}, kafkago.Header{Key: "dlq.occurred_at", Value: []byte(time.Now().UTC().Format(time.RFC3339Nano))})
	if err := c.writer.WriteMessages(ctx, message); err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "DLQ publish failed")
		return fmt.Errorf("publish DLQ: %w", err)
	}
	return nil
}

func (c *Consumer) Shutdown(ctx context.Context) error {
	if c.cancel == nil {
		return c.writer.Close()
	}
	c.cancel()
	select {
	case <-c.done:
		return c.writer.Close()
	case <-ctx.Done():
		c.cancelWork()
		return fmt.Errorf("stop consumer: %w", ctx.Err())
	}
}
