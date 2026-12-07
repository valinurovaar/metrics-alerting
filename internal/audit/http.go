package audit

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"metrics-alerting/internal/retry"
)

// HTTPObserver sends audit events as JSON POST requests.
// Use NewHTTPObserver to initialize it.
type HTTPObserver struct {
	url         string
	client      *http.Client
	retryPolicy retry.Policy
}

// NewHTTPObserver creates an observer for an absolute HTTP or HTTPS address.
// Its client uses a five-second timeout and does not follow redirects.
// Invalid URLs, unsupported schemes, and missing host names cause an error.
func NewHTTPObserver(address string) (*HTTPObserver, error) {
	parsed, err := url.Parse(address)
	if err != nil {
		return nil, fmt.Errorf("parse audit URL: %w", err)
	}
	if (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" {
		return nil, fmt.Errorf("audit URL must be an absolute HTTP or HTTPS URL: %q", address)
	}
	return &HTTPObserver{
		url: address,
		client: &http.Client{
			Timeout: 5 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

// Notify sends event to the configured URL as an application/json POST using ctx
// for cancellation and deadlines. Dial failures are retried up to three times
// with increasing delays. Only 2xx responses count as success; other transport
// errors and status codes are returned without retrying the request.
func (o *HTTPObserver) Notify(ctx context.Context, event Event) error {
	data, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("marshal audit event: %w", err)
	}
	return o.retryPolicy.Do(ctx, func() error {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.url, bytes.NewReader(data))
		if err != nil {
			return fmt.Errorf("create audit request: %w", err)
		}
		req.Header.Set("Content-Type", "application/json")
		response, err := o.client.Do(req)
		if err != nil {
			return fmt.Errorf("send audit event: %w", err)
		}
		defer response.Body.Close()
		// Limit discarded data from an untrusted receiver while allowing connection reuse.
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
		if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
			return fmt.Errorf("audit receiver returned status %d", response.StatusCode)
		}
		return nil
	}, retry.IsDialError)
}
