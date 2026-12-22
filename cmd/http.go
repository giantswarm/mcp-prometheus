package cmd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"time"

	"github.com/giantswarm/mcp-oauth/handler"
	"github.com/giantswarm/mcp-toolkit/health"
	"github.com/giantswarm/mcp-toolkit/httpx"
	"github.com/giantswarm/mcp-toolkit/telemetry/tracing"
	mcpserver "github.com/mark3labs/mcp-go/server"
)

const (
	transportStdio          = "stdio"
	transportSSE            = "sse"
	transportStreamableHTTP = "streamable-http"

	// maxRequestBodyBytes bounds every request body: tool arguments, OAuth
	// forms and client metadata are all far smaller.
	maxRequestBodyBytes = 1 << 20

	// drainTimeout bounds the drain of running requests on shutdown. It stays
	// below Kubernetes' default termination grace period of 30 seconds.
	drainTimeout = 20 * time.Second
)

// httpConfig is where and how the MCP endpoint is served.
type httpConfig struct {
	Transport       string
	Addr            string
	SSEEndpoint     string
	MessageEndpoint string
	HTTPEndpoint    string
}

func validateTransport(transport string) error {
	switch transport {
	case transportStdio, transportSSE, transportStreamableHTTP:
		return nil
	default:
		return fmt.Errorf("unsupported transport type: %s (supported: %s, %s, %s)", transport, transportStdio, transportStreamableHTTP, transportSSE)
	}
}

// warnHTTPDeprecations logs the HTTP configurations the next release refuses.
func warnHTTPDeprecations(logger *slog.Logger, cfg httpConfig, authenticated bool) {
	if cfg.Transport == transportSSE {
		logger.Warn("DEPRECATED: the sse transport is removed in the next release; use --transport=" + transportStreamableHTTP)
	}
	if !authenticated && !isLoopbackAddr(cfg.Addr) {
		logger.Warn("DEPRECATED: serving HTTP without OAuth on an address other than loopback is refused in the next release; "+
			"set --enable-oauth, or a loopback --http-addr such as 127.0.0.1:8080", "addr", cfg.Addr)
	}
}

// isLoopbackAddr reports whether a listener on addr accepts local connections only.
func isLoopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.IsLoopback()
}

// serveHTTP serves the MCP endpoint until ctx is cancelled, then withdraws
// readiness and drains the running requests.
func serveHTTP(ctx context.Context, cfg httpConfig, mcpSrv *mcpserver.MCPServer, oauthHandler *handler.Handler, origins httpx.OriginPolicy, logger *slog.Logger) error {
	probes := health.New(health.WithLogger(logger))
	h, err := newHTTPHandler(cfg, mcpSrv, oauthHandler, probes, origins, logger)
	if err != nil {
		return err
	}
	httpServer := &http.Server{
		Addr:              cfg.Addr,
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	probes.SetReady(true)
	defer context.AfterFunc(ctx, func() { probes.SetReady(false) })()

	logger.Info("HTTP server starting", "addr", cfg.Addr, "transport", cfg.Transport, "oauth", oauthHandler != nil)
	err = httpx.Run(ctx, httpServer, drainTimeout)
	if errors.Is(err, context.DeadlineExceeded) {
		err = errors.Join(err, httpServer.Close())
	}
	if err != nil {
		return fmt.Errorf("HTTP server: %w", err)
	}
	logger.Info("HTTP server gracefully stopped")
	return nil
}

// newHTTPHandler mounts the probes, the OAuth endpoints when oauthHandler is
// set, and the MCP endpoint behind the Origin check and, with OAuth, the
// bearer token check. The Streamable HTTP endpoint is stateless, so any replica
// answers any request, and has no GET stream: the server sends no messages of
// its own.
func newHTTPHandler(cfg httpConfig, mcpSrv *mcpserver.MCPServer, oauthHandler *handler.Handler, probes *health.Health, origins httpx.OriginPolicy, logger *slog.Logger) (http.Handler, error) {
	mcpHandlers := map[string]http.Handler{}
	// The Streamable HTTP endpoint's metadata route comes from the OAuth
	// handler's own protected paths (oauthProtectedPaths).
	metadataPath := ""
	switch cfg.Transport {
	case transportStreamableHTTP:
		mcpHandlers[cfg.HTTPEndpoint] = mcpserver.NewStreamableHTTPServer(mcpSrv,
			mcpserver.WithEndpointPath(cfg.HTTPEndpoint),
			mcpserver.WithStateLess(true),
			mcpserver.WithDisableStreaming(true),
			mcpserver.WithMaxRequestBodyBytes(maxRequestBodyBytes),
			mcpserver.WithAllowedHosts(origins.AllowedHosts...),
			mcpserver.WithStreamableHTTPLogger(logger),
		)
	case transportSSE:
		sse := mcpserver.NewSSEServer(mcpSrv,
			mcpserver.WithSSEEndpoint(cfg.SSEEndpoint),
			mcpserver.WithMessageEndpoint(cfg.MessageEndpoint),
			mcpserver.WithSSEAllowedHosts(origins.AllowedHosts...),
		)
		metadataPath = cfg.SSEEndpoint
		mcpHandlers[cfg.SSEEndpoint] = sse.SSEHandler()
		mcpHandlers[cfg.MessageEndpoint] = sse.MessageHandler()
	default:
		return nil, fmt.Errorf("transport %s is not served over HTTP", cfg.Transport)
	}

	mux := http.NewServeMux()
	probes.Mount(mux)
	if oauthHandler != nil {
		oauthHandler.RegisterOAuthRoutes(mux, handler.OAuthRoutesOptions{MCPPath: metadataPath, IncludeMetadata: true})
	}
	for path, h := range mcpHandlers {
		if oauthHandler != nil {
			h = oauthHandler.ValidateToken(h)
		}
		protected, err := httpx.ProtectOriginWith(h, origins)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", httpx.EnvAllowedOrigins, err)
		}
		mux.Handle(path, protected)
	}
	return tracing.HTTPHandler(http.MaxBytesHandler(mux, maxRequestBodyBytes), serverName), nil
}

// oauthProtectedPaths returns the MCP endpoint paths the OAuth server
// describes as protected resources of their own (RFC 9728), so that a token
// for "<issuer><path>" is accepted there. With the SSE transport a client
// presents one token at both the SSE and the message endpoint, so they stay
// under the issuer's resource.
func oauthProtectedPaths(transport, httpEndpoint string) []string {
	if transport == transportStreamableHTTP {
		return []string{httpEndpoint}
	}
	return nil
}
