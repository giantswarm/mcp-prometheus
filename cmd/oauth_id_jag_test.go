package cmd

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/giantswarm/mcp-oauth/handler"
	"github.com/giantswarm/mcp-oauth/server"
	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/stretchr/testify/require"

	"github.com/giantswarm/mcp-prometheus/internal/oauth"
)

const (
	authorizationServerIssuer = "https://mcp.example.com"
	resourceIdentifier        = authorizationServerIssuer + "/mcp"
	idJAGClientID             = "https://muster.example.com/.well-known/oauth-client-id-jag.json"
	idJAGClientKeyID          = "muster-key"
)

// idJAGChain is the production OAuth configuration, handler and routes of a
// streamable-http server that exchanges the private Dex's ID-JAGs for access tokens for a client
// whose Client ID Metadata Document is pinned.
type idJAGChain struct {
	idp       *privateIdP
	clientKey *ecdsa.PrivateKey
	mux       *http.ServeMux
	caller    string
}

func newIDJAGChain(t *testing.T) *idJAGChain {
	t.Helper()
	idp := newPrivateIdP(t, "")
	idp.setEnv(t, "")
	clientKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	issuers, err := json.Marshal([]map[string]any{{
		"issuer":                  idp.issuer,
		"jwksURI":                 idp.issuer + "/keys",
		"audiences":               []string{resourceIdentifier},
		"caFile":                  idp.caFile,
		"allowPrivateIPJWKSHosts": []string{privateIssuerHost},
		"idPAuthorizationServer":  true,
	}})
	require.NoError(t, err)
	documents, err := json.Marshal([]map[string]any{{
		"client_id":                             idJAGClientID,
		"client_name":                           "muster",
		"software_id":                           "a field the server does not model",
		"grant_types":                           []string{server.GrantTypeJWTBearer},
		"token_endpoint_auth_methods_supported": []string{"private_key_jwt"},
		"token_endpoint_auth_signing_alg":       "ES256",
		"jwks": jose.JSONWebKeySet{Keys: []jose.JSONWebKey{
			{Key: clientKey.Public(), KeyID: idJAGClientKeyID, Algorithm: string(jose.ES256), Use: "sig"},
		}},
	}})
	require.NoError(t, err)
	encryptionKey := make([]byte, 32)
	_, err = rand.Read(encryptionKey)
	require.NoError(t, err)
	t.Setenv("MCP_OAUTH_ISSUER", authorizationServerIssuer)
	t.Setenv("MCP_OAUTH_ENCRYPTION_KEY", base64.StdEncoding.EncodeToString(encryptionKey))
	t.Setenv("OAUTH_ACCESS_TOKEN_FORMAT", "jwt")
	t.Setenv("OAUTH_TRUSTED_ISSUERS", string(issuers))
	t.Setenv("OAUTH_PRE_REGISTERED_CLIENT_ID_METADATA_DOCUMENTS", string(documents))

	cfg, err := oauth.ConfigFromEnv()
	require.NoError(t, err)
	h, cleanup, err := oauth.NewHandler(t.Context(), cfg, oauthProtectedPaths("streamable-http", "/mcp"), slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	t.Cleanup(cleanup)

	chain := &idJAGChain{idp: idp, clientKey: clientKey, mux: http.NewServeMux()}
	registerOAuthRoutes(chain.mux, h, "/mcp", map[string]http.Handler{
		"/mcp": http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if info, ok := handler.UserInfoFromContext(r.Context()); ok {
				chain.caller = info.Email
			}
			w.WriteHeader(http.StatusNoContent)
		}),
	})
	return chain
}

// idJAG is an ID-JAG the private Dex issues to the pinned client for resource.
func (c *idJAGChain) idJAG(t *testing.T, resource string) string {
	t.Helper()
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: c.idp.key},
		(&jose.SignerOptions{}).WithHeader("kid", privateTestKID).WithType("oauth-id-jag+jwt"))
	require.NoError(t, err)
	now := time.Now()
	token, err := jwt.Signed(signer).Claims(map[string]any{
		"iss": c.idp.issuer, "sub": "sub-admin", "aud": authorizationServerIssuer, "client_id": idJAGClientID,
		"resource": resource, "jti": rand.Text(), "iat": now.Unix(), "exp": now.Add(time.Minute).Unix(),
	}).Claims(labAdminClaims()).Serialize()
	require.NoError(t, err)
	return token
}

// requestAccessToken sends an Access Token Request with the JWT bearer grant
// and assertion (draft-ietf-oauth-identity-assertion-authz-grant section
// 4.4), authenticating the pinned client with private_key_jwt.
func (c *idJAGChain) requestAccessToken(t *testing.T, assertion string) (int, map[string]any) {
	t.Helper()
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: c.clientKey},
		(&jose.SignerOptions{}).WithHeader("kid", idJAGClientKeyID).WithType("client-authentication+jwt"))
	require.NoError(t, err)
	now := time.Now()
	clientAssertion, err := jwt.Signed(signer).Claims(map[string]any{
		"iss": idJAGClientID, "sub": idJAGClientID, "aud": authorizationServerIssuer,
		"jti": rand.Text(), "iat": now.Unix(), "exp": now.Add(time.Minute).Unix(),
	}).Serialize()
	require.NoError(t, err)
	form := url.Values{
		"grant_type":            {server.GrantTypeJWTBearer},
		"assertion":             {assertion},
		"client_assertion_type": {server.ClientAssertionTypeJWTBearer},
		"client_assertion":      {clientAssertion},
	}
	request := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()
	c.mux.ServeHTTP(recorder, request)
	var body map[string]any
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
	return recorder.Code, body
}

func (c *idJAGChain) callMCP(t *testing.T, bearer string) int {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	request.Header.Set("Authorization", "Bearer "+bearer)
	recorder := httptest.NewRecorder()
	c.mux.ServeHTTP(recorder, request)
	return recorder.Code
}

// TestIDJAGAccessTokenRequestThroughTheProductionChain exchanges an ID-JAG for
// an access token for the MCP endpoint's resource
// (draft-ietf-oauth-identity-assertion-authz-grant section 4.4) and calls the
// endpoint with it.
func TestIDJAGAccessTokenRequestThroughTheProductionChain(t *testing.T) {
	chain := newIDJAGChain(t)

	recorder := httptest.NewRecorder()
	chain.mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/.well-known/oauth-protected-resource/mcp", nil))
	require.Equal(t, http.StatusOK, recorder.Code)
	var metadata struct {
		Resource string `json:"resource"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &metadata))
	require.Equal(t, resourceIdentifier, metadata.Resource, "RFC 9728 section 3.3: the metadata names the resource its URL was derived from")

	code, body := chain.requestAccessToken(t, chain.idJAG(t, resourceIdentifier))
	require.Equal(t, http.StatusOK, code, body)
	require.NotContains(t, body, "refresh_token")
	accessToken, _ := body["access_token"].(string)
	parsed, err := jwt.ParseSigned(accessToken, []jose.SignatureAlgorithm{jose.ES256})
	require.NoError(t, err)
	var claims jwt.Claims
	require.NoError(t, parsed.UnsafeClaimsWithoutVerification(&claims))
	require.Equal(t, jwt.Audience{resourceIdentifier}, claims.Audience)

	require.Equal(t, http.StatusNoContent, chain.callMCP(t, accessToken))
	require.Equal(t, labAdminClaims()["email"], chain.caller)
}

func TestIDJAGAccessTokenRequestRefusals(t *testing.T) {
	chain := newIDJAGChain(t)

	code, body := chain.requestAccessToken(t, chain.idJAG(t, authorizationServerIssuer+"/other"))
	require.Equal(t, http.StatusBadRequest, code, "a resource this server does not serve is refused: %v", body)

	grant := chain.idJAG(t, resourceIdentifier)
	require.Equal(t, http.StatusUnauthorized, chain.callMCP(t, grant), "an ID-JAG is a grant, not an access token")

	request := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	recorder := httptest.NewRecorder()
	chain.mux.ServeHTTP(recorder, request)
	require.Equal(t, http.StatusUnauthorized, recorder.Code)
	require.Contains(t, recorder.Header().Get("WWW-Authenticate"),
		`resource_metadata="`+authorizationServerIssuer+`/.well-known/oauth-protected-resource/mcp"`,
		"MCP authorization: a 401 points at the endpoint's protected resource metadata (RFC 9728 section 5.1)")
}
