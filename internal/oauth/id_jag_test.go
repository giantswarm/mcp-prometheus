package oauth

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/go-jose/go-jose/v4"
	"github.com/stretchr/testify/require"

	"github.com/giantswarm/mcp-oauth/server"
)

const (
	testIdPIssuer      = "https://dex.example.com"
	testIDJAGClientID  = "https://muster.example.com/.well-known/oauth-client-id-jag.json"
	idJAGGrantProfile  = "urn:ietf:params:oauth:grant-profile:id-jag"
	jwtBearerGrantType = "urn:ietf:params:oauth:grant-type:jwt-bearer" // #nosec G101 -- grant type URN, not a credential
)

// setIDJAGEnv sets the variables that let a client redeem the IdP's ID-JAGs:
// the IdP as an IdP Authorization Server, JWT access tokens and the client's
// pinned private_key_jwt Client ID Metadata Document.
func setIDJAGEnv(t *testing.T, accessTokenFormat string) {
	t.Helper()
	tlsServer := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(tlsServer.Close)
	caFile := filepath.Join(t.TempDir(), "ca.crt")
	require.NoError(t, os.WriteFile(caFile, pemEncodeCert(t, tlsServer.Certificate()), 0o600))

	issuers, err := json.Marshal([]map[string]any{{
		"issuer":                 testIdPIssuer,
		"jwksURI":                testIdPIssuer + "/keys",
		"audiences":              []string{testMCPIssuer},
		"caFile":                 caFile,
		"idPAuthorizationServer": true,
	}})
	require.NoError(t, err)
	t.Setenv("OAUTH_TRUSTED_ISSUERS", string(issuers))
	t.Setenv("OAUTH_ACCESS_TOKEN_FORMAT", accessTokenFormat)
	t.Setenv("OAUTH_RESOURCE", testMCPIssuer+"/mcp")
	t.Setenv("OAUTH_PRE_REGISTERED_CLIENT_ID_METADATA_DOCUMENTS", idJAGClientDocument(t))
}

// idJAGClientDocument is a confidential client's metadata document that only
// redeems ID-JAGs, with its public key inline.
func idJAGClientDocument(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	jwks := jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: key.Public(), KeyID: "k1", Algorithm: "ES256", Use: "sig"}}}
	document, err := json.Marshal([]map[string]any{{
		"client_id":                             testIDJAGClientID,
		"client_name":                           "muster",
		"grant_types":                           []string{jwtBearerGrantType},
		"token_endpoint_auth_methods_supported": []string{"private_key_jwt"},
		"token_endpoint_auth_signing_alg":       "ES256",
		"jwks":                                  jwks,
	}})
	require.NoError(t, err)
	return string(document)
}

func TestConfigFromEnvReadsIDJAGSettings(t *testing.T) {
	setIDJAGEnv(t, "jwt")

	cfg, err := ConfigFromEnv()
	require.NoError(t, err)
	require.Equal(t, "jwt", cfg.AccessTokenFormat)
	require.Equal(t, testMCPIssuer+"/mcp", cfg.Resource)
	require.Equal(t, testMCPIssuer+"/mcp", serverConfig(cfg).ResourceIdentifier)
	require.Len(t, cfg.TrustedIssuers, 1)
	require.Equal(t, testIdPIssuer, cfg.TrustedIssuers[0].Issuer)
	require.True(t, cfg.TrustedIssuers[0].IdPAuthorizationServer)
	require.Len(t, cfg.PreRegisteredClientIDMetadataDocuments, 1)
	require.Equal(t, testIDJAGClientID, cfg.PreRegisteredClientIDMetadataDocuments[0].ClientID)
	require.Equal(t, []string{"private_key_jwt"}, cfg.PreRegisteredClientIDMetadataDocuments[0].TokenEndpointAuthMethodsSupported)
}

func TestConfigFromEnvRefusesMalformedClientIDMetadataDocuments(t *testing.T) {
	for name, value := range map[string]string{
		"not JSON":      "{",
		"unknown field": `[{"client_id":"` + testIDJAGClientID + `","unknown":true}]`,
		"trailing data": `[] []`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("OAUTH_PRE_REGISTERED_CLIENT_ID_METADATA_DOCUMENTS", value)
			_, err := ConfigFromEnv()
			require.ErrorContains(t, err, "OAUTH_PRE_REGISTERED_CLIENT_ID_METADATA_DOCUMENTS")
		})
	}
}

// TestNewHandlerAdvertisesIDJAGRedemption checks that the configured server
// offers the jwt-bearer grant with the ID-JAG profile (draft-ietf-oauth-
// identity-assertion-authz-grant section 7.2), which clients such as muster
// require before redeeming an ID-JAG.
func TestNewHandlerAdvertisesIDJAGRedemption(t *testing.T) {
	setIDJAGEnv(t, "jwt")
	cfg, err := ConfigFromEnv()
	require.NoError(t, err)
	fromEnv := cfg
	cfg = googleConfig()
	cfg.TrustedIssuers = fromEnv.TrustedIssuers
	cfg.AccessTokenFormat = fromEnv.AccessTokenFormat
	cfg.PreRegisteredClientIDMetadataDocuments = fromEnv.PreRegisteredClientIDMetadataDocuments

	h, cleanup, err := NewHandler(t.Context(), cfg, slog.Default())
	require.NoError(t, err)
	defer cleanup()

	recorder := httptest.NewRecorder()
	h.ServeAuthorizationServerMetadata(recorder, httptest.NewRequest(http.MethodGet, "/.well-known/oauth-authorization-server", nil))
	require.Equal(t, http.StatusOK, recorder.Code)
	var metadata struct {
		GrantTypesSupported                 []string `json:"grant_types_supported"`
		AuthorizationGrantProfilesSupported []string `json:"authorization_grant_profiles_supported"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &metadata))
	require.Contains(t, metadata.GrantTypesSupported, jwtBearerGrantType)
	require.Equal(t, []string{idJAGGrantProfile}, metadata.AuthorizationGrantProfilesSupported)
}

func TestNewHandlerIDJAGRequiresJWTAccessTokens(t *testing.T) {
	setIDJAGEnv(t, "")
	fromEnv, err := ConfigFromEnv()
	require.NoError(t, err)
	cfg := googleConfig()
	cfg.TrustedIssuers = fromEnv.TrustedIssuers

	_, _, err = NewHandler(t.Context(), cfg, slog.Default())
	require.Error(t, err)
}

func TestServerConfigCarriesIDJAGSettings(t *testing.T) {
	documents := []server.ClientMetadata{{ClientID: testIDJAGClientID}}
	got := serverConfig(Config{AccessTokenFormat: "jwt", PreRegisteredClientIDMetadataDocuments: documents})
	require.True(t, got.IsJWTAccessTokenFormat())
	require.Equal(t, documents, got.PreRegisteredClientIDMetadataDocuments)
}
