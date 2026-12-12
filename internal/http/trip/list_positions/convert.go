package listpositions

import (
	"github.com/Nikola4667636/template/internal/domain/trip"
	api "github.com/Nikola4667636/template/internal/generated"
)

func toAPI(route *trip.TripRoute) api.TripPositionsResponse {
	positions := make([]api.TripPosition, 0, len(route.ListTripPositions))

	for _, position := range route.ListTripPositions {
		positions = append(positions, api.TripPosition{
			Id:     position.ID,
			TripId: position.TripID,
			Coordinates: api.Coordinates{
				Latitude:  position.Coordinates.Latitude,
				Longitude: position.Coordinates.Longitude,
			},
			RecordedAt: position.RecordedAt,
		})
	}

	return api.TripPositionsResponse{
		Positions: positions,
	}
}
