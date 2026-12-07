//go:generate go tool mockgen -source ${GOFILE} -destination mocks_test.go -package ${GOPACKAGE}
package positions

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/Nikola4667636/template/internal/domain/trip"
)

type tripRepository interface {
	SelectStaleTrips(ctx context.Context) ([]trip.StaleTrip, error)
}

type pushGateway interface {
	RequestPosition(ctx context.Context, tripID, driverID uuid.UUID) error
}

// ticker makes scanner time controllable without starting real timers in tests.
type ticker interface {
	C() <-chan time.Time
	Stop()
}
