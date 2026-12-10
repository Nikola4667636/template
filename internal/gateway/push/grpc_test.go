package push_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/Nikola4667636/template/internal/gateway/push"
	api "github.com/Nikola4667636/template/internal/generated/push/v1"
)

func TestGRPCRequestPosition(t *testing.T) {
	for _, code := range []codes.Code{codes.OK, codes.Unavailable, codes.DeadlineExceeded, codes.ResourceExhausted} {
		t.Run(code.String(), func(t *testing.T) {
			ctrl := gomock.NewController(t)
			client := NewMockPushServiceClient(ctrl)
			tripID, driverID := uuid.New(), uuid.New()
			client.EXPECT().SendPush(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, req *api.SendPushRequest, _ ...grpc.CallOption) (*api.SendPushResponse, error) {
				if _, ok := ctx.Deadline(); !ok {
					t.Error("request has no deadline")
				}
				if req.RecipientId != driverID.String() || req.Data["trip_id"] != tripID.String() || req.Kind != api.PushKind_PUSH_KIND_REQUEST_POSITION {
					t.Errorf("request = %v", req)
				}
				if _, err := uuid.Parse(req.RequestId); err != nil {
					t.Errorf("invalid request id: %v", err)
				}
				if code != codes.OK {
					return nil, status.Error(code, "push unavailable")
				}
				return &api.SendPushResponse{}, nil
			})
			err := push.NewGRPC(client, time.Second).RequestPosition(t.Context(), tripID, driverID)
			if status.Code(err) != code {
				t.Fatalf("code = %s, error = %v", status.Code(err), err)
			}
		})
	}
}
