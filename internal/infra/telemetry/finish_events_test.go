package telemetry_test

import (
	"bytes"
	"errors"
	"log/slog"
	"testing"

	"github.com/google/uuid"
	"go.uber.org/mock/gomock"

	"github.com/Nikola4667636/template/internal/domain/trip"
	"github.com/Nikola4667636/template/internal/infra/telemetry"
)

func TestFinishPublishFailureDoesNotFailTrip(t *testing.T) {
	ctrl := gomock.NewController(t)
	finisher := NewMocktripFinisher(ctrl)
	publisher := NewMockeventPublisher(ctrl)
	streams := NewMocktripStreams(ctrl)
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	id := uuid.New()
	result := &trip.Trip{ID: id}
	ctx := t.Context()
	finished := finisher.EXPECT().Execute(ctx, id).Return(result, nil)
	closed := streams.EXPECT().Finish(id).After(finished)
	publisher.EXPECT().Publish(ctx, result).Return(errors.New("broker unavailable")).After(closed)
	got, err := telemetry.ObserveFinishEvents(finisher, publisher, streams, logger).Execute(ctx, id)
	if err != nil || got != result {
		t.Fatalf("result %v error %v", got, err)
	}
	if logs.Len() == 0 {
		t.Fatal("publish failure was not logged")
	}
}
