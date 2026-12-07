//go:generate go tool mockgen -source ${GOFILE} -destination mocks_test.go -package ${GOPACKAGE}
package container

import (
	"context"
	"time"

	"github.com/google/uuid"
)

type httpServer interface {
	Run(ctx context.Context) error
	Shutdown(ctx context.Context) error
}

type positionWorker interface {
	Start(ctx context.Context, interval time.Duration) error
	Shutdown(ctx context.Context) error
	Cancel(tripID uuid.UUID)
}
