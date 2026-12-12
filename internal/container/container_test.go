package container

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.uber.org/mock/gomock"

	"github.com/Nikola4667636/template/internal/infra/telemetry"
)

func testContainer(t *testing.T) (*Container, *MockhttpServer, *MockpositionWorker) {
	t.Helper()
	ctrl := gomock.NewController(t)
	server := NewMockhttpServer(ctrl)
	worker := NewMockpositionWorker(ctrl)
	return &Container{
		server: server, positions: worker,
		telemetry: &telemetry.Runtime{
			Logger: slog.New(slog.NewJSONHandler(io.Discard, nil)),
			Traces: sdktrace.NewTracerProvider(), Meters: sdkmetric.NewMeterProvider(),
		},
		shutdownTimeout: time.Second, positionCheckInterval: 30 * time.Second,
	}, server, worker
}

func TestRunDrainsHTTPBeforeWorkers(t *testing.T) {
	app, server, worker := testContainer(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := make(chan struct{})
	stopped := make(chan struct{})
	var shutdownContext context.Context
	start := worker.EXPECT().Start(gomock.Any(), 30*time.Second).DoAndReturn(func(ctx context.Context, _ time.Duration) error {
		if ctx.Done() != nil {
			t.Error("signal context must not cancel workers before HTTP drains")
		}
		return nil
	})
	server.EXPECT().Run(gomock.Any()).After(start).DoAndReturn(func(context.Context) error {
		close(started)
		<-stopped
		return nil
	})
	httpStop := server.EXPECT().Shutdown(gomock.Any()).DoAndReturn(func(ctx context.Context) error {
		if ctx.Err() != nil {
			t.Error("shutdown must have an independent live context")
		}
		if _, ok := ctx.Deadline(); !ok {
			t.Error("shutdown has no deadline")
		}
		shutdownContext = ctx
		close(stopped)
		return nil
	})
	worker.EXPECT().Shutdown(gomock.Any()).After(httpStop).DoAndReturn(func(ctx context.Context) error {
		if ctx != shutdownContext {
			t.Error("HTTP and worker pool must share one shutdown budget")
		}
		return nil
	})
	done := make(chan error, 1)
	go func() { done <- app.Run(ctx) }()
	<-started
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("container did not stop")
	}
	if err := app.Close(t.Context()); err != nil {
		t.Errorf("repeated close: %v", err)
	}
}

func TestRunCleansUpAfterWorkerStartFailure(t *testing.T) {
	app, _, worker := testContainer(t)
	wantErr := errors.New("ticker could not start")
	start := worker.EXPECT().Start(gomock.Any(), gomock.Any()).Return(wantErr)
	worker.EXPECT().Shutdown(gomock.Any()).After(start).Return(nil)
	if err := app.Run(t.Context()); !errors.Is(err, wantErr) {
		t.Fatalf("run error = %v, want start failure", err)
	}
}

func TestRunCleansUpAfterHTTPFailure(t *testing.T) {
	app, server, worker := testContainer(t)
	wantErr := errors.New("listen failed")
	worker.EXPECT().Start(gomock.Any(), gomock.Any()).Return(nil)
	server.EXPECT().Run(gomock.Any()).Return(wantErr)
	httpStop := server.EXPECT().Shutdown(gomock.Any()).Return(nil)
	worker.EXPECT().Shutdown(gomock.Any()).After(httpStop).Return(nil)
	if err := app.Run(t.Context()); !errors.Is(err, wantErr) {
		t.Fatalf("run error = %v, want HTTP failure", err)
	}
}

func TestRunReturnsOnShutdownDeadlineWhenDependencyBlocks(t *testing.T) {
	for _, test := range []struct {
		name      string
		blockHTTP bool
	}{
		{name: "HTTPShutdown", blockHTTP: true},
		{name: "WorkerShutdown"},
	} {
		t.Run(test.name, func(t *testing.T) {
			app, server, worker := testContainer(t)
			app.shutdownTimeout = 100 * time.Millisecond
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			started := make(chan struct{})
			serverStopped := make(chan struct{})
			serverExited := make(chan struct{})
			blocked := make(chan context.Context, 1)
			release := make(chan struct{})
			dependencyReturned := make(chan struct{})
			workerReturned := make(chan struct{})
			runDone := make(chan struct{})
			var shutdownContext context.Context
			block := func(ctx context.Context) {
				blocked <- ctx
				// Deliberately ignore ctx to simulate an uncooperative dependency.
				<-release
				close(dependencyReturned)
			}
			worker.EXPECT().Start(gomock.Any(), gomock.Any()).Return(nil)
			server.EXPECT().Run(gomock.Any()).DoAndReturn(func(context.Context) error {
				defer close(serverExited)
				close(started)
				<-serverStopped
				return nil
			})
			httpStop := server.EXPECT().Shutdown(gomock.Any()).DoAndReturn(func(ctx context.Context) error {
				shutdownContext = ctx
				close(serverStopped)
				if test.blockHTTP {
					block(ctx)
				}
				return nil
			})
			worker.EXPECT().Shutdown(gomock.Any()).After(httpStop).DoAndReturn(func(ctx context.Context) error {
				defer close(workerReturned)
				if ctx != shutdownContext {
					t.Error("HTTP and worker pool must share one shutdown budget")
				}
				if !test.blockHTTP {
					block(ctx)
				}
				return nil
			})
			done := make(chan error, 1)
			go func() {
				defer close(runDone)
				done <- app.Run(ctx)
			}()
			defer func() {
				close(release)
				cancel()
				select {
				case <-runDone:
				case <-time.After(5 * time.Second):
					t.Error("Run did not finish after releasing the dependency")
				}
				select {
				case <-workerReturned:
				case <-time.After(5 * time.Second):
					t.Error("worker cleanup did not finish")
				}
				closed := make(chan struct{})
				go func() {
					_ = app.Close(context.Background())
					close(closed)
				}()
				select {
				case <-closed:
				case <-time.After(5 * time.Second):
					t.Error("resource cleanup did not finish")
				}
				select {
				case <-serverExited:
				case <-time.After(5 * time.Second):
					t.Error("HTTP goroutine did not finish")
				}
			}()
			select {
			case <-started:
			case <-time.After(5 * time.Second):
				t.Fatal("HTTP server did not start")
			}
			cancel()
			var blockedContext context.Context
			select {
			case blockedContext = <-blocked:
			case <-time.After(5 * time.Second):
				t.Fatal("shutdown did not reach the blocking dependency")
			}
			select {
			case err := <-done:
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("run error = %v, want shutdown deadline exceeded", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("Run waited for a dependency after the shutdown deadline")
			}
			if !errors.Is(blockedContext.Err(), context.DeadlineExceeded) {
				t.Errorf("dependency context error = %v, want deadline exceeded", blockedContext.Err())
			}
			select {
			case <-dependencyReturned:
				t.Error("dependency returned before the independent deadline was checked")
			default:
			}
		})
	}
}
