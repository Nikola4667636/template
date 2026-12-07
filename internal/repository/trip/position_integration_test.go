//go:build integration

package trip_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	domain "github.com/Nikola4667636/template/internal/domain/trip"
	repository "github.com/Nikola4667636/template/internal/repository/trip"
	createposition "github.com/Nikola4667636/template/internal/usecase/trip/create_position"
	listpositions "github.com/Nikola4667636/template/internal/usecase/trip/list_positions"
)

func TestSavedPositionUsesDatabaseTimestampPrecision(t *testing.T) {
	db := newTestDatabase(t)
	now := databaseNow(t, db)
	for _, zone := range []*time.Location{time.UTC, time.FixedZone("UTC+3", 3*60*60)} {
		t.Run(zone.String(), func(t *testing.T) {
			current := newTrip()
			db.saveTrip(t, current)
			recordedAt := now.Truncate(time.Second).Add(123456789 * time.Nanosecond).In(zone)
			params := domain.CreatePositionParams{
				TripID: current.ID, Coordinates: domain.Coordinates{Latitude: 59.935, Longitude: 30.335}, RecordedAt: recordedAt,
			}
			created, err := createposition.New(db.repo, db.tx, func() time.Time { return now }).Execute(t.Context(), params)
			if err != nil {
				t.Fatalf("save nanosecond position: %v", err)
			}
			wantTime := recordedAt.UTC().Truncate(time.Microsecond)
			if !created.RecordedAt.Equal(wantTime) || created.RecordedAt.Location() != time.UTC {
				t.Fatalf("save result timestamp = %v, want database precision %v in UTC", created.RecordedAt, wantTime)
			}
			route, err := listpositions.New(db.repo).Execute(t.Context(), current.ID)
			if err != nil || len(route.ListTripPositions) != 1 {
				t.Fatalf("get route = %+v, %v; want saved position", route, err)
			}
			stored := route.ListTripPositions[0]
			if stored.ID != created.ID || stored.TripID != created.TripID || stored.Coordinates != created.Coordinates ||
				!stored.RecordedAt.Equal(created.RecordedAt) || stored.RecordedAt.Location() != created.RecordedAt.Location() {
				t.Errorf("get result = %+v, want identical save result %+v", stored, created)
			}
			assertLastPositionAt(t, db, current.ID, created.RecordedAt)
		})
	}
}

func TestSavePositionsMonotonicAndRouteOrder(t *testing.T) {
	db := newTestDatabase(t)
	now := databaseNow(t, db)
	current := newTrip()
	current.StartedAt = now.Add(-time.Hour)
	db.saveTrip(t, current)
	uc := createposition.New(db.repo, db.tx, func() time.Time { return now })
	newest := now.Add(10 * time.Second)
	recordedTimes := []time.Time{newest, now.Add(-time.Minute), newest, now.Add(5 * time.Second)}
	inserted := make([]*domain.Position, 0, len(recordedTimes))
	for _, recordedAt := range recordedTimes {
		params := domain.CreatePositionParams{
			TripID: current.ID, Coordinates: domain.Coordinates{Latitude: 59.935, Longitude: 30.335}, RecordedAt: recordedAt,
		}
		position, err := uc.Execute(t.Context(), params)
		if err != nil {
			t.Fatalf("save position: %v", err)
		}
		if position.ID <= 0 || position.TripID != current.ID || !position.RecordedAt.Equal(recordedAt) {
			t.Fatalf("saved position = %+v, want database ID and submitted fields", position)
		}
		inserted = append(inserted, position)
		assertLastPositionAt(t, db, current.ID, newest)
	}
	otherTrip := newTrip()
	db.saveTrip(t, otherTrip)
	otherPosition := &domain.Position{TripID: otherTrip.ID, RecordedAt: now}
	if err := db.repo.AddPosition(t.Context(), otherPosition); err != nil {
		t.Fatalf("insert another trip position: %v", err)
	}
	route, err := db.repo.GetListTripPositions(t.Context(), current.ID)
	if err != nil {
		t.Fatalf("list route: %v", err)
	}
	want := []*domain.Position{inserted[1], inserted[3], inserted[0], inserted[2]}
	if len(route.ListTripPositions) != len(want) {
		t.Fatalf("route = %+v, want %d positions", route, len(want))
	}
	for i, expected := range want {
		got := route.ListTripPositions[i]
		if got.ID != expected.ID || got.TripID != expected.TripID || got.Coordinates != expected.Coordinates ||
			!got.RecordedAt.Equal(expected.RecordedAt) || got.RecordedAt.Location() != time.UTC {
			t.Errorf("route[%d] = %+v, want %+v in UTC", i, got, expected)
		}
	}
}

func TestSavePositionRollsBackInsertAndTimestamp(t *testing.T) {
	for _, afterUpdate := range []bool{false, true} {
		name := "update fails before write"
		if afterUpdate {
			name = "failure after both writes"
		}
		t.Run(name, func(t *testing.T) {
			db := newTestDatabase(t)
			now := databaseNow(t, db)
			current := newTrip()
			db.saveTrip(t, current)
			params := domain.CreatePositionParams{TripID: current.ID, RecordedAt: now}
			uc := createposition.New(db.repo, db.tx, func() time.Time { return now })
			original, err := uc.Execute(t.Context(), params)
			if err != nil {
				t.Fatalf("save original position: %v", err)
			}
			forcedErr := errors.New("abort position transaction")
			failingRepo := &failingPositionRepository{TripRepository: db.repo, err: forcedErr, afterUpdate: afterUpdate}
			uc = createposition.New(failingRepo, db.tx, func() time.Time { return now })
			params.RecordedAt = now.Add(30 * time.Second)
			result, err := uc.Execute(t.Context(), params)
			if result != nil || !errors.Is(err, forcedErr) {
				t.Fatalf("save position = %+v, %v; want nil and original failure", result, err)
			}
			assertLastPositionAt(t, db, current.ID, now)
			route, err := db.repo.GetListTripPositions(t.Context(), current.ID)
			if err != nil {
				t.Fatalf("list after rollback: %v", err)
			}
			if len(route.ListTripPositions) != 1 || route.ListTripPositions[0].ID != original.ID {
				t.Errorf("positions after rollback = %+v, want only original %+v", route, original)
			}
		})
	}
}

func TestSaveFirstPositionRollbackLeavesNoPositionOrTimestamp(t *testing.T) {
	db := newTestDatabase(t)
	now := databaseNow(t, db)
	current := newTrip()
	db.saveTrip(t, current)
	execPositionTestSQL(t, db, "ALTER TABLE trips ADD CONSTRAINT reject_test_timestamp CHECK (last_position_at IS NULL)")
	uc := createposition.New(db.repo, db.tx, func() time.Time { return now })
	position, err := uc.Execute(t.Context(), domain.CreatePositionParams{TripID: current.ID, RecordedAt: now})
	var pgErr *pgconn.PgError
	if position != nil || !errors.As(err, &pgErr) || pgErr.Code != "23514" {
		t.Fatalf("first position = %+v, %v; want timestamp check constraint failure", position, err)
	}
	stored, err := db.repo.GetByID(t.Context(), current.ID)
	if err != nil || stored.LastPositionAt != nil {
		t.Fatalf("trip after rollback = %+v, %v; want no last_position_at", stored, err)
	}
	route, err := db.repo.GetListTripPositions(t.Context(), current.ID)
	if err != nil || route.ListTripPositions == nil || len(route.ListTripPositions) != 0 {
		t.Fatalf("route after rollback = %+v, %v; want non-nil empty list", route, err)
	}
}

type failingPositionRepository struct {
	*repository.TripRepository
	err         error
	afterUpdate bool
}

func (r *failingPositionRepository) UpdateLastPositionAt(ctx context.Context, position *domain.Position) error {
	if r.afterUpdate {
		if err := r.TripRepository.UpdateLastPositionAt(ctx, position); err != nil {
			return err
		}
	}
	return r.err
}
