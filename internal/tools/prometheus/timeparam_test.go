package prometheus

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/giantswarm/mcp-prometheus/internal/server"
)

func TestParseTimeParam(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  time.Time
	}{
		{"RFC3339", "2024-01-01T00:00:00Z", time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)},
		{"RFC3339 with offset", "2024-01-01T01:00:00+01:00", time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)},
		{"Unix seconds", "1704067200", time.Unix(1704067200, 0)},
		{"fractional Unix seconds", "1704067200.5", time.Unix(1704067200, 500_000_000)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseTimeParam("start time", tt.input)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !got.Equal(tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestParseTimeParam_Invalid(t *testing.T) {
	for _, input := range []string{"yesterday", "2024-01-01", "1e3x", "NaN", "Inf", "1e30", "-1e30"} {
		t.Run(input, func(t *testing.T) {
			_, err := parseTimeParam("end time", input)
			if err == nil {
				t.Fatal("expected an error, got nil")
			}
			for _, want := range []string{"end", `"` + input + `"`, "RFC3339", "Unix"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not contain %q", err, want)
				}
			}
		})
	}
}

// TestTimeParametersAcceptUnixSeconds drives every method that takes a time
// parameter with Unix seconds and checks what Prometheus receives.
func TestTimeParametersAcceptUnixSeconds(t *testing.T) {
	const start, end = "1704067200", "1704070800.5"

	var gotPath, gotStart, gotEnd string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotStart, gotEnd = r.URL.Path, r.FormValue("start"), r.FormValue("end")
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/query_range") {
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[]}}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":"success","data":[]}`))
	}))
	t.Cleanup(srv.Close)

	client, err := NewClient(server.PrometheusConfig{URL: srv.URL}, discardLogger())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	ctx := context.Background()

	calls := map[string]func() error{
		"range": func() error {
			_, err := client.ExecuteRangeQuery(ctx, "up", start, end, "1m")
			return err
		},
		"range with options": func() error {
			_, err := client.ExecuteRangeQueryWithOptions(ctx, "up", start, end, "1m", QueryOptions{})
			return err
		},
		"exemplars": func() error {
			_, err := client.QueryExemplars(ctx, "up", start, end)
			return err
		},
		"label names": func() error {
			_, err := client.ListLabelNames(ctx, LabelOptions{StartTime: start, EndTime: end})
			return err
		},
		labelValuesCase: func() error {
			_, err := client.ListLabelValues(ctx, "job", LabelOptions{StartTime: start, EndTime: end})
			return err
		},
		seriesCase: func() error {
			_, err := client.FindSeries(ctx, []string{"up"}, SeriesOptions{StartTime: start, EndTime: end})
			return err
		},
	}

	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			gotPath, gotStart, gotEnd = "", "", ""
			if err := call(); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if gotStart != "1704067200" || gotEnd != "1704070800.5" {
				t.Errorf("%s: Prometheus received start=%q end=%q", gotPath, gotStart, gotEnd)
			}
		})
	}
}

// TestParseTimeParam_ErrorNamesTheParameterOnce guards the instant query's
// "time" parameter against a doubled word in the message.
func TestParseTimeParam_ErrorNamesTheParameterOnce(t *testing.T) {
	_, err := parseTimeParam("time", "yesterday")
	if err == nil {
		t.Fatal("expected an error, got nil")
	}
	if !strings.HasPrefix(err.Error(), `invalid time "yesterday": `) {
		t.Errorf("error %q does not start with %q", err, `invalid time "yesterday": `)
	}
}
