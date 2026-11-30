package push_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/mock/gomock"

	"github.com/Nikola4667636/template/internal/gateway/push"
)

const (
	pushBaseURL = "http://push.example"
	pushPath    = "/api/v1/push"
	pushTimeout = time.Second
)

func TestRequestPositionPayload(t *testing.T) {
	ctrl := gomock.NewController(t)
	transport := NewMockRoundTripper(ctrl)
	tripID, driverID := uuid.New(), uuid.New()
	requestIDs := make(map[string]bool)
	transport.EXPECT().RoundTrip(gomock.Any()).DoAndReturn(func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodPost || req.URL.String() != pushBaseURL+pushPath {
			t.Errorf("request = %s %s, want POST %s%s", req.Method, req.URL, pushBaseURL, pushPath)
		}
		if got := req.Header.Get("Content-Type"); got != "application/json" {
			t.Errorf("Content-Type = %q, want application/json", got)
		}
		deadline, ok := req.Context().Deadline()
		if !ok || deadline.After(time.Now().Add(pushTimeout)) {
			t.Errorf("request deadline = %v, exists = %t", deadline, ok)
		}
		var body struct {
			RequestID   string            `json:"request_id"`
			RecipientID uuid.UUID         `json:"recipient_id"`
			Kind        string            `json:"kind"`
			Data        map[string]string `json:"data"`
		}
		decoder := json.NewDecoder(req.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&body); err != nil {
			t.Fatalf("decode outgoing JSON: %v", err)
		}
		if _, err := uuid.Parse(body.RequestID); err != nil {
			t.Errorf("request_id = %q, want a UUID: %v", body.RequestID, err)
		}
		if requestIDs[body.RequestID] {
			t.Errorf("request_id repeated: %q", body.RequestID)
		}
		requestIDs[body.RequestID] = true
		if body.RecipientID != driverID || body.Kind != "REQUEST_POSITION" || body.Data["trip_id"] != tripID.String() || len(body.Data) != 1 {
			t.Errorf("unexpected outgoing payload: %+v", body)
		}
		return acceptedResponse(), nil
	}).Times(2)
	client := push.New(pushBaseURL+"/", &http.Client{Transport: transport}, pushTimeout)

	for range 2 {
		if err := client.RequestPosition(t.Context(), tripID, driverID); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRequestPositionStatus(t *testing.T) {
	tests := []struct {
		status int
		want   string
	}{
		{http.StatusAccepted, ""},
		{http.StatusBadRequest, "client error: status 400"},
		{http.StatusTooManyRequests, "client error: status 429"},
		{http.StatusInternalServerError, "server error: status 500"},
		{http.StatusServiceUnavailable, "server error: status 503"},
		{http.StatusOK, "unexpected status: 200"},
		{http.StatusCreated, "unexpected status: 201"},
		{http.StatusFound, "unexpected status: 302"},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprint(tt.status), func(t *testing.T) {
			ctrl := gomock.NewController(t)
			transport := NewMockRoundTripper(ctrl)
			body := NewMockReadCloser(ctrl)
			gomock.InOrder(
				body.EXPECT().Read(gomock.Any()).Return(0, io.EOF),
				body.EXPECT().Close().Return(nil),
			)
			transport.EXPECT().RoundTrip(gomock.Any()).Return(&http.Response{
				StatusCode: tt.status,
				Header:     http.Header{"Location": {pushBaseURL + "/redirected"}},
				Body:       body,
			}, nil)
			client := push.New(pushBaseURL, &http.Client{Transport: transport}, pushTimeout)

			err := client.RequestPosition(t.Context(), uuid.New(), uuid.New())

			if tt.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestRequestPositionTransportError(t *testing.T) {
	ctrl := gomock.NewController(t)
	transport := NewMockRoundTripper(ctrl)
	wantErr := errors.New("connection refused")
	transport.EXPECT().RoundTrip(gomock.Any()).Return(nil, wantErr)
	client := push.New(pushBaseURL, &http.Client{Transport: transport}, pushTimeout)

	err := client.RequestPosition(t.Context(), uuid.New(), uuid.New())

	if !errors.Is(err, wantErr) || !strings.Contains(err.Error(), "send position request") {
		t.Errorf("error = %v, want wrapped transport error", err)
	}
}

func TestRequestPositionCancellation(t *testing.T) {
	ctrl := gomock.NewController(t)
	transport := NewMockRoundTripper(ctrl)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	transport.EXPECT().RoundTrip(gomock.Any()).DoAndReturn(func(req *http.Request) (*http.Response, error) {
		cancel()
		<-req.Context().Done()
		return nil, req.Context().Err()
	})
	client := push.New(pushBaseURL, &http.Client{Transport: transport}, pushTimeout)

	err := client.RequestPosition(ctx, uuid.New(), uuid.New())

	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
}

func TestRequestPositionTimeout(t *testing.T) {
	ctrl := gomock.NewController(t)
	transport := NewMockRoundTripper(ctrl)
	transport.EXPECT().RoundTrip(gomock.Any()).DoAndReturn(func(req *http.Request) (*http.Response, error) {
		<-req.Context().Done()
		return nil, req.Context().Err()
	})
	client := push.New(pushBaseURL, &http.Client{Transport: transport}, 10*time.Millisecond)

	err := client.RequestPosition(t.Context(), uuid.New(), uuid.New())

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error = %v, want context.DeadlineExceeded", err)
	}
}

func TestRequestPositionParentDeadline(t *testing.T) {
	ctrl := gomock.NewController(t)
	transport := NewMockRoundTripper(ctrl)
	deadline := time.Now().Add(time.Minute)
	ctx, cancel := context.WithDeadline(t.Context(), deadline)
	defer cancel()
	transport.EXPECT().RoundTrip(gomock.Any()).DoAndReturn(func(req *http.Request) (*http.Response, error) {
		got, ok := req.Context().Deadline()
		if !ok || !got.Equal(deadline) {
			t.Errorf("deadline = %v, want parent deadline %v", got, deadline)
		}
		return acceptedResponse(), nil
	})
	client := push.New(pushBaseURL, &http.Client{Transport: transport}, 2*time.Minute)

	if err := client.RequestPosition(ctx, uuid.New(), uuid.New()); err != nil {
		t.Fatal(err)
	}
}

func TestRequestPositionBoundsResponseDrain(t *testing.T) {
	ctrl := gomock.NewController(t)
	transport := NewMockRoundTripper(ctrl)
	body := NewMockReadCloser(ctrl)
	var bytesRead int
	body.EXPECT().Read(gomock.Any()).DoAndReturn(func(buffer []byte) (int, error) {
		clear(buffer)
		bytesRead += len(buffer)
		return len(buffer), nil
	}).AnyTimes()
	body.EXPECT().Close().Return(nil)
	transport.EXPECT().RoundTrip(gomock.Any()).Return(&http.Response{StatusCode: http.StatusAccepted, Body: body}, nil)
	client := push.New(pushBaseURL, &http.Client{Transport: transport}, pushTimeout)

	if err := client.RequestPosition(t.Context(), uuid.New(), uuid.New()); err != nil {
		t.Fatal(err)
	}
	if bytesRead != 64<<10 {
		t.Errorf("drained %d bytes, want 65536", bytesRead)
	}
}

func TestRequestPositionClosesUnreadableResponse(t *testing.T) {
	ctrl := gomock.NewController(t)
	transport := NewMockRoundTripper(ctrl)
	body := NewMockReadCloser(ctrl)
	gomock.InOrder(
		body.EXPECT().Read(gomock.Any()).Return(0, errors.New("response interrupted")),
		body.EXPECT().Close().Return(nil),
	)
	transport.EXPECT().RoundTrip(gomock.Any()).Return(&http.Response{StatusCode: http.StatusAccepted, Body: body}, nil)
	client := push.New(pushBaseURL, &http.Client{Transport: transport}, pushTimeout)

	if err := client.RequestPosition(t.Context(), uuid.New(), uuid.New()); err != nil {
		t.Fatal(err)
	}
}

func TestNewPreservesCallerClient(t *testing.T) {
	ctrl := gomock.NewController(t)
	transport := NewMockRoundTripper(ctrl)
	var redirectPolicyCalled bool
	httpClient := &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			redirectPolicyCalled = true
			return nil
		},
	}
	client := push.New(pushBaseURL, httpClient, pushTimeout)
	transport.EXPECT().RoundTrip(gomock.Any()).Return(acceptedResponse(), nil)
	if err := client.RequestPosition(t.Context(), uuid.New(), uuid.New()); err != nil {
		t.Fatal(err)
	}
	if err := httpClient.CheckRedirect(nil, nil); err != nil {
		t.Fatal(err)
	}
	if !redirectPolicyCalled {
		t.Error("constructor overwrote the caller's redirect policy")
	}
}

func TestRequestPositionTracing(t *testing.T) {
	ctrl := gomock.NewController(t)
	transport := NewMockRoundTripper(ctrl)
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	t.Cleanup(func() {
		if err := provider.Shutdown(context.Background()); err != nil {
			t.Error(err)
		}
	})
	ctx, parent := provider.Tracer("test").Start(t.Context(), "worker task")
	transport.EXPECT().RoundTrip(gomock.Any()).DoAndReturn(func(req *http.Request) (*http.Response, error) {
		propagated := propagation.TraceContext{}.Extract(t.Context(), propagation.HeaderCarrier(req.Header))
		spanContext := trace.SpanContextFromContext(propagated)
		if !spanContext.IsValid() || spanContext.TraceID() != parent.SpanContext().TraceID() {
			t.Error("outgoing request does not propagate the worker trace")
		}
		if spanContext.SpanID() == parent.SpanContext().SpanID() {
			t.Error("outgoing request reused the worker span instead of creating a client span")
		}
		return acceptedResponse(), nil
	})
	tracedTransport := otelhttp.NewTransport(transport,
		otelhttp.WithTracerProvider(provider),
		otelhttp.WithPropagators(propagation.TraceContext{}),
	)
	client := push.New(pushBaseURL, &http.Client{Transport: tracedTransport}, pushTimeout)

	err := client.RequestPosition(ctx, uuid.New(), uuid.New())
	parent.End()
	if err != nil {
		t.Fatal(err)
	}
	var clientSpans int
	for _, span := range recorder.Ended() {
		if span.SpanKind() == trace.SpanKindClient {
			clientSpans++
			if span.Parent().SpanID() != parent.SpanContext().SpanID() {
				t.Error("HTTP client span is not a child of the worker task")
			}
		}
	}
	if clientSpans != 1 {
		t.Errorf("client spans = %d, want 1", clientSpans)
	}
}

func acceptedResponse() *http.Response {
	return &http.Response{
		StatusCode: http.StatusAccepted,
		Body:       io.NopCloser(strings.NewReader(`{"message_id":"accepted","accepted_at":"2026-11-30T12:00:00Z"}`)),
	}
}
