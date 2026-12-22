package prometheus

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/giantswarm/mcp-prometheus/internal/server"
)

// newOptionsTestClient returns a client backed by a server that answers every
// request with an empty success response and counts the requests it receives.
func newOptionsTestClient(t *testing.T) (*Client, *int) {
	t.Helper()

	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[]}}`))
	}))
	t.Cleanup(srv.Close)

	client, err := NewClient(server.PrometheusConfig{URL: srv.URL}, discardLogger())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	return client, &requests
}

func TestQueryOptions_InvalidValuesAreRefused(t *testing.T) {
	tests := []struct {
		name    string
		options QueryOptions
		wantErr []string
	}{
		{"limit not a number", QueryOptions{Limit: "ten"}, []string{`"ten"`, "invalid limit", "non-negative integer"}},
		{"limit negative", QueryOptions{Limit: "-5"}, []string{`"-5"`, "invalid limit"}},
		{"timeout not a duration", QueryOptions{Timeout: "30 seconds"}, []string{`"30 seconds"`, "timeout", "30s"}},
		{"lookback_delta not a duration", QueryOptions{LookbackDelta: "five"}, []string{`"five"`, "lookback_delta", "5m"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls := map[string]func(c *Client) error{
				"instant": func(c *Client) error {
					_, err := c.ExecuteQueryWithOptions(context.Background(), "up", "", tt.options)
					return err
				},
				"range": func(c *Client) error {
					_, err := c.ExecuteRangeQueryWithOptions(context.Background(), "up",
						"2024-01-01T00:00:00Z", "2024-01-01T01:00:00Z", "1m", tt.options)
					return err
				},
			}
			for name, call := range calls {
				t.Run(name, func(t *testing.T) {
					client, requests := newOptionsTestClient(t)
					err := call(client)
					if err == nil {
						t.Fatal("expected an error, got nil")
					}
					for _, want := range tt.wantErr {
						if !strings.Contains(err.Error(), want) {
							t.Errorf("error %q does not contain %q", err, want)
						}
					}
					if *requests != 0 {
						t.Errorf("expected no request to Prometheus, got %d", *requests)
					}
				})
			}
		})
	}
}

func TestQueryOptions_ValidValuesAreAccepted(t *testing.T) {
	client, requests := newOptionsTestClient(t)
	options := QueryOptions{Limit: "10", Timeout: "45s", LookbackDelta: "5m"}

	if _, err := client.ExecuteQueryWithOptions(context.Background(), "up", "", options); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if *requests != 1 {
		t.Errorf("expected 1 request, got %d", *requests)
	}
}

// badLimit is a limit value that is not a number.
const badLimit = "ten"

// TestListingOptions_InvalidLimitIsRefused covers the limit check in the
// label, series and TSDB methods, which refuse a bad limit before any request.
func TestListingOptions_InvalidLimitIsRefused(t *testing.T) {
	calls := map[string]func(c *Client) error{
		"label names": func(c *Client) error {
			_, err := c.ListLabelNames(context.Background(), LabelOptions{Limit: badLimit})
			return err
		},
		labelValuesCase: func(c *Client) error {
			_, err := c.ListLabelValues(context.Background(), "job", LabelOptions{Limit: badLimit})
			return err
		},
		seriesCase: func(c *Client) error {
			_, err := c.FindSeries(context.Background(), []string{"up"}, SeriesOptions{Limit: badLimit})
			return err
		},
		"tsdb stats": func(c *Client) error {
			_, err := c.GetTSDBStats(context.Background(), TSDBOptions{Limit: badLimit})
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			client, requests := newOptionsTestClient(t)
			err := call(client)
			if err == nil || !strings.Contains(err.Error(), `invalid limit "ten"`) {
				t.Fatalf("expected an invalid limit error, got %v", err)
			}
			if *requests != 0 {
				t.Errorf("Prometheus received %d requests, want 0", *requests)
			}
		})
	}
}
