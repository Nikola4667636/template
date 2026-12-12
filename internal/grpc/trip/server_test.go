package trip

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	domain "github.com/Nikola4667636/template/internal/domain/trip"
	api "github.com/Nikola4667636/template/internal/generated/trip/v1"
	"github.com/Nikola4667636/template/internal/grpc/trip/common"
)

func TestMethodsAndErrorMapping(t *testing.T) {
	failures := []struct {
		name string
		err  error
		code codes.Code
	}{
		{"success", nil, codes.OK},
		{"validation", &domain.ValidationError{Field: "price", Reason: "invalid"}, codes.InvalidArgument},
		{"not_found", domain.ErrTripNotFound, codes.NotFound},
		{"completed", domain.ErrTripCompleted, codes.FailedPrecondition},
		{"busy", domain.ErrDriverBusy, codes.AlreadyExists},
		{"internal", errors.New("private database details"), codes.Internal},
	}
	for _, method := range []string{"create", "get", "finish", "add", "list"} {
		for _, failure := range failures {
			t.Run(method+"/"+failure.name, func(t *testing.T) {
				ctrl := gomock.NewController(t)
				create := NewMockcreator(ctrl)
				get := NewMockgetter(ctrl)
				finish := NewMockgetter(ctrl)
				add := NewMockpositionCreator(ctrl)
				list := NewMockpositionLister(ctrl)
				s := New(create, get, finish, add, list, nil)
				id, userID, driverID := uuid.New(), uuid.New(), uuid.New()
				at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
				result := &domain.Trip{ID: id, UserID: userID, DriverID: driverID, Status: domain.TripStatusActive, StartedAt: at}
				point := &domain.Position{ID: 1, TripID: id, RecordedAt: at}
				ctx := t.Context()
				var err error
				switch method {
				case "create":
					create.EXPECT().Execute(ctx, gomock.Any()).Return(result, failure.err)
					_, err = s.CreateTrip(ctx, &api.CreateTripRequest{UserId: userID.String(), DriverId: driverID.String(), StartPoint: &api.Coordinates{}, EndPoint: &api.Coordinates{}})
				case "get":
					get.EXPECT().Execute(ctx, id).Return(result, failure.err)
					_, err = s.GetTrip(ctx, &api.GetTripRequest{TripId: id.String()})
				case "finish":
					finish.EXPECT().Execute(ctx, id).Return(result, failure.err)
					_, err = s.FinishTrip(ctx, &api.FinishTripRequest{TripId: id.String()})
				case "add":
					add.EXPECT().Execute(ctx, gomock.Any()).Return(point, failure.err)
					_, err = s.AddPosition(ctx, &api.AddPositionRequest{TripId: id.String(), Coordinates: &api.Coordinates{}, RecordedAt: timestamppb.New(at)})
				case "list":
					list.EXPECT().Execute(ctx, id).Return(&domain.TripRoute{ListTripPositions: []domain.Position{*point}}, failure.err)
					_, err = s.ListPositions(ctx, &api.ListPositionsRequest{TripId: id.String()})
				}
				if status.Code(err) != failure.code {
					t.Fatalf("code = %s, error = %v", status.Code(err), err)
				}
				if failure.code == codes.Internal && strings.Contains(status.Convert(err).Message(), "private") {
					t.Fatal("internal error leaked")
				}
			})
		}
	}
}

func TestConversionsAndMissingFields(t *testing.T) {
	if common.TripToAPI(nil) != nil || common.PositionToAPI(nil) != nil {
		t.Fatal("nil conversion")
	}
	if common.TripToAPI(&domain.Trip{}).StartedAt != nil || common.PositionToAPI(&domain.Position{}).RecordedAt != nil {
		t.Fatal("zero time conversion")
	}
	if _, err := common.Timestamp(nil, "recorded_at"); err == nil {
		t.Fatal("nil timestamp accepted")
	}
	if _, err := common.Timestamp(&timestamppb.Timestamp{Seconds: 253402300800}, "recorded_at"); err == nil {
		t.Fatal("invalid timestamp accepted")
	}
	if _, err := common.Coordinates(nil, "coordinates"); err == nil {
		t.Fatal("nil coordinates accepted")
	}
	if _, err := common.ParseID("bad", "trip_id"); err == nil {
		t.Fatal("invalid ID accepted")
	}
}
