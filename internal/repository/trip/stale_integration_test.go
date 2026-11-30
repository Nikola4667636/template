//go:build integration

package trip_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	domain "github.com/Nikola4667636/template/internal/domain/trip"
	repository "github.com/Nikola4667636/template/internal/repository/trip"
)

func TestSelectStaleTripsUsesLastPositionOrStartedAt(t *testing.T) {
	db := newTestDatabase(t)
	now := databaseNow(t, db)
	oldPosition := now.Add(-3 * time.Hour)
	recentPosition := now.Add(-10 * time.Second)
	tests := []struct {
		name          string
		startedAt     time.Time
		lastPosition  *time.Time
		completed     bool
		wantInResults bool
	}{
		{name: "oldest active position", startedAt: now.Add(-5 * time.Hour), lastPosition: &oldPosition, wantInResults: true},
		{name: "without coordinates falls back to started_at", startedAt: now.Add(-2 * time.Hour), wantInResults: true},
		{name: "recent coordinate overrides old start", startedAt: now.Add(-4 * time.Hour), lastPosition: &recentPosition},
		{name: "recent start without coordinates", startedAt: now.Add(-10 * time.Second)},
		{name: "completed old trip", startedAt: now.Add(-6 * time.Hour), lastPosition: &oldPosition, completed: true},
	}
	want := make([]domain.StaleTrip, 0)
	for _, tt := range tests {
		current := newTrip()
		current.StartedAt = tt.startedAt
		db.saveTrip(t, current)
		if tt.lastPosition != nil {
			execPositionTestSQL(t, db, "UPDATE trips SET last_position_at = $1 WHERE id = $2", *tt.lastPosition, current.ID)
		}
		if tt.completed {
			if err := current.Finish(now); err != nil {
				t.Fatalf("finish fixture %q: %v", tt.name, err)
			}
			if err := db.repo.UpdateState(t.Context(), current); err != nil {
				t.Fatalf("persist completed fixture %q: %v", tt.name, err)
			}
		}
		if tt.wantInResults {
			want = append(want, domain.StaleTrip{ID: current.ID, DriverID: current.DriverID})
		}
	}
	got, err := db.repo.SelectStaleTrips(t.Context())
	if err != nil {
		t.Fatalf("SelectStaleTrips: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("stale trips = %+v, want oldest first %+v", got, want)
	}
}

func TestSelectStaleTripsUsesConfiguredDuration(t *testing.T) {
	db := newTestDatabase(t)
	now := databaseNow(t, db)
	current := newTrip()
	current.StartedAt = now.Add(-30 * time.Second)
	db.saveTrip(t, current)
	for _, tt := range []struct {
		name       string
		staleAfter time.Duration
		wantCount  int
	}{
		{name: "ten second threshold", staleAfter: 10 * time.Second, wantCount: 1},
		{name: "minute threshold", staleAfter: time.Minute, wantCount: 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			repo := repository.NewTripRepository(db.pool, db.queryTimeout, tt.staleAfter)
			got, err := repo.SelectStaleTrips(t.Context())
			if err != nil || len(got) != tt.wantCount {
				t.Fatalf("SelectStaleTrips = %+v, %v; want %d trips", got, err, tt.wantCount)
			}
			if tt.wantCount == 1 && got[0].ID != current.ID {
				t.Errorf("trip ID = %s, want %s", got[0].ID, current.ID)
			}
		})
	}
}

func TestSelectStaleTripsEmptyResult(t *testing.T) {
	db := newTestDatabase(t)
	got, err := db.repo.SelectStaleTrips(t.Context())
	if err != nil || len(got) != 0 {
		t.Fatalf("SelectStaleTrips = %+v, %v; want empty list", got, err)
	}
}

func databaseNow(t *testing.T, db *testDatabase) time.Time {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), db.queryTimeout)
	defer cancel()
	var now time.Time
	if err := db.pool.QueryRow(ctx, "SELECT now()").Scan(&now); err != nil {
		t.Fatalf("read database clock: %v", err)
	}
	return now.UTC()
}

func execPositionTestSQL(t *testing.T, db *testDatabase, query string, args ...any) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), db.queryTimeout)
	defer cancel()
	if _, err := db.pool.Exec(ctx, query, args...); err != nil {
		t.Fatalf("prepare position fixture: %v", err)
	}
}

func assertLastPositionAt(t *testing.T, db *testDatabase, id uuid.UUID, want time.Time) {
	t.Helper()
	current, err := db.repo.GetByID(t.Context(), id)
	if err != nil {
		t.Fatalf("read trip: %v", err)
	}
	if current.LastPositionAt == nil || !current.LastPositionAt.Equal(want) || current.LastPositionAt.Location() != time.UTC {
		t.Errorf("last_position_at = %v, want %v in UTC", current.LastPositionAt, want)
	}
}
