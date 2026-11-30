package positions

import (
	"time"

	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
)

type settings struct {
	meter          metric.Meter
	tracer         trace.Tracer
	requestTimeout time.Duration
	tickerFactory  func(time.Duration) ticker
}

type Option func(*settings)

func defaultSettings() settings {
	return settings{
		meter:          metricnoop.NewMeterProvider().Meter("tripgo/positions"),
		tracer:         tracenoop.NewTracerProvider().Tracer("tripgo/positions"),
		requestTimeout: time.Second,
		tickerFactory:  newTicker,
	}
}

func WithTelemetry(meter metric.Meter, tracer trace.Tracer) Option {
	return func(s *settings) {
		if meter != nil {
			s.meter = meter
		}
		if tracer != nil {
			s.tracer = tracer
		}
	}
}

func withTickerFactory(factory func(time.Duration) ticker) Option {
	return func(s *settings) {
		s.tickerFactory = factory
	}
}

func WithRequestTimeout(timeout time.Duration) Option {
	return func(s *settings) {
		s.requestTimeout = timeout
	}
}
