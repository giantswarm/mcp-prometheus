package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/giantswarm/mcp-oauth/handler"
	brandmcpgo "github.com/giantswarm/mcp-toolkit/brand/mcpgo"
	mcpserver "github.com/mark3labs/mcp-go/server"
	"github.com/spf13/cobra"

	"github.com/giantswarm/mcp-prometheus/internal/oauth"
	"github.com/giantswarm/mcp-prometheus/internal/observability"
	"github.com/giantswarm/mcp-prometheus/internal/server"
	"github.com/giantswarm/mcp-prometheus/internal/tenancy"
	"github.com/giantswarm/mcp-prometheus/internal/tools/prometheus"
)

// newServeCmd creates the Cobra command for starting the MCP server.
func newServeCmd() *cobra.Command {
	var (
		debugMode   bool
		enableOAuth bool

		// Transport options
		transport       string
		httpAddr        string
		sseEndpoint     string
		messageEndpoint string
		httpEndpoint    string

		// Observability
		metricsAddr string

		// Tenancy
		tenancyMode   string
		staticTenants string
	)

	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Start the MCP Prometheus server",
		Long: `Start the MCP Prometheus server to provide tools for interacting
with Prometheus metrics via the Model Context Protocol.

Supports multiple transport types:
  - stdio: Standard input/output (default)
  - sse: Server-Sent Events over HTTP
  - streamable-http: Streamable HTTP transport

Environment Variables:
  PROMETHEUS_URL      - Optional: default Prometheus server URL
  PROMETHEUS_ORGID    - Optional: Organization ID for multi-tenant setups (takes precedence over tool parameters)
  PROMETHEUS_USERNAME - Optional: Basic auth username
  PROMETHEUS_PASSWORD - Optional: Basic auth password
  PROMETHEUS_TOKEN    - Optional: Bearer token for authentication
  ALERTMANAGER_URL    - Optional: Alertmanager base URL for get_alertmanager_alerts
                        (Mimir: http://mimir-gateway.mimir/alertmanager); shares the auth above

OAuth 2.1 (when --enable-oauth is set), read by mcp-oauth's oauthconfig.SettingsFromEnv:
  OAUTH_ISSUER                  - OAuth issuer URL (required)
  OAUTH_ENCRYPTION_KEY          - AES-256-GCM key for token encryption (32 bytes, base64 or hex)
  OAUTH_PROVIDER                - Identity provider: dex (default) or google
  OAUTH_ALLOW_PUBLIC_CLIENT_REGISTRATION
                                - Allow unauthenticated dynamic client registration (dev only)
  OAUTH_TRUSTED_AUDIENCES       - Comma-separated client IDs whose forwarded ID tokens are accepted (SSO)
  OAUTH_ALLOW_PRIVATE_IP_JWKS_HOSTS
                                - Comma-separated hosts, other than the issuer's own, whose JWKS may resolve
                                  to an RFC 1918 or RFC 4193 address (a jwks_uri the IdP's discovery document
                                  puts on another host); loopback and link-local stay refused
  OAUTH_STORAGE_BACKEND         - Storage backend: memory (default) or valkey
  OAUTH_VALKEY_ADDR             - Valkey address, host:port (when OAUTH_STORAGE_BACKEND=valkey)
  MCP_OAUTH_ALLOW_PRIVATE_IP_JWKS - Deprecated, no effect: the configured issuer host may resolve to a private
                                  address without it; list any other JWKS host in OAUTH_ALLOW_PRIVATE_IP_JWKS_HOSTS

  Provider dex:
  OAUTH_DEX_ISSUER_URL          - Dex OIDC issuer URL (required)
  OAUTH_DEX_CLIENT_ID           - Dex OAuth client ID (required)
  OAUTH_DEX_CLIENT_SECRET       - Dex OAuth client secret (required)
  OAUTH_DEX_REDIRECT_URL        - Callback URL (default: OAUTH_ISSUER + /oauth/callback)
  OAUTH_DEX_CA_FILE             - Optional: PEM CA file for Dex/JWKS TLS verification
                                  (private-CA installations; added to the system pool)

  Provider google:
  OAUTH_GOOGLE_CLIENT_ID        - Google OAuth client ID (required)
  OAUTH_GOOGLE_CLIENT_SECRET    - Google OAuth client secret (required)
  OAUTH_GOOGLE_REDIRECT_URL     - Callback URL, e.g. https://mcp.example.com/oauth/callback (required)

  The earlier names (MCP_OAUTH_*, DEX_*, GOOGLE_*, VALKEY_*, OAUTH_STORAGE,
  OAUTH_REDIRECT_URL, DEX_REDIRECT_URL) are deprecated and still read, with a warning.

Tenancy (when --enable-oauth is set):
  --tenancy-mode                - grafana-organization (default), static, or none
                                  (none: single-tenant Prometheus; OAuth authenticates
                                  the caller, no tenant header is injected)
  --static-tenants              - Comma-separated tenant IDs for all users (static mode)
  TENANCY_STATIC_GROUP_MAP      - JSON map of group→[tenant IDs] for group-mapping (static mode)

If PROMETHEUS_URL or PROMETHEUS_ORGID environment variables are not set,
they can be provided as parameters to individual tool calls.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runServe(transport, debugMode, enableOAuth,
				httpAddr, sseEndpoint, messageEndpoint, httpEndpoint,
				metricsAddr, tenancyMode, staticTenants)
		},
	}

	// Add flags for configuring the server
	cmd.Flags().BoolVar(&debugMode, "debug", false, "Enable debug logging (default: false)")
	cmd.Flags().BoolVar(&enableOAuth, "enable-oauth", false, "Enable OAuth 2.1 authentication (requires the OAUTH_* env vars of mcp-oauth, including the OAUTH_DEX_* or OAUTH_GOOGLE_* ones of the selected OAUTH_PROVIDER; sse/streamable-http only)")

	// Transport flags
	cmd.Flags().StringVar(&transport, "transport", "stdio", "Transport type: stdio, sse, or streamable-http")
	cmd.Flags().StringVar(&httpAddr, "http-addr", ":8080", "HTTP server address (for sse and streamable-http transports)")
	cmd.Flags().StringVar(&sseEndpoint, "sse-endpoint", "/sse", "SSE endpoint path (for sse transport)")
	cmd.Flags().StringVar(&messageEndpoint, "message-endpoint", "/message", "Message endpoint path (for sse transport)")
	cmd.Flags().StringVar(&httpEndpoint, "http-endpoint", "/mcp", "HTTP endpoint path (for streamable-http transport)")
	cmd.Flags().StringVar(&metricsAddr, "metrics-addr", ":9091", "Address for the observability HTTP server (/metrics, /healthz, /readyz). Set to empty string to disable.")

	// Tenancy flags (only relevant when --enable-oauth is set)
	cmd.Flags().StringVar(&tenancyMode, "tenancy-mode", string(tenancy.ModeGrafanaOrganization),
		"Tenancy resolution mode when OAuth is enabled: grafana-organization, static, or none (single-tenant Prometheus: OAuth authenticates the caller, no tenant header is injected)")
	cmd.Flags().StringVar(&staticTenants, "static-tenants", "",
		"Comma-separated Mimir tenant IDs for all authenticated users (--tenancy-mode=static only)")

	return cmd
}

// runServe contains the main server logic with support for multiple transports
func runServe(transport string, debugMode bool, enableOAuth bool,
	httpAddr, sseEndpoint, messageEndpoint, httpEndpoint string,
	metricsAddr string, tenancyMode string, staticTenants string) error {

	// Create the unified structured logger.
	logLevel := slog.LevelInfo
	if debugMode {
		logLevel = slog.LevelDebug
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: logLevel}))

	// Setup graceful shutdown - listen for both SIGINT and SIGTERM
	shutdownCtx, cancel := signal.NotifyContext(context.Background(),
		os.Interrupt, syscall.SIGTERM)
	defer cancel()

	// Collect server context options; OAuth may append more below.
	serverOpts := []server.ServerOption{
		server.WithSlogLogger(logger),
	}

	// OAuth 2.1 setup (SSE and streamable-http transports only).
	var oauthHandler *handler.Handler
	if enableOAuth {
		if transport == "stdio" {
			return fmt.Errorf("--enable-oauth is not supported with stdio transport")
		}

		oauthSettings, err := oauth.SettingsFromEnv(logger)
		if err != nil {
			return fmt.Errorf("invalid OAuth configuration: %w", err)
		}
		h, cleanup, err := oauth.NewHandler(shutdownCtx, oauthSettings, oauthProtectedPaths(transport, httpEndpoint), logger)
		if err != nil {
			return fmt.Errorf("failed to initialise OAuth handler: %w", err)
		}
		defer cleanup()
		oauthHandler = h

		// Parse static group map from env: JSON object of group → [tenant IDs].
		var groupMap map[string][]string
		if raw := os.Getenv("TENANCY_STATIC_GROUP_MAP"); raw != "" {
			if err := json.Unmarshal([]byte(raw), &groupMap); err != nil {
				return fmt.Errorf("TENANCY_STATIC_GROUP_MAP: invalid JSON: %w", err)
			}
		}

		tenancyResolver, err := tenancy.NewResolverForMode(
			tenancy.Mode(tenancyMode),
			parseTenants(staticTenants),
			groupMap,
		)
		if err != nil {
			return fmt.Errorf("failed to create tenancy resolver: %w", err)
		}

		serverOpts = append(serverOpts,
			server.WithOAuthEnabled(true),
			server.WithTenancyResolver(tenancyResolver),
		)

		logger.Info("OAuth 2.1 authentication enabled", "tenancy_mode", tenancyMode)
	}

	// Create server context
	serverContext, err := server.NewServerContext(shutdownCtx, serverOpts...)
	if err != nil {
		return fmt.Errorf("failed to create server context: %w", err)
	}
	defer func() {
		if err := serverContext.Shutdown(); err != nil {
			logger.Error("Error during server context shutdown", "error", err)
		}
	}()

	// Log configuration
	config := serverContext.PrometheusConfig()
	authMethod := "none"
	if config.Username != "" && config.Password != "" {
		authMethod = fmt.Sprintf("basic (username: %s)", config.Username)
	} else if config.Token != "" {
		authMethod = "bearer token"
	}
	logger.Info("Prometheus configuration",
		"url", config.URL,
		"auth", authMethod,
		"org_id", config.OrgID,
		"alertmanager_url", config.AlertmanagerURL,
	)

	// Initialise observability (metrics + tracing)
	metrics := observability.NewMetrics()
	health := &observability.Health{}

	tp, shutdownTracer, err := observability.NewTracerProvider(shutdownCtx, logger)
	if err != nil {
		return fmt.Errorf("failed to initialise OTel tracer: %w", err)
	}
	defer func() {
		if err := shutdownTracer(context.Background()); err != nil {
			logger.Error("Error flushing OTel spans", "error", err)
		}
	}()

	inst := observability.NewInstrumentor(metrics, tp)

	// Start observability HTTP server (/metrics, /healthz, /readyz) unless disabled.
	// Listen is called synchronously so a port-conflict error fails startup immediately.
	if metricsAddr != "" {
		mux := observability.NewServer(metrics, health)
		ln, err := observability.Listen(metricsAddr)
		if err != nil {
			return fmt.Errorf("failed to bind observability server: %w", err)
		}
		logger.Info("Observability server listening", "addr", metricsAddr)
		go func() {
			if err := observability.Serve(shutdownCtx, ln, mux); err != nil {
				logger.Error("Observability server stopped", "error", err)
			}
		}()
	}

	// Create MCP server
	mcpSrv := mcpserver.NewMCPServer("mcp-prometheus", rootCmd.Version,
		mcpserver.WithToolCapabilities(true),
		mcpserver.WithInputSchemaValidation(),
		brandmcpgo.WithIcon(prometheusLogo),
	)

	// Register Prometheus tools with observability instrumentation
	if err := prometheus.RegisterPrometheusTools(mcpSrv, serverContext, inst.Wrap); err != nil {
		return fmt.Errorf("failed to register Prometheus tools: %w", err)
	}

	// Mark server as ready after all tools are registered
	health.SetReady(true)

	logger.Info("Starting MCP Prometheus server", "transport", transport)

	// Start the appropriate server based on transport type
	switch transport {
	case "stdio":
		return runStdioServer(mcpSrv, logger)
	case "sse":
		return runSSEServer(mcpSrv, httpAddr, sseEndpoint, messageEndpoint, shutdownCtx, logger, oauthHandler)
	case "streamable-http":
		return runStreamableHTTPServer(mcpSrv, httpAddr, httpEndpoint, shutdownCtx, logger, oauthHandler)
	default:
		return fmt.Errorf("unsupported transport type: %s (supported: stdio, sse, streamable-http)", transport)
	}
}

// parseTenants splits a comma-separated tenant string into a trimmed, non-empty slice.
func parseTenants(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	result := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			result = append(result, p)
		}
	}
	return result
}

// serveHTTPWithShutdown binds a TCP listener, serves with the given handler, and
// shuts down gracefully when ctx is cancelled.
func serveHTTPWithShutdown(ctx context.Context, addr string, handler http.Handler) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", addr, err)
	}

	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("shutdown: %w", err)
		}
		return nil
	case err := <-errCh:
		return err
	}
}

// oauthProtectedPaths returns the MCP endpoint paths the OAuth server
// describes as protected resources of their own (RFC 9728), so that a token
// for "<issuer><path>" is accepted there. With the SSE transport a client
// presents one token at both the SSE and the message endpoint, so they stay
// under the issuer's resource.
func oauthProtectedPaths(transport, httpEndpoint string) []string {
	if transport == "streamable-http" {
		return []string{httpEndpoint}
	}
	return nil
}

// registerOAuthRoutes mounts all OAuth 2.1 endpoints onto mux and wraps each
// MCP handler with ValidateToken middleware.
func registerOAuthRoutes(mux *http.ServeMux, h *handler.Handler, mcpPath string, mcpHandlers map[string]http.Handler) {
	h.RegisterAuthorizationServerMetadataRoutes(mux)
	h.RegisterProtectedResourceMetadataRoutes(mux, mcpPath)
	mux.HandleFunc("/oauth/authorize", h.ServeAuthorization)
	mux.HandleFunc("/oauth/callback", h.ServeCallback)
	mux.HandleFunc("/oauth/token", h.ServeToken)
	mux.HandleFunc("/oauth/register", h.ServeClientRegistration)
	mux.HandleFunc("/oauth/revoke", h.ServeTokenRevocation)
	for path, handler := range mcpHandlers {
		mux.Handle(path, h.ValidateToken(handler))
	}
}

// runStdioServer runs the server with STDIO transport
func runStdioServer(mcpSrv *mcpserver.MCPServer, logger *slog.Logger) error {
	// Start the server in a goroutine so we can handle shutdown signals
	serverDone := make(chan error, 1)
	go func() {
		defer close(serverDone)
		if err := mcpserver.ServeStdio(mcpSrv); err != nil {
			serverDone <- err
		}
	}()

	// Wait for server completion
	if err := <-serverDone; err != nil {
		return fmt.Errorf("server stopped with error: %w", err)
	}
	logger.Info("Server stopped normally")

	logger.Info("Server gracefully stopped")
	return nil
}

// runSSEServer runs the server with SSE transport.
// When oauthHandler is non-nil, a custom HTTP mux is built with OAuth 2.1
// endpoints and the SSE/message paths are protected with ValidateToken.
func runSSEServer(mcpSrv *mcpserver.MCPServer, addr, sseEndpoint, messageEndpoint string, ctx context.Context, logger *slog.Logger, oauthHandler *handler.Handler) error {
	logger.Debug("SSE server configuration", "addr", addr, "sse_endpoint", sseEndpoint, "message_endpoint", messageEndpoint, "oauth", oauthHandler != nil)

	sseServer := mcpserver.NewSSEServer(mcpSrv,
		mcpserver.WithSSEEndpoint(sseEndpoint),
		mcpserver.WithMessageEndpoint(messageEndpoint),
	)

	logger.Info("SSE server starting", "addr", addr, "sse_endpoint", sseEndpoint, "message_endpoint", messageEndpoint)

	if oauthHandler != nil {
		// OAuth path: custom mux with protected MCP routes.
		mux := http.NewServeMux()
		registerOAuthRoutes(mux, oauthHandler, sseEndpoint, map[string]http.Handler{
			sseEndpoint:     sseServer.SSEHandler(),
			messageEndpoint: sseServer.MessageHandler(),
		})
		logger.Info("OAuth 2.1 endpoints mounted", "path", "/oauth/*")
		return serveHTTPWithShutdown(ctx, addr, mux)
	}

	// No OAuth: use the SSE server's built-in Start/Shutdown lifecycle.
	serverDone := make(chan error, 1)
	go func() {
		defer close(serverDone)
		if err := sseServer.Start(addr); err != nil {
			serverDone <- err
		}
	}()

	select {
	case <-ctx.Done():
		logger.Info("Shutdown signal received, stopping SSE server")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := sseServer.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("error shutting down SSE server: %w", err)
		}
	case err := <-serverDone:
		if err != nil {
			return fmt.Errorf("SSE server stopped with error: %w", err)
		}
	}

	logger.Info("SSE server gracefully stopped")
	return nil
}

// runStreamableHTTPServer runs the server with Streamable HTTP transport.
// When oauthHandler is non-nil, MCP requests are protected with ValidateToken.
func runStreamableHTTPServer(mcpSrv *mcpserver.MCPServer, addr, endpoint string, ctx context.Context, logger *slog.Logger, oauthHandler *handler.Handler) error {
	httpServer := mcpserver.NewStreamableHTTPServer(mcpSrv,
		mcpserver.WithEndpointPath(endpoint),
	)

	logger.Info("Streamable HTTP server starting", "addr", addr, "endpoint", endpoint)

	if oauthHandler != nil {
		// OAuth path: custom mux with protected MCP route.
		mux := http.NewServeMux()
		registerOAuthRoutes(mux, oauthHandler, endpoint, map[string]http.Handler{
			endpoint: httpServer,
		})
		logger.Info("OAuth 2.1 endpoints mounted", "path", "/oauth/*")
		return serveHTTPWithShutdown(ctx, addr, mux)
	}

	// No OAuth: use the streamable HTTP server's built-in lifecycle.
	serverDone := make(chan error, 1)
	go func() {
		defer close(serverDone)
		if err := httpServer.Start(addr); err != nil {
			serverDone <- err
		}
	}()

	select {
	case <-ctx.Done():
		logger.Info("Shutdown signal received, stopping HTTP server")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("error shutting down HTTP server: %w", err)
		}
	case err := <-serverDone:
		if err != nil {
			return fmt.Errorf("HTTP server stopped with error: %w", err)
		}
	}

	logger.Info("HTTP server gracefully stopped")
	return nil
}
