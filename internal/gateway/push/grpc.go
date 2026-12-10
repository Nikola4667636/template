//go:generate go tool mockgen -destination mocks_grpc_test.go -package push_test github.com/Nikola4667636/template/internal/generated/push/v1 PushServiceClient
package push

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	api "github.com/Nikola4667636/template/internal/generated/push/v1"
)

type GRPCClient struct {
	client  api.PushServiceClient
	timeout time.Duration
}

func NewGRPC(client api.PushServiceClient, timeout time.Duration) *GRPCClient {
	return &GRPCClient{client: client, timeout: timeout}
}

func (c *GRPCClient) RequestPosition(ctx context.Context, tripID, driverID uuid.UUID) error {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	_, err := c.client.SendPush(ctx, &api.SendPushRequest{
		RequestId: uuid.NewString(), RecipientId: driverID.String(),
		Kind: api.PushKind_PUSH_KIND_REQUEST_POSITION, Data: map[string]string{"trip_id": tripID.String()},
	})
	if err != nil {
		return fmt.Errorf("send position request: %w", err)
	}
	return nil
}
