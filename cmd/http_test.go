package cmd

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/giantswarm/mcp-oauth/handler"
	"github.com/giantswarm/mcp-oauth/oauthtest"
	"github.com/giantswarm/mcp-toolkit/health"
	"github.com/giantswarm/mcp-toolkit/httpx"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/giantswarm/mcp-prometheus/internal/oauth"
)

const (
	mcpPath       = "/mcp"
	headerVersion = "Mcp-Protocol-Version"
	revision2025  = "2025-11-25"
	revision2026  = "2026-07-28"

	callProbeTool = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"probe","arguments":{}}}`
	initialize    = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`

	// metaTraceID is the trace in the _meta of modernCall.
	metaTraceID = "4bf92f3577b34da6a3ce929d0e0e4736"
	modernCall  = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"probe","arguments":{},"_meta":{` +
		`"io.modelcontextprotocol/protocolVersion":"2026-07-28",` +
		`"io.modelcontextprotocol/clientInfo":{"name":"t","version":"0"},` +
		`"io.modelcontextprotocol/clientCapabilities":{},` +
		`"traceparent":"00-` + metaTraceID + `-00f067aa0ba902b7-01"}}}`
)

var testHTTPConfig = httpConfig{
	Transport:       transportStreamableHTTP,
	Addr:            ":8080",
	SSEEndpoint:     "/sse",
	MessageEndpoint: "/message",
	HTTPEndpoint:    mcpPath,
}

// newTestServer serves the production handler chain with one tool, probe.
func newTestServer(t *testing.T, cfg httpConfig, oauthHandler *handler.Handler, logger *slog.Logger) (*httptest.Server, *health.Health) {
	t.Helper()
	mcpSrv := newMCPServer("0", logger)
	mcpSrv.AddTool(mcp.NewTool("probe"), func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return mcp.NewToolResultText("answer"), nil
	})
	probes := health.New()
	h, err := newHTTPHandler(cfg, mcpSrv, oauthHandler, probes, httpx.OriginPolicy{}, logger)
	require.NoError(t, err)
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	return ts, probes
}

func send(t *testing.T, method, url, body string, header map[string]string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, url, strings.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for name, value := range header {
		req.Header.Set(name, value)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	answer, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp, string(answer)
}

func TestStreamableHTTPIsStateless(t *testing.T) {
	ts, _ := newTestServer(t, testHTTPConfig, nil, slog.New(slog.DiscardHandler))

	resp, _ := send(t, http.MethodPost, ts.URL+mcpPath, initialize, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Empty(t, resp.Header.Get("Mcp-Session-Id"))

	resp, answer := send(t, http.MethodPost, ts.URL+mcpPath, callProbeTool, map[string]string{headerVersion: revision2025})
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Contains(t, answer, "answer")

	resp, answer = send(t, http.MethodPost, ts.URL+mcpPath, modernCall, map[string]string{
		headerVersion: revision2026, "Mcp-Method": "tools/call", "Mcp-Name": "probe",
	})
	require.Equal(t, http.StatusOK, resp.StatusCode, answer)
	require.Contains(t, answer, "answer")
}

func TestStreamableHTTPHasNoGETStream(t *testing.T) {
	ts, _ := newTestServer(t, testHTTPConfig, nil, slog.New(slog.DiscardHandler))
	for _, version := range []string{revision2025, revision2026} {
		resp, _ := send(t, http.MethodGet, ts.URL+mcpPath, "", map[string]string{headerVersion: version})
		require.Equal(t, http.StatusMethodNotAllowed, resp.StatusCode, version)
	}
}

func TestMCPEndpointRefusesForeignOriginsAndLargeBodies(t *testing.T) {
	ts, _ := newTestServer(t, testHTTPConfig, nil, slog.New(slog.DiscardHandler))

	resp, _ := send(t, http.MethodPost, ts.URL+mcpPath, initialize, map[string]string{"Origin": "https://attacker.example"})
	require.Equal(t, http.StatusForbidden, resp.StatusCode)

	large := `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"pad":"` + strings.Repeat("x", maxRequestBodyBytes) + `"}}`
	resp, _ = send(t, http.MethodPost, ts.URL+mcpPath, large, nil)
	require.Equal(t, http.StatusRequestEntityTooLarge, resp.StatusCode)
}

func TestProbesNeedNoToken(t *testing.T) {
	ts, probes := newTestServer(t, testHTTPConfig, newChainHandler(t), slog.New(slog.DiscardHandler))

	resp, _ := send(t, http.MethodGet, ts.URL+"/healthz", "", nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	resp, _ = send(t, http.MethodGet, ts.URL+"/readyz", "", nil)
	require.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
	probes.SetReady(true)
	resp, _ = send(t, http.MethodGet, ts.URL+"/readyz", "", nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
}

// newChainHandler is an OAuth handler that accepts no token the test holds.
func newChainHandler(t *testing.T) *handler.Handler {
	t.Helper()
	setChainEnv(t, oauthtest.New(t), "")
	settings, err := oauth.SettingsFromEnv(slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	h, cleanup, err := oauth.NewHandler(t.Context(), settings, oauthProtectedPaths(transportStreamableHTTP, mcpPath), slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	t.Cleanup(cleanup)
	return h
}

func TestMissingTokenIsChallengedWithTheResourceMetadata(t *testing.T) {
	ts, _ := newTestServer(t, testHTTPConfig, newChainHandler(t), slog.New(slog.DiscardHandler))

	resp, _ := send(t, http.MethodPost, ts.URL+mcpPath, callProbeTool, nil)
	require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	require.Contains(t, resp.Header.Get("WWW-Authenticate"), `resource_metadata="https://mcp.example.com/.well-known/oauth-protected-resource/mcp"`)

	resp, metadata := send(t, http.MethodGet, ts.URL+"/.well-known/oauth-protected-resource/mcp", "", nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Contains(t, metadata, `"https://mcp.example.com/mcp"`)
}

// A tool call has its own spans, in the trace of the caller's _meta, and one
// audit record without the arguments.
func TestToolCallIsTracedAndAudited(t *testing.T) {
	spans := tracetest.NewSpanRecorder()
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans)))
	t.Cleanup(func() { otel.SetTracerProvider(previous) })

	var logs bytes.Buffer
	ts, _ := newTestServer(t, testHTTPConfig, nil, slog.New(slog.NewTextHandler(&logs, nil)))
	resp, answer := send(t, http.MethodPost, ts.URL+mcpPath, modernCall, map[string]string{
		headerVersion: revision2026, "Mcp-Method": "tools/call", "Mcp-Name": "probe",
	})
	require.Equal(t, http.StatusOK, resp.StatusCode, answer)
	ts.Close()

	attributes := map[string]string{}
	for _, span := range spans.Ended() {
		if span.SpanKind() != trace.SpanKindServer || span.SpanContext().TraceID().String() != metaTraceID {
			continue
		}
		for _, kv := range span.Attributes() {
			attributes[string(kv.Key)] = kv.Value.String()
		}
	}
	require.Equal(t, "tools/call", attributes["mcp.method.name"])
	require.Contains(t, logs.String(), "msg=tool_call tool=probe outcome=success")
}

func TestIsLoopbackAddr(t *testing.T) {
	for addr, want := range map[string]bool{
		"127.0.0.1:8080": true,
		"[::1]:8080":     true,
		"localhost:8080": true,
		":8080":          false,
		"0.0.0.0:8080":   false,
		"10.0.0.1:8080":  false,
	} {
		require.Equal(t, want, isLoopbackAddr(addr), addr)
	}
}

func TestSSETransportStillServes(t *testing.T) {
	cfg := testHTTPConfig
	cfg.Transport = transportSSE
	ts, _ := newTestServer(t, cfg, nil, slog.New(slog.DiscardHandler))

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/sse", nil)
	require.NoError(t, err)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	first := make([]byte, 64)
	n, err := resp.Body.Read(first)
	require.NoError(t, err)
	require.Contains(t, string(first[:n]), "event: endpoint")
}
