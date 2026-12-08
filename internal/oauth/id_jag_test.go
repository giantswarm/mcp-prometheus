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
	testIdPIssuer     = "https://dex.example.com"
	testIDJAGClientID = "https://muster.example.com/oauth/id-jag-client.json"
)

// setIDJAGEnv sets the variables that let a client exchange the IdP's ID-JAGs for access tokens:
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
		"audiences":              []string{testMCPIssuer + "/mcp"},
		"caFile":                 caFile,
		"idPAuthorizationServer": true,
	}})
	require.NoError(t, err)
	t.Setenv("OAUTH_TRUSTED_ISSUERS", string(issuers))
	t.Setenv("OAUTH_ACCESS_TOKEN_FORMAT", accessTokenFormat)
	t.Setenv("OAUTH_PRE_REGISTERED_CLIENT_ID_METADATA_DOCUMENTS", idJAGClientIDMetadataDocument(t))
}

// idJAGClientIDMetadataDocument is a confidential client's metadata document that only
// exchanges ID-JAGs for access tokens, with its public key inline.
func idJAGClientIDMetadataDocument(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	jwks := jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: key.Public(), KeyID: "k1", Algorithm: "ES256", Use: "sig"}}}
	document, err := json.Marshal([]map[string]any{{
		"client_id":                             testIDJAGClientID,
		"client_name":                           "muster",
		"grant_types":                           []string{server.GrantTypeJWTBearer},
		"token_endpoint_auth_methods_supported": []string{"private_key_jwt"},
		"token_endpoint_auth_signing_alg":       "ES256",
		"jwks":                                  jwks,
	}})
	require.NoError(t, err)
	return string(document)
}

func TestSettingsFromEnvReadsIDJAGSettings(t *testing.T) {
	setGoogleEnv(t)
	setIDJAGEnv(t, "jwt")

	settings, err := SettingsFromEnv(discardLogger)
	require.NoError(t, err)
	require.True(t, settings.Server.IsJWTAccessTokenFormat())
	require.Len(t, settings.TrustedIssuers, 1)
	require.Equal(t, testIdPIssuer, settings.TrustedIssuers[0].Issuer)
	require.True(t, settings.TrustedIssuers[0].IdPAuthorizationServer)
	documents := settings.Server.PreRegisteredClientIDMetadataDocuments
	require.Len(t, documents, 1)
	require.Equal(t, testIDJAGClientID, documents[0].ClientID)
	require.Equal(t, []string{"private_key_jwt"}, documents[0].TokenEndpointAuthMethodsSupported)
}

func TestSettingsFromEnvRefusesMalformedClientIDMetadataDocuments(t *testing.T) {
	for name, value := range map[string]string{
		"not JSON":      "{",
		"not an array":  `{"client_id":"` + testIDJAGClientID + `"}`,
		"trailing data": `[] []`,
	} {
		t.Run(name, func(t *testing.T) {
			setGoogleEnv(t)
			t.Setenv("OAUTH_PRE_REGISTERED_CLIENT_ID_METADATA_DOCUMENTS", value)
			_, err := SettingsFromEnv(discardLogger)
			require.ErrorContains(t, err, "OAUTH_PRE_REGISTERED_CLIENT_ID_METADATA_DOCUMENTS")
		})
	}
}

// TestNewHandlerAdvertisesIDJAGGrantProfile checks that the configured server
// offers the jwt-bearer grant with the ID-JAG profile (draft-ietf-oauth-
// identity-assertion-authz-grant section 7.2), which clients such as muster
// require before exchanging an ID-JAG for an access token.
func TestNewHandlerAdvertisesIDJAGGrantProfile(t *testing.T) {
	setGoogleEnv(t)
	setIDJAGEnv(t, "jwt")
	settings, err := SettingsFromEnv(discardLogger)
	require.NoError(t, err)

	h, cleanup, err := NewHandler(t.Context(), settings, nil, slog.Default())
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
	require.Contains(t, metadata.GrantTypesSupported, server.GrantTypeJWTBearer)
	require.Equal(t, []string{server.GrantProfileIDJAG}, metadata.AuthorizationGrantProfilesSupported)
}

func TestNewHandlerIDJAGRequiresJWTAccessTokens(t *testing.T) {
	setGoogleEnv(t)
	setIDJAGEnv(t, "")
	settings, err := SettingsFromEnv(discardLogger)
	require.NoError(t, err)

	_, _, err = NewHandler(t.Context(), settings, nil, slog.Default())
	require.Error(t, err)
}
