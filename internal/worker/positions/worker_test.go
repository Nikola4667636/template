package positions

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/goleak"
	"go.uber.org/mock/gomock"

	"github.com/Nikola4667636/template/internal/domain/trip"
)

func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}

type fakeTicker struct {
	ticks   chan time.Time
	stopped chan struct{}
	once    sync.Once
}

func newFakeTicker() *fakeTicker {
	return &fakeTicker{ticks: make(chan time.Time), stopped: make(chan struct{})}
}

func (t *fakeTicker) C() <-chan time.Time { return t.ticks }
func (t *fakeTicker) Stop()               { t.once.Do(func() { close(t.stopped) }) }

func (t *fakeTicker) tick(test *testing.T) {
	test.Helper()
	select {
	case t.ticks <- time.Now():
	case <-test.Context().Done():
		test.Fatal("test context cancelled while delivering tick")
	case <-time.After(5 * time.Second):
		test.Fatal("scanner did not receive tick")
	}
}

func testPool(t *testing.T, workers, queueSize int, options ...Option) (*WorkerPool, *MocktripRepository, *MockpushGateway, *fakeTicker) {
	t.Helper()
	ctrl := gomock.NewController(t)
	repo := NewMocktripRepository(ctrl)
	push := NewMockpushGateway(ctrl)
	ticks := newFakeTicker()
	options = append([]Option{withTickerFactory(func(time.Duration) ticker { return ticks })}, options...)
	pool, err := New(repo, push, workers, queueSize, slog.New(slog.NewJSONHandler(io.Discard, nil)), options...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := pool.Shutdown(ctx); err != nil {
			t.Errorf("shutdown position workers: %v", err)
		}
	})
	return pool, repo, push, ticks
}

func staleTrip() trip.StaleTrip {
	return trip.StaleTrip{ID: uuid.New(), DriverID: uuid.New()}
}

func waitValue[T any](t *testing.T, values <-chan T) T {
	t.Helper()
	select {
	case value := <-values:
		return value
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for worker synchronization")
		var zero T
		return zero
	}
}

func requireStatus(t *testing.T, actual taskStatus, expected string) {
	t.Helper()
	if actual.Status != expected {
		t.Fatalf("status = %q, want %q", actual.Status, expected)
	}
}

func TestEnqueueDeduplicatesQueuedAndInflightTasks(t *testing.T) {
	pool, repo, push, _ := testPool(t, 1, 2)
	current := staleTrip()
	repo.EXPECT().SelectStaleTrips(gomock.Any()).Return([]trip.StaleTrip{current}, nil).Times(2)
	if err := pool.scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := pool.scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(pool.queue) != 1 {
		t.Fatalf("queue contains %d tasks, want one", len(pool.queue))
	}

	started := make(chan struct{})
	release := make(chan struct{})
	push.EXPECT().RequestPosition(gomock.Any(), current.ID, current.DriverID).DoAndReturn(
		func(ctx context.Context, _, _ uuid.UUID) error {
			close(started)
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	)
	if err := pool.Start(t.Context(), time.Hour); err != nil {
		t.Fatal(err)
	}
	waitValue(t, started)
	requireStatus(t, pool.enqueue(t.Context(), current), StatusDuplicate)
	close(release)
}

func TestCancelBeforeProcessingSkipsPush(t *testing.T) {
	pool, _, _, _ := testPool(t, 1, 2)
	current := staleTrip()
	requireStatus(t, pool.enqueue(t.Context(), current), StatusQueued)
	pool.Cancel(current.ID)
	result, err := pool.process(t.Context(), <-pool.queue)
	if err != nil {
		t.Fatal(err)
	}
	requireStatus(t, result, StatusCancelled)
	pool.Cancel(current.ID)
}

func TestCancelledTaskDoesNotRemoveReplacement(t *testing.T) {
	pool, _, push, _ := testPool(t, 1, 2)
	current := staleTrip()
	requireStatus(t, pool.enqueue(t.Context(), current), StatusQueued)
	old := <-pool.queue
	pool.Cancel(current.ID)
	requireStatus(t, pool.enqueue(t.Context(), current), StatusQueued)
	newTask := <-pool.queue
	result, err := pool.process(t.Context(), old)
	if err != nil {
		t.Fatal(err)
	}
	requireStatus(t, result, StatusCancelled)
	push.EXPECT().RequestPosition(gomock.Any(), current.ID, current.DriverID).Return(nil)
	result, err = pool.process(t.Context(), newTask)
	if err != nil {
		t.Fatal(err)
	}
	requireStatus(t, result, StatusSuccess)
}

func TestInflightCleanupPreservesNewRegistration(t *testing.T) {
	pool, _, push, _ := testPool(t, 1, 2)
	current := staleTrip()
	requireStatus(t, pool.enqueue(t.Context(), current), StatusQueued)
	original := <-pool.queue
	push.EXPECT().RequestPosition(gomock.Any(), current.ID, current.DriverID).DoAndReturn(
		func(context.Context, uuid.UUID, uuid.UUID) error {
			pool.Cancel(current.ID)
			requireStatus(t, pool.enqueue(t.Context(), current), StatusQueued)
			return nil
		},
	)
	if _, err := pool.process(t.Context(), original); err != nil {
		t.Fatal(err)
	}
	requireStatus(t, pool.enqueue(t.Context(), current), StatusDuplicate)
}

func TestFullQueueDropsWithoutRegisteringTrip(t *testing.T) {
	pool, _, _, _ := testPool(t, 1, 1)
	first, second := staleTrip(), staleTrip()
	requireStatus(t, pool.enqueue(t.Context(), first), StatusQueued)
	returned := make(chan taskStatus, 1)
	go func() { returned <- pool.enqueue(t.Context(), second) }()
	requireStatus(t, waitValue(t, returned), StatusDropped)
	<-pool.queue
	pool.Cancel(first.ID)
	requireStatus(t, pool.enqueue(t.Context(), second), StatusQueued)
}

func TestFixedWorkersProcessAllTasks(t *testing.T) {
	const workers, count = 3, 8
	pool, _, push, _ := testPool(t, workers, count)
	started := make(chan struct{}, count)
	release := make(chan struct{})
	var active, maximum atomic.Int64
	push.EXPECT().RequestPosition(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(ctx context.Context, _, _ uuid.UUID) error {
			current := active.Add(1)
			defer active.Add(-1)
			for old := maximum.Load(); current > old && !maximum.CompareAndSwap(old, current); old = maximum.Load() {
			}
			started <- struct{}{}
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	).Times(count)
	for range count {
		requireStatus(t, pool.enqueue(t.Context(), staleTrip()), StatusQueued)
	}
	if err := pool.Start(t.Context(), time.Hour); err != nil {
		t.Fatal(err)
	}
	for range workers {
		waitValue(t, started)
	}
	if actual := maximum.Load(); actual != workers {
		t.Fatalf("maximum parallel requests = %d, want %d", actual, workers)
	}
	close(release)
	if err := pool.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if actual := maximum.Load(); actual > workers {
		t.Fatalf("worker count exceeded: %d", actual)
	}
}

func TestPushFailureDoesNotStopWorker(t *testing.T) {
	pool, _, push, _ := testPool(t, 1, 2)
	first, second := staleTrip(), staleTrip()
	secondProcessed := make(chan struct{})
	gomock.InOrder(
		push.EXPECT().RequestPosition(gomock.Any(), first.ID, first.DriverID).Return(errors.New("push unavailable")),
		push.EXPECT().RequestPosition(gomock.Any(), second.ID, second.DriverID).DoAndReturn(
			func(context.Context, uuid.UUID, uuid.UUID) error { close(secondProcessed); return nil },
		),
	)
	requireStatus(t, pool.enqueue(t.Context(), first), StatusQueued)
	requireStatus(t, pool.enqueue(t.Context(), second), StatusQueued)
	if err := pool.Start(t.Context(), time.Hour); err != nil {
		t.Fatal(err)
	}
	waitValue(t, secondProcessed)
}

func TestProcessProvidesRequestDeadline(t *testing.T) {
	const timeout = 2 * time.Second
	pool, _, push, _ := testPool(t, 1, 1, WithRequestTimeout(timeout))
	current := staleTrip()
	requireStatus(t, pool.enqueue(t.Context(), current), StatusQueued)
	before := time.Now()
	push.EXPECT().RequestPosition(gomock.Any(), current.ID, current.DriverID).DoAndReturn(
		func(ctx context.Context, _, _ uuid.UUID) error {
			deadline, ok := ctx.Deadline()
			if !ok || deadline.Before(before) || deadline.After(time.Now().Add(timeout)) {
				t.Errorf("request deadline = %v, present = %v", deadline, ok)
			}
			return nil
		},
	)
	if _, err := pool.process(t.Context(), <-pool.queue); err != nil {
		t.Fatal(err)
	}
}
