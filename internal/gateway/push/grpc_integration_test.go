//go:build integration

package push_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/Nikola4667636/template/internal/gateway/push"
	api "github.com/Nikola4667636/template/internal/generated/push/v1"
)

func TestGRPCPushService(t *testing.T) {
	address := os.Getenv("PUSH_GRPC_ADDR")
	if address == "" {
		t.Fatal("PUSH_GRPC_ADDR is required")
	}
	conn, err := grpc.NewClient(address, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := push.NewGRPC(api.NewPushServiceClient(conn), time.Second).RequestPosition(ctx, uuid.New(), uuid.New()); err != nil {
		t.Fatal(err)
	}
}
