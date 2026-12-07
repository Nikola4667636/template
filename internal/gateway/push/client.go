//go:generate go tool mockgen -destination mocks_transport_test.go -package push_test net/http RoundTripper
//go:generate go tool mockgen -destination mocks_body_test.go -package push_test io ReadCloser
package push

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/google/uuid"
)

const maxResponseBodyBytes = 64 << 10

type Client struct {
	baseURL    string
	client     *http.Client
	reqTimeout time.Duration
}

// New uses the supplied transport, including its tracing instrumentation. The
// client configuration is copied so disabling redirects does not mutate the caller.
func New(baseURL string, client *http.Client, reqTimeout time.Duration) *Client {
	ownedClient := *client
	ownedClient.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &Client{baseURL: baseURL, client: &ownedClient, reqTimeout: reqTimeout}
}

func (c *Client) RequestPosition(ctx context.Context, tripID, driverID uuid.UUID) error {
	ctx, cancel := context.WithTimeout(ctx, c.reqTimeout)
	defer cancel()

	body := positionRequest{
		RequestID:   uuid.NewString(),
		RecipientID: driverID,
		Kind:        "REQUEST_POSITION",
		Data: map[string]string{
			"trip_id": tripID.String(),
		},
	}

	data, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("encode position request: %w", err)
	}

	endpoint, err := url.JoinPath(c.baseURL, "api/v1/push")
	if err != nil {
		return fmt.Errorf("build push URL: %w", err)
	}

	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		endpoint,
		bytes.NewReader(data),
	)
	if err != nil {
		return fmt.Errorf("create position request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")

	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("send position request: %w", err)
	}

	defer closeResponseBody(resp.Body)

	switch {
	case resp.StatusCode == http.StatusAccepted:
		return nil
	case resp.StatusCode >= 400 && resp.StatusCode < 500:
		return fmt.Errorf("push service returned client error: status %d", resp.StatusCode)
	case resp.StatusCode >= 500 && resp.StatusCode < 600:
		return fmt.Errorf("push service returned server error: status %d", resp.StatusCode)
	default:
		return fmt.Errorf("push service returned unexpected status: %d", resp.StatusCode)
	}
}

func closeResponseBody(body io.ReadCloser) {
	// Small responses can reuse the connection. An unexpectedly large response is
	// closed after this bound instead of reading indefinitely or buffering it.
	_, _ = io.Copy(io.Discard, io.LimitReader(body, maxResponseBodyBytes))
	_ = body.Close()
}
