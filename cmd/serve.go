package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/giantswarm/mcp-oauth/handler"
	"github.com/giantswarm/mcp-toolkit/httpx"
	"github.com/giantswarm/mcp-toolkit/telemetry/logging"
	"github.com/giantswarm/mcp-toolkit/telemetry/metrics"
	"github.com/giantswarm/mcp-toolkit/telemetry/tracing"
	mcpserver "github.com/mark3labs/mcp-go/server"
	"github.com/spf13/cobra"

	"github.com/giantswarm/mcp-prometheus/internal/oauth"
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
  - sse: HTTP+SSE, deprecated by the MCP specification: use streamable-http
  - streamable-http: Streamable HTTP transport, stateless

The HTTP transports serve /healthz and /readyz on the same address.

Environment Variables:
  PROMETHEUS_URL      - Optional: default Prometheus server URL
  PROMETHEUS_ORGID    - Optional: Organization ID for multi-tenant setups (takes precedence over tool parameters)
  PROMETHEUS_USERNAME - Optional: Basic auth username
  PROMETHEUS_PASSWORD - Optional: Basic auth password
  PROMETHEUS_TOKEN    - Optional: Bearer token for authentication
  ALERTMANAGER_URL    - Optional: Alertmanager base URL for get_alertmanager_alerts
                        (Mimir: http://mimir-gateway.mimir/alertmanager); shares the auth above

HTTP transports:
  MCP_ALLOWED_HOSTS    - Optional: comma-separated Host values to accept, for a proxy that forwards to loopback
  MCP_ALLOWED_ORIGINS  - Optional: comma-separated browser origins to trust besides the server's own

Telemetry (OpenTelemetry's own variables, such as):
  OTEL_EXPORTER_OTLP_ENDPOINT   - Export traces and metrics over OTLP
  OTEL_METRICS_EXPORTER         - prometheus serves /metrics on OTEL_EXPORTER_PROMETHEUS_HOST:OTEL_EXPORTER_PROMETHEUS_PORT
                                  (default localhost:9464)

OAuth 2.1 (when --enable-oauth is set), read by mcp-oauth's oauthconfig:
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
			return runServe(httpConfig{
				Transport:       transport,
				Addr:            httpAddr,
				SSEEndpoint:     sseEndpoint,
				MessageEndpoint: messageEndpoint,
				HTTPEndpoint:    httpEndpoint,
			}, debugMode, enableOAuth, tenancyMode, staticTenants)
		},
	}

	// Add flags for configuring the server
	cmd.Flags().BoolVar(&debugMode, "debug", false, "Enable debug logging (default: false)")
	cmd.Flags().BoolVar(&enableOAuth, "enable-oauth", false, "Enable OAuth 2.1 authentication (requires the OAUTH_* env vars of mcp-oauth, including the OAUTH_DEX_* or OAUTH_GOOGLE_* ones of the selected OAUTH_PROVIDER; sse/streamable-http only)")

	// Transport flags
	cmd.Flags().StringVar(&transport, "transport", "stdio", "Transport type: stdio, streamable-http, or sse (deprecated)")
	cmd.Flags().StringVar(&httpAddr, "http-addr", ":8080", "HTTP server address (for sse and streamable-http transports)")
	cmd.Flags().StringVar(&sseEndpoint, "sse-endpoint", "/sse", "SSE endpoint path (for sse transport)")
	cmd.Flags().StringVar(&messageEndpoint, "message-endpoint", "/message", "Message endpoint path (for sse transport)")
	cmd.Flags().StringVar(&httpEndpoint, "http-endpoint", "/mcp", "HTTP endpoint path (for streamable-http transport)")
	cmd.Flags().StringVar(&metricsAddr, "metrics-addr", "", "No effect")
	_ = cmd.Flags().MarkDeprecated("metrics-addr", "it has no effect: set OTEL_METRICS_EXPORTER=prometheus and OTEL_EXPORTER_PROMETHEUS_PORT; /healthz and /readyz are served on --http-addr")

	// Tenancy flags (only relevant when --enable-oauth is set)
	cmd.Flags().StringVar(&tenancyMode, "tenancy-mode", string(tenancy.ModeGrafanaOrganization),
		"Tenancy resolution mode when OAuth is enabled: grafana-organization, static, or none (single-tenant Prometheus: OAuth authenticates the caller, no tenant header is injected)")
	cmd.Flags().StringVar(&staticTenants, "static-tenants", "",
		"Comma-separated Mimir tenant IDs for all authenticated users (--tenancy-mode=static only)")

	return cmd
}

// telemetryShutdownTimeout bounds each telemetry flush on shutdown.
const telemetryShutdownTimeout = 5 * time.Second

// runServe runs the server on the configured transport until SIGINT or SIGTERM.
func runServe(cfg httpConfig, debugMode, enableOAuth bool, tenancyMode, staticTenants string) error {
	if err := validateTransport(cfg.Transport); err != nil {
		return err
	}

	logLevel := slog.LevelInfo
	if debugMode {
		logLevel = slog.LevelDebug
	}
	logger := slog.New(logging.WithTraceContextAttrs(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: logLevel})))

	shutdownCtx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	shutdownTracing, err := tracing.Init(shutdownCtx, tracing.WithServiceName(serverName), tracing.WithServiceVersion(rootCmd.Version))
	if err != nil {
		return fmt.Errorf("failed to initialise tracing: %w", err)
	}
	defer flushTelemetry(logger, "traces", shutdownTracing)

	shutdownMetrics, err := metrics.Init(shutdownCtx, metrics.WithServiceName(serverName), metrics.WithServiceVersion(rootCmd.Version))
	if err != nil {
		return fmt.Errorf("failed to initialise metrics: %w", err)
	}
	defer flushTelemetry(logger, "metrics", shutdownMetrics)

	serverOpts := []server.ServerOption{
		server.WithSlogLogger(logger),
	}

	var oauthHandler *handler.Handler
	if enableOAuth {
		if cfg.Transport == transportStdio {
			return fmt.Errorf("--enable-oauth is not supported with stdio transport")
		}

		oauthSettings, err := oauth.SettingsFromEnv(logger)
		if err != nil {
			return fmt.Errorf("invalid OAuth configuration: %w", err)
		}
		h, cleanup, err := oauth.NewHandler(shutdownCtx, oauthSettings, oauthProtectedPaths(cfg.Transport, cfg.HTTPEndpoint), logger)
		if err != nil {
			return fmt.Errorf("failed to initialise OAuth handler: %w", err)
		}
		defer cleanup()
		oauthHandler = h

		// Parse static group map from env: JSON object of group → [tenant IDs].
		var groupMap map[string][]string
		if raw := os.Getenv(tenancy.EnvStaticGroupMap); raw != "" {
			if err := json.Unmarshal([]byte(raw), &groupMap); err != nil {
				return fmt.Errorf("%s: invalid JSON: %w", tenancy.EnvStaticGroupMap, err)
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

	serverContext, err := server.NewServerContext(shutdownCtx, serverOpts...)
	if err != nil {
		return fmt.Errorf("failed to create server context: %w", err)
	}
	defer func() {
		if err := serverContext.Shutdown(); err != nil {
			logger.Error("Error during server context shutdown", "error", err)
		}
	}()

	config := serverContext.PrometheusConfig()
	authMethod := "none"
	if config.Username != "" && config.Password != "" {
		authMethod = "basic"
	} else if config.Token != "" {
		authMethod = "bearer token"
	}
	logger.Info("Prometheus configuration",
		"url", logging.RedactHost(config.URL),
		"auth", authMethod,
		"org_id", config.OrgID,
		"alertmanager_url", logging.RedactHost(config.AlertmanagerURL),
	)

	mcpSrv := newMCPServer(rootCmd.Version, logger)
	if err := prometheus.RegisterPrometheusTools(mcpSrv, serverContext); err != nil {
		return fmt.Errorf("failed to register Prometheus tools: %w", err)
	}

	logger.Info("Starting MCP Prometheus server", "transport", cfg.Transport)
	if cfg.Transport == transportStdio {
		if err := mcpserver.ServeStdio(mcpSrv); err != nil {
			return fmt.Errorf("server stopped with error: %w", err)
		}
		return nil
	}

	warnHTTPDeprecations(logger, cfg, oauthHandler != nil)
	return serveHTTP(shutdownCtx, cfg, mcpSrv, oauthHandler, httpx.OriginPolicyFromEnv(), logger)
}

// flushTelemetry exports what one signal still holds and closes its exporter.
func flushTelemetry(logger *slog.Logger, signalName string, shutdown func(context.Context) error) {
	ctx, cancel := context.WithTimeout(context.Background(), telemetryShutdownTimeout)
	defer cancel()
	if err := shutdown(ctx); err != nil {
		logger.Error("Telemetry shutdown failed", "signal", signalName, "error", err)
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
