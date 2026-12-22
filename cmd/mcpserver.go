package cmd

import (
	"context"
	"log/slog"
	"time"

	"github.com/giantswarm/mcp-oauth/handler"
	brandmcpgo "github.com/giantswarm/mcp-toolkit/brand/mcpgo"
	"github.com/giantswarm/mcp-toolkit/toolpolicy"
	policymcpgo "github.com/giantswarm/mcp-toolkit/toolpolicy/mcpgo"
	mcpotel "github.com/mark3labs/mcp-go/otel"
	mcpserver "github.com/mark3labs/mcp-go/server"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
)

const (
	// serverName is the server's MCP implementation name and its telemetry service name.
	serverName = "mcp-prometheus"

	// toolTimeout bounds one tool call. The tools' own query timeouts, 30 to
	// 60 seconds unless the caller sets one, end first. The chart's HTTPRoute
	// timeout stays above it.
	toolTimeout = 2 * time.Minute
)

// newMCPServer builds the MCP server without its tools. Trace context comes
// from the request's _meta where the client sends it, and otherwise from the
// HTTP request's span. The tools bound their own results, so the tool policy
// sets no size limit: it would refuse a large result instead of shortening it.
func newMCPServer(version string, logger *slog.Logger) *mcpserver.MCPServer {
	return mcpserver.NewMCPServer(serverName, version,
		mcpserver.WithToolCapabilities(false),
		mcpserver.WithInputSchemaValidation(),
		mcpserver.WithTracer(mcpotel.NewTracer(otel.Tracer("github.com/giantswarm/mcp-prometheus"))),
		mcpotel.WithServerMetaPropagator(propagation.TraceContext{}),
		policymcpgo.New(toolpolicy.Options{
			Timeout: toolTimeout,
			Logger:  logger,
			User:    auditUser,
		}),
		brandmcpgo.WithIcon(prometheusLogo),
	)
}

// auditUser is the validated caller for the tool audit log: issuer, subject
// and actor, no profile fields.
func auditUser(ctx context.Context) slog.LogValuer {
	userInfo, ok := handler.UserInfoFromContext(ctx)
	if !ok || userInfo == nil {
		return nil
	}
	return userInfo
}
