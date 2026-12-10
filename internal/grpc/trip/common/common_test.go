package common

import (
	"context"
	"fmt"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestContextErrorsDoNotExposeInternalDetails(t *testing.T) {
	for _, tc := range []struct {
		cause error
		code  codes.Code
	}{
		{context.Canceled, codes.Canceled},
		{context.DeadlineExceeded, codes.DeadlineExceeded},
	} {
		t.Run(tc.code.String(), func(t *testing.T) {
			err := MapError(fmt.Errorf("internal database detail: %w", tc.cause))
			if status.Code(err) != tc.code || status.Convert(err).Message() != tc.cause.Error() {
				t.Fatalf("mapped error = %v", err)
			}
		})
	}
}
