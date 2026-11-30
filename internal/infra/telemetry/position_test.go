package telemetry_test

import (
	"errors"
	"testing"

	"github.com/google/uuid"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.uber.org/mock/gomock"

	"github.com/Nikola4667636/template/internal/domain/trip"
	"github.com/Nikola4667636/template/internal/infra/telemetry"
)

func TestPositionObserverAfterCommit(t *testing.T) {
	for _, fail := range []bool{false, true} {
		name := "committed"
		if fail {
			name = "rolled back"
		}
		t.Run(name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			next := NewMockpositionCreator(ctrl)
			canceller := NewMockpositionCanceller(ctrl)
			reader := sdkmetric.NewManualReader()
			provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
			t.Cleanup(func() { _ = provider.Shutdown(t.Context()) })
			observer, err := telemetry.ObservePosition(next, canceller, provider.Meter("test"))
			if err != nil {
				t.Fatal(err)
			}
			params := trip.CreatePositionParams{TripID: uuid.New()}
			position := &trip.Position{ID: 42, TripID: params.TripID}
			var wantErr error
			if fail {
				wantErr = errors.New("commit failed")
				position = nil
			}
			execute := next.EXPECT().Execute(t.Context(), params).Return(position, wantErr)
			if !fail {
				canceller.EXPECT().Cancel(params.TripID).After(execute)
			}
			got, err := observer.Execute(t.Context(), params)
			if got != position || !errors.Is(err, wantErr) {
				t.Fatalf("observer changed result: %v, %v", got, err)
			}
			var data metricdata.ResourceMetrics
			if err := reader.Collect(t.Context(), &data); err != nil {
				t.Fatal(err)
			}
			var count int64
			for _, scope := range data.ScopeMetrics {
				for _, instrument := range scope.Metrics {
					if instrument.Name != "tripgo.positions.saved" {
						continue
					}
					for _, point := range instrument.Data.(metricdata.Sum[int64]).DataPoints {
						count += point.Value
						if point.Attributes.Len() != 0 {
							t.Error("saved positions counter must not have labels")
						}
					}
				}
			}
			wantCount := int64(1)
			if fail {
				wantCount = 0
			}
			if count != wantCount {
				t.Errorf("saved count = %d, want %d", count, wantCount)
			}
		})
	}
}
