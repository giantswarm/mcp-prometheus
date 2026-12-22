package prometheus

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/giantswarm/mcp-prometheus/internal/server"
)

const (
	nameLabel = "__name__"

	labelValuesCase = "label values"
	seriesCase      = "series"
)

// listingBackend serves total label values and series, cutting them to the
// limit query parameter the way Prometheus does.
func listingBackend(t *testing.T, total int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := total
		if l, err := strconv.Atoi(r.FormValue("limit")); err == nil && l > 0 && l < n {
			n = l
		}
		var data any
		switch {
		case strings.HasSuffix(r.URL.Path, "/values"):
			values := make([]string, n)
			for i := range values {
				values[i] = fmt.Sprintf("metric_%05d", i)
			}
			data = values
		case r.URL.Path == "/api/v1/series":
			series := make([]map[string]string, n)
			for i := range series {
				series[i] = map[string]string{nameLabel: fmt.Sprintf("metric_%05d", i)}
			}
			data = series
		default:
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{respKeyStatus: respValSuccess, respKeyData: data})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestListingToolsHonourLimit(t *testing.T) {
	type handlerFn func(context.Context, mcp.CallToolRequest, *Client, *server.ServerContext) (*mcp.CallToolResult, error)
	tools := []struct {
		name       string
		handler    handlerFn
		args       map[string]any
		unit       string
		defaultCap int
	}{
		{labelValuesCase, handleListLabelValues, map[string]any{"label": nameLabel}, "values", maxListedLabelValues},
		{seriesCase, handleFindSeries, map[string]any{"matches": []any{`{__name__=~".+"}`}}, seriesCase, maxListedSeries},
	}
	cases := []struct {
		name      string
		total     int
		limit     string // empty: not passed
		wantLines int
		wantMore  string // empty: no "more" note
	}{
		{"limit above the old cap returns that many", 600, "500", 500, ""},
		{"limit below the old cap", 600, "7", 7, ""},
		{"no limit keeps the default cap", 600, "", -1, "more"},
	}

	for _, tool := range tools {
		for _, tc := range cases {
			t.Run(tool.name+"/"+tc.name, func(t *testing.T) {
				backend := listingBackend(t, tc.total)
				ctx := t.Context()
				sc, err := server.NewServerContext(ctx,
					server.WithPrometheusConfig(server.PrometheusConfig{URL: backend.URL}),
					server.WithSlogLogger(discardLogger()),
				)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = sc.Shutdown() }()
				client, err := NewClient(sc.PrometheusConfig(), sc.Logger())
				if err != nil {
					t.Fatal(err)
				}

				args := map[string]any{}
				for k, v := range tool.args {
					args[k] = v
				}
				if tc.limit != "" {
					args["limit"] = tc.limit
				}
				var req mcp.CallToolRequest
				req.Params.Arguments = args

				res, err := tool.handler(ctx, req, client, sc)
				if err != nil || res.IsError {
					t.Fatalf("handler failed: %v %v", err, res)
				}
				text := res.Content[0].(mcp.TextContent).Text

				want := tc.wantLines
				if want < 0 {
					want = tool.defaultCap
				}
				if got := strings.Count(text, "metric_"); got != want {
					t.Errorf("listed %d entries, want %d", got, want)
				}
				more := fmt.Sprintf("... and %d more %s", tc.total-want, tool.unit)
				if tc.wantMore != "" && !strings.Contains(text, more) {
					t.Errorf("missing note %q in output", more)
				}
				if tc.wantMore == "" && strings.Contains(text, "more "+tool.unit) {
					t.Errorf("unexpected more-note in output")
				}
			})
		}
	}
}

func TestListingToolsNoteWhatTheResponseCapCuts(t *testing.T) {
	backend := listingBackend(t, 20000)
	ctx := t.Context()
	sc, err := server.NewServerContext(ctx,
		server.WithPrometheusConfig(server.PrometheusConfig{URL: backend.URL}),
		server.WithSlogLogger(discardLogger()),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sc.Shutdown() }()
	client, err := NewClient(sc.PrometheusConfig(), sc.Logger())
	if err != nil {
		t.Fatal(err)
	}

	var req mcp.CallToolRequest
	req.Params.Arguments = map[string]any{"label": nameLabel, "limit": "20000"}
	res, err := handleListLabelValues(ctx, req, client, sc)
	if err != nil || res.IsError {
		t.Fatalf("handler failed: %v %v", err, res)
	}
	text := res.Content[0].(mcp.TextContent).Text
	if len(text) > MaxResultLength {
		t.Errorf("body is %d bytes, over MaxResultLength %d", len(text), MaxResultLength)
	}
	listed := strings.Count(text, "metric_")
	if listed <= maxListedLabelValues || listed >= 20000 {
		t.Fatalf("listed %d values, want more than the old cap and fewer than all", listed)
	}
	if want := fmt.Sprintf("... and %d more values", 20000-listed); !strings.Contains(text, want) {
		t.Errorf("missing note %q; tail=%q", want, text[len(text)-80:])
	}
}
