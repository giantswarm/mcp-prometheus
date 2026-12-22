package cmd

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/giantswarm/mcp-oauth/handler"
	"github.com/giantswarm/mcp-oauth/oauthtest"
	"github.com/stretchr/testify/require"

	"github.com/giantswarm/mcp-prometheus/internal/oauth"
)

// setChainEnv sets the environment the chart renders for an installation that
// signs people in with idp as Dex and trusts ID tokens forwarded for
// oauthtest.ClientID.
func setChainEnv(t *testing.T, idp *oauthtest.IdP, jwksHosts string) {
	t.Helper()
	for name, value := range map[string]string{
		"OAUTH_ISSUER":                           "https://mcp.example.com",
		"OAUTH_ENCRYPTION_KEY":                   "",
		"OAUTH_PROVIDER":                         "dex",
		"OAUTH_ALLOW_PUBLIC_CLIENT_REGISTRATION": "false",
		"MCP_OAUTH_ALLOW_PRIVATE_IP_JWKS":        "false",
		"MCP_OAUTH_ALLOW_PRIVATE_URLS":           "",
		"OAUTH_ALLOW_PRIVATE_URLS":               "",
		"OAUTH_ALLOW_PRIVATE_IP_JWKS_HOSTS":      jwksHosts,
		"OAUTH_DEX_REDIRECT_URL":                 "https://mcp.example.com/oauth/callback",
		"OAUTH_TRUSTED_AUDIENCES":                oauthtest.ClientID,
		"OAUTH_STORAGE_BACKEND":                  "",
		"OAUTH_DEX_ISSUER_URL":                   idp.Issuer,
		"OAUTH_DEX_CLIENT_ID":                    "mcp-prometheus",
		"OAUTH_DEX_CLIENT_SECRET":                "lab-only",
		"OAUTH_DEX_CA_FILE":                      idp.CAFile,
	} {
		t.Setenv(name, value)
	}
}

// callThroughChain sends one request to /mcp with bearer through the
// production OAuth configuration, handler and routes, and returns the status
// and the caller the MCP handler saw.
func callThroughChain(t *testing.T, bearer string) (int, string) {
	t.Helper()
	settings, err := oauth.SettingsFromEnv(slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	h, cleanup, err := oauth.NewHandler(t.Context(), settings, oauthProtectedPaths(transportStreamableHTTP, mcpPath), slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	t.Cleanup(cleanup)

	var caller string
	mux := http.NewServeMux()
	mux.Handle(mcpPath, h.ValidateToken(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if info, ok := handler.UserInfoFromContext(r.Context()); ok {
			caller = info.Email
		}
		w.WriteHeader(http.StatusNoContent)
	})))
	h.RegisterOAuthRoutes(mux, handler.OAuthRoutesOptions{MCPPath: mcpPath, IncludeMetadata: true})
	req := httptest.NewRequest(http.MethodPost, mcpPath, nil)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec.Code, caller
}

// TestForwardedTokenThroughTheProductionChain validates a forwarded id_token
// against a Dex on a private address with no private-address setting: the
// issuer host's JWKS is allowed by the library.
func TestForwardedTokenThroughTheProductionChain(t *testing.T) {
	idp := oauthtest.New(t)
	setChainEnv(t, idp, "")

	code, caller := callThroughChain(t, idp.IDToken(t, []string{oauthtest.ClientID}, nil))
	require.Equal(t, http.StatusNoContent, code)
	require.Equal(t, oauthtest.Email, caller)

	code, _ = callThroughChain(t, idp.IDToken(t, []string{"someone-else"}, nil))
	require.Equal(t, http.StatusUnauthorized, code, "an untrusted audience is refused")

	code, _ = callThroughChain(t, "")
	require.Equal(t, http.StatusUnauthorized, code, "no token, no MCP")
}

// TestJWKSOnAnotherPrivateHost pins the split-host case: a jwks_uri on a host
// other than the issuer's that resolves privately is refused until that host
// is listed in OAUTH_ALLOW_PRIVATE_IP_JWKS_HOSTS.
func TestJWKSOnAnotherPrivateHost(t *testing.T) {
	idp := oauthtest.New(t, oauthtest.WithJWKSOnKeysHost())
	token := idp.IDToken(t, []string{oauthtest.ClientID}, nil)

	setChainEnv(t, idp, "")
	code, _ := callThroughChain(t, token)
	require.Equal(t, http.StatusUnauthorized, code, "an unlisted private JWKS host is refused")

	setChainEnv(t, idp, oauthtest.KeysHost)
	code, caller := callThroughChain(t, token)
	require.Equal(t, http.StatusNoContent, code)
	require.Equal(t, oauthtest.Email, caller)
}
