package positions

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/mock/gomock"

	"github.com/Nikola4667636/template/internal/domain/trip"
)

func TestStartAndShutdownOnlyOnce(t *testing.T) {
	pool, _, _, ticks := testPool(t, 1, 1)
	if err := pool.Start(t.Context(), time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := pool.Start(t.Context(), time.Hour); err == nil {
		t.Fatal("second Start must fail")
	}
	if err := pool.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitValue(t, ticks.stopped)
	if err := pool.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := pool.Start(t.Context(), time.Hour); err == nil {
		t.Fatal("restart after shutdown must fail")
	}
	requireStatus(t, pool.enqueue(t.Context(), staleTrip()), StatusDropped)
}

func TestStartRejectsInvalidInputsWithoutGoroutines(t *testing.T) {
	pool, _, _, _ := testPool(t, 1, 1)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := pool.Start(ctx, time.Second); !errors.Is(err, context.Canceled) {
		t.Fatalf("Start error = %v, want context.Canceled", err)
	}
	if err := pool.Start(t.Context(), 0); err == nil {
		t.Fatal("zero interval must fail")
	}
	if err := pool.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestCancelContextStopsScannerAndWorkers(t *testing.T) {
	pool, _, _, ticks := testPool(t, 2, 2)
	ctx, cancel := context.WithCancel(t.Context())
	if err := pool.Start(ctx, time.Hour); err != nil {
		t.Fatal(err)
	}
	cancel()
	waitValue(t, ticks.stopped)
	waitValue(t, pool.done)
}

func TestShutdownDrainsQueueAfterStoppingScanner(t *testing.T) {
	pool, _, push, ticks := testPool(t, 1, 3)
	first, second := staleTrip(), staleTrip()
	started := make(chan struct{})
	release := make(chan struct{})
	secondDone := make(chan struct{})
	gomock.InOrder(
		push.EXPECT().RequestPosition(gomock.Any(), first.ID, first.DriverID).DoAndReturn(
			func(ctx context.Context, _, _ uuid.UUID) error {
				close(started)
				select {
				case <-release:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			},
		),
		push.EXPECT().RequestPosition(gomock.Any(), second.ID, second.DriverID).DoAndReturn(
			func(context.Context, uuid.UUID, uuid.UUID) error {
				select {
				case <-ticks.stopped:
				default:
					t.Error("second request processed before scanner stopped")
				}
				close(secondDone)
				return nil
			},
		),
	)
	requireStatus(t, pool.enqueue(t.Context(), first), StatusQueued)
	requireStatus(t, pool.enqueue(t.Context(), second), StatusQueued)
	if err := pool.Start(t.Context(), time.Hour); err != nil {
		t.Fatal(err)
	}
	waitValue(t, started)
	finished := make(chan error, 1)
	go func() { finished <- pool.Shutdown(t.Context()) }()
	waitValue(t, ticks.stopped)
	select {
	case err := <-finished:
		t.Fatalf("shutdown returned before draining blocked request: %v", err)
	default:
	}
	close(release)
	waitValue(t, secondDone)
	if err := waitValue(t, finished); err != nil {
		t.Fatal(err)
	}
}

func TestExpiredShutdownContextCancelsInflightRequest(t *testing.T) {
	pool, _, push, ticks := testPool(t, 1, 2, WithRequestTimeout(time.Hour))
	current := staleTrip()
	started := make(chan struct{})
	cancelled := make(chan struct{})
	push.EXPECT().RequestPosition(gomock.Any(), current.ID, current.DriverID).DoAndReturn(
		func(ctx context.Context, _, _ uuid.UUID) error {
			close(started)
			<-ctx.Done()
			close(cancelled)
			return ctx.Err()
		},
	)
	requireStatus(t, pool.enqueue(t.Context(), current), StatusQueued)
	if err := pool.Start(t.Context(), time.Hour); err != nil {
		t.Fatal(err)
	}
	waitValue(t, started)
	shutdownCtx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	if err := pool.Shutdown(shutdownCtx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("shutdown error = %v, want deadline exceeded", err)
	}
	waitValue(t, cancelled)
	waitValue(t, ticks.stopped)
	waitValue(t, pool.done)
}

func TestConcurrentShutdownJoinsOneComponent(t *testing.T) {
	pool, _, _, _ := testPool(t, 2, 2)
	if err := pool.Start(t.Context(), time.Hour); err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 3)
	for range cap(results) {
		go func() { results <- pool.Shutdown(t.Context()) }()
	}
	for range cap(results) {
		if err := waitValue(t, results); err != nil {
			t.Fatal(err)
		}
	}
}

func TestScannerTicksDoNotOverlapAndRecoverAfterError(t *testing.T) {
	pool, repo, push, ticks := testPool(t, 1, 2)
	current := staleTrip()
	firstStarted := make(chan struct{})
	release := make(chan struct{})
	processed := make(chan struct{})
	gomock.InOrder(
		repo.EXPECT().SelectStaleTrips(gomock.Any()).DoAndReturn(func(ctx context.Context) ([]trip.StaleTrip, error) {
			close(firstStarted)
			select {
			case <-release:
				return nil, errors.New("database temporarily unavailable")
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}),
		repo.EXPECT().SelectStaleTrips(gomock.Any()).Return([]trip.StaleTrip{current}, nil),
	)
	push.EXPECT().RequestPosition(gomock.Any(), current.ID, current.DriverID).DoAndReturn(
		func(context.Context, uuid.UUID, uuid.UUID) error { close(processed); return nil },
	)
	if err := pool.Start(t.Context(), time.Hour); err != nil {
		t.Fatal(err)
	}
	ticks.tick(t)
	waitValue(t, firstStarted)
	select {
	case ticks.ticks <- time.Now():
		t.Fatal("scanner accepted another tick before first scan completed")
	default:
	}
	close(release)
	ticks.tick(t)
	waitValue(t, processed)
}

func TestNewRejectsInvalidConfiguration(t *testing.T) {
	pool, repo, push, _ := testPool(t, 1, 1)
	for _, tc := range []struct {
		name      string
		workers   int
		queueSize int
		options   []Option
	}{
		{name: "zero workers", workers: 0, queueSize: 1},
		{name: "negative queue", workers: 1, queueSize: -1},
		{name: "zero request timeout", workers: 1, queueSize: 1, options: []Option{WithRequestTimeout(0)}},
		{name: "missing ticker factory", workers: 1, queueSize: 1, options: []Option{withTickerFactory(nil)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := New(repo, push, tc.workers, tc.queueSize, pool.logger, tc.options...); err == nil {
				t.Fatal("invalid configuration must fail")
			}
		})
	}
	if _, err := New(nil, push, 1, 1, pool.logger); err == nil {
		t.Fatal("missing repository must fail")
	}
	if _, err := New(repo, nil, 1, 1, pool.logger); err == nil {
		t.Fatal("missing gateway must fail")
	}
	if _, err := New(repo, push, 1, 1, nil); err == nil {
		t.Fatal("missing logger must fail")
	}
}

func TestStartRejectsNilTicker(t *testing.T) {
	pool, _, _, _ := testPool(t, 1, 1, withTickerFactory(func(time.Duration) ticker { return nil }))
	if err := pool.Start(t.Context(), time.Hour); err == nil {
		t.Fatal("nil ticker must fail")
	}
}
