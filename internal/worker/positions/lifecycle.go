package positions

import (
	"context"
	"fmt"
	"time"
)

// Start starts one scanner and a fixed number of workers exactly once.
// The application calls this with its component lifecycle context, then calls
// Shutdown after draining HTTP requests with the common shutdown deadline.
func (p *WorkerPool) Start(ctx context.Context, interval time.Duration) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("start position workers: %w", err)
	}
	if interval <= 0 {
		return fmt.Errorf("position check interval must be positive")
	}

	p.lifecycleMu.Lock()
	defer p.lifecycleMu.Unlock()
	if p.started || p.stopped {
		return fmt.Errorf("position workers can only be started once")
	}
	ticks := p.tickerFactory(interval)
	if ticks == nil {
		return fmt.Errorf("position ticker factory returned nil")
	}

	scannerCtx, cancelScanner := context.WithCancel(ctx)
	// Scanner cancellation closes the queue. Workers keep their own context so
	// they can drain accepted tasks before the shared shutdown deadline expires.
	workerCtx, cancelWorkers := context.WithCancel(context.WithoutCancel(ctx))
	p.started = true
	p.cancelScanner = cancelScanner
	p.cancelWorkers = cancelWorkers
	p.workerWG.Add(p.workers)
	for range p.workers {
		go func() {
			defer p.workerWG.Done()
			p.runWorker(workerCtx)
		}()
	}

	p.logger.InfoContext(ctx, "position workers started", "workers", p.workers, "queue_size", cap(p.queue))
	go p.run(scannerCtx, workerCtx, ticks)
	return nil
}

func (p *WorkerPool) run(scannerCtx, workerCtx context.Context, ticks ticker) {
	defer p.cancelScanner()
	p.runScanner(scannerCtx, ticks)
	p.mu.Lock()
	p.accepting = false
	close(p.queue)
	p.mu.Unlock()

	p.workerWG.Wait()
	p.cancelWorkers()
	// Forced cancellation can leave buffered tasks unread. They cannot be sent
	// after shutdown, and must not remain reported as waiting work.
	for range p.queue {
	}
	p.mu.Lock()
	clear(p.pending)
	p.mu.Unlock()
	p.logger.InfoContext(workerCtx, "position workers stopped")
	close(p.done)
}

// Shutdown first stops the scanner, then drains the queue. Expiring ctx cancels
// in-flight requests and returns immediately; the supervisor joins the workers.
func (p *WorkerPool) Shutdown(ctx context.Context) error {
	p.lifecycleMu.Lock()
	if !p.started && !p.stopped {
		p.stopped = true
		p.mu.Lock()
		p.accepting = false
		clear(p.pending)
		close(p.queue)
		for range p.queue {
		}
		p.mu.Unlock()
		close(p.done)
	}
	if p.started {
		p.stopped = true
		p.cancelScanner()
	}
	p.lifecycleMu.Unlock()

	select {
	case <-p.done:
		return nil
	default:
	}
	select {
	case <-p.done:
		return nil
	case <-ctx.Done():
		p.cancelWorkers()
		return fmt.Errorf("stop position workers: %w", ctx.Err())
	}
}
