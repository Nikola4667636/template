package rpc

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"testing"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestUnaryServerRecoversAndRecordsMetric(t *testing.T) {
	var output bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&output, nil))
	reader := sdkmetric.NewManualReader()
	meters := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	defer func() { _ = meters.Shutdown(t.Context()) }()
	traces := sdktrace.NewTracerProvider()
	defer func() { _ = traces.Shutdown(t.Context()) }()
	instrument, err := New(logger, meters.Meter("test"), traces.Tracer("test"))
	if err != nil {
		t.Fatal(err)
	}
	const method = "/tripgo.trip.v1.TripService/GetTrip"
	_, err = instrument.UnaryServer(t.Context(), nil, &grpc.UnaryServerInfo{FullMethod: method}, func(context.Context, any) (any, error) {
		panic("failure")
	})
	if status.Code(err) != codes.Internal || status.Convert(err).Message() != "internal error" {
		t.Fatalf("error = %v", err)
	}
	var logEntry map[string]any
	if err := json.Unmarshal(output.Bytes(), &logEntry); err != nil {
		t.Fatal(err)
	}
	if logEntry["level"] != "ERROR" || logEntry["stack"] == "" || logEntry["method"] != method {
		t.Fatalf("log = %v", logEntry)
	}
	var metrics metricdata.ResourceMetrics
	if err := reader.Collect(t.Context(), &metrics); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, scope := range metrics.ScopeMetrics {
		for _, item := range scope.Metrics {
			if item.Name != "rpc.server.duration" {
				continue
			}
			histogram, ok := item.Data.(metricdata.Histogram[float64])
			if !ok {
				continue
			}
			for _, point := range histogram.DataPoints {
				code, ok := point.Attributes.Value("rpc.grpc.status_code")
				if ok && code.AsInt64() == int64(codes.Internal) && point.Count == 1 {
					found = true
				}
			}
		}
	}
	if !found {
		t.Fatal("missing internal error metric")
	}
}
