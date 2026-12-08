package oauth

import (
	"bytes"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	testSecret         = "secret"
	testDexIssuer      = "https://dex.example.com"
	testMCPIssuer      = "https://mcp.example.com"
	testRedirectURL    = "https://mcp.example.com/oauth/callback"
	testGoogleClientID = "1234.apps.googleusercontent.com"
	testJWKSHost       = "keys.internal.example"

	envFalse                  = "false"
	envDexClientID            = "OAUTH_DEX_CLIENT_ID"
	deprecatedDexClientID     = "DEX_CLIENT_ID"
	deprecatedDexClientSecret = "DEX_CLIENT_SECRET" //nolint:gosec // G101: a variable name, not a credential
)

var discardLogger = slog.New(slog.DiscardHandler)

// clearOAuthEnv empties every variable SettingsFromEnv reads, so a test sees
// only the variables it sets.
func clearOAuthEnv(t *testing.T) {
	t.Helper()
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		for _, prefix := range []string{"OAUTH_", "MCP_OAUTH_", "DEX_", "GOOGLE_", "VALKEY_"} {
			if strings.HasPrefix(name, prefix) {
				t.Setenv(name, "")
			}
		}
	}
}

// setGoogleEnv sets a complete configuration under mcp-oauth's names whose
// provider needs no network.
func setGoogleEnv(t *testing.T) {
	t.Helper()
	clearOAuthEnv(t)
	t.Setenv("OAUTH_ISSUER", testMCPIssuer)
	t.Setenv(envProvider, providerGoogle)
	t.Setenv("OAUTH_GOOGLE_CLIENT_ID", testGoogleClientID)
	t.Setenv("OAUTH_GOOGLE_CLIENT_SECRET", testSecret)
	t.Setenv("OAUTH_GOOGLE_REDIRECT_URL", testRedirectURL)
}

func testEncryptionKey() string {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i)
	}
	return base64.StdEncoding.EncodeToString(key)
}

func TestSettingsFromEnvLibraryNames(t *testing.T) {
	clearOAuthEnv(t)
	t.Setenv("OAUTH_ISSUER", testMCPIssuer)
	t.Setenv("OAUTH_ENCRYPTION_KEY", testEncryptionKey())
	t.Setenv("OAUTH_ALLOW_PUBLIC_CLIENT_REGISTRATION", envTrue)
	t.Setenv("OAUTH_ALLOW_PRIVATE_IP_JWKS_HOSTS", " "+testJWKSHost+", ,jwks.internal.example ")
	t.Setenv("OAUTH_TRUSTED_AUDIENCES", "muster-client")
	t.Setenv("OAUTH_STORAGE_BACKEND", "valkey")
	t.Setenv("OAUTH_VALKEY_ADDR", "valkey:6379")
	t.Setenv("OAUTH_VALKEY_PASSWORD", testSecret)
	t.Setenv("OAUTH_VALKEY_TLS", envTrue)
	t.Setenv("OAUTH_VALKEY_KEY_PREFIX", "myapp:")
	t.Setenv("OAUTH_DEX_ISSUER_URL", testDexIssuer)
	t.Setenv(envDexClientID, "mcp-prometheus")
	t.Setenv("OAUTH_DEX_CLIENT_SECRET", "dexsecret")

	settings, err := SettingsFromEnv(discardLogger)
	require.NoError(t, err)

	require.Equal(t, testMCPIssuer, settings.Server.Issuer)
	require.True(t, settings.Server.AllowPublicClientRegistration)
	require.True(t, settings.Server.EnableClientIDMetadataDocuments)
	require.Equal(t, []string{testJWKSHost, "jwks.internal.example"}, settings.Server.AllowPrivateIPJWKSHosts)
	require.Equal(t, []string{"muster-client"}, settings.Server.TrustedAudiences)
	require.NotNil(t, settings.Encryptor)

	require.NotNil(t, settings.Dex, "the provider defaults to dex")
	require.Nil(t, settings.Google)
	require.Equal(t, testDexIssuer, settings.Dex.IssuerURL)
	require.Equal(t, "mcp-prometheus", settings.Dex.ClientID)
	require.Equal(t, "dexsecret", settings.Dex.ClientSecret)
	require.Equal(t, testRedirectURL, settings.Dex.RedirectURL, "the redirect URL defaults to the issuer's callback")
	require.Empty(t, settings.Dex.Scopes, "the Dex default scopes, which request groups, apply")

	require.NotNil(t, settings.Valkey)
	require.Equal(t, "valkey:6379", settings.Valkey.Address)
	require.Equal(t, testSecret, settings.Valkey.Password)
	require.Equal(t, "myapp:", settings.Valkey.KeyPrefix)
	require.NotNil(t, settings.Valkey.TLS)
	require.True(t, settings.Valkey.MigrateFamilyRevocationIndex)
}

// TestSettingsFromEnvDeprecatedNames proves every name an earlier release
// read still configures the server, and that SettingsFromEnv leaves the
// environment as it found it.
func TestSettingsFromEnvDeprecatedNames(t *testing.T) {
	clearOAuthEnv(t)
	t.Setenv("MCP_OAUTH_ISSUER", testMCPIssuer)
	t.Setenv("MCP_OAUTH_ENCRYPTION_KEY", testEncryptionKey())
	t.Setenv("MCP_OAUTH_PROVIDER", " Dex ")
	t.Setenv("MCP_OAUTH_ALLOW_PUBLIC_REGISTRATION", envTrue)
	t.Setenv("MCP_OAUTH_ALLOW_PRIVATE_IP_JWKS_HOSTS", testJWKSHost)
	t.Setenv("OAUTH_STORAGE", "valkey")
	t.Setenv("VALKEY_URL", "valkey:6379")
	t.Setenv("VALKEY_PASSWORD", testSecret)
	t.Setenv("VALKEY_TLS_ENABLED", envTrue)
	t.Setenv("VALKEY_KEY_PREFIX", "myapp:")
	t.Setenv("DEX_ISSUER_URL", testDexIssuer)
	t.Setenv(deprecatedDexClientID, "mcp-prometheus")
	t.Setenv(deprecatedDexClientSecret, "dexsecret")
	t.Setenv(envDexRedirectLegacy, "https://app.example.com/oauth/callback")

	var logs bytes.Buffer
	settings, err := SettingsFromEnv(slog.New(slog.NewTextHandler(&logs, nil)))
	require.NoError(t, err)

	require.Equal(t, testMCPIssuer, settings.Server.Issuer)
	require.True(t, settings.Server.AllowPublicClientRegistration)
	require.Equal(t, []string{testJWKSHost}, settings.Server.AllowPrivateIPJWKSHosts)
	require.NotNil(t, settings.Encryptor)
	require.NotNil(t, settings.Dex)
	require.Equal(t, testDexIssuer, settings.Dex.IssuerURL)
	require.Equal(t, "mcp-prometheus", settings.Dex.ClientID)
	require.Equal(t, "dexsecret", settings.Dex.ClientSecret)
	require.Equal(t, "https://app.example.com/oauth/callback", settings.Dex.RedirectURL)
	require.NotNil(t, settings.Valkey)
	require.Equal(t, "valkey:6379", settings.Valkey.Address)
	require.Equal(t, testSecret, settings.Valkey.Password)
	require.Equal(t, "myapp:", settings.Valkey.KeyPrefix)
	require.NotNil(t, settings.Valkey.TLS)

	require.Contains(t, logs.String(), "DEPRECATED: DEX_CLIENT_ID is read as OAUTH_DEX_CLIENT_ID; set OAUTH_DEX_CLIENT_ID instead")
	require.Contains(t, logs.String(), "DEPRECATED: DEX_REDIRECT_URL is read as OAUTH_DEX_REDIRECT_URL")
	require.Contains(t, logs.String(), "DEPRECATED: MCP_OAUTH_ISSUER is read as OAUTH_ISSUER")

	for _, name := range []string{"OAUTH_ISSUER", envProvider, envDexClientID, "OAUTH_VALKEY_ADDR", envClientIDMetadataDocuments} {
		require.Empty(t, os.Getenv(name), name)
	}
}

func TestSettingsFromEnvDeprecatedGoogleNames(t *testing.T) {
	clearOAuthEnv(t)
	t.Setenv("MCP_OAUTH_ISSUER", testMCPIssuer)
	t.Setenv("MCP_OAUTH_PROVIDER", " Google ")
	t.Setenv("GOOGLE_CLIENT_ID", testGoogleClientID)
	t.Setenv("GOOGLE_CLIENT_SECRET", testSecret)
	t.Setenv(envRedirect, testRedirectURL)
	t.Setenv(envDexRedirectLegacy, "https://legacy.example.com/oauth/callback")

	settings, err := SettingsFromEnv(discardLogger)
	require.NoError(t, err)
	require.Nil(t, settings.Dex)
	require.NotNil(t, settings.Google)
	require.Equal(t, testGoogleClientID, settings.Google.ClientID)
	require.Equal(t, testSecret, settings.Google.ClientSecret)
	require.Equal(t, testRedirectURL, settings.Google.RedirectURL, "OAUTH_REDIRECT_URL wins over DEX_REDIRECT_URL")
}

func TestSettingsFromEnvReplacementWins(t *testing.T) {
	setGoogleEnv(t)
	t.Setenv("GOOGLE_CLIENT_ID", "other.apps.googleusercontent.com")

	var logs bytes.Buffer
	settings, err := SettingsFromEnv(slog.New(slog.NewTextHandler(&logs, nil)))
	require.NoError(t, err)
	require.Equal(t, testGoogleClientID, settings.Google.ClientID)
	require.Contains(t, logs.String(), "DEPRECATED: GOOGLE_CLIENT_ID is ignored because OAUTH_GOOGLE_CLIENT_ID is set; remove GOOGLE_CLIENT_ID")
}

func TestSettingsFromEnvRefusesGitHub(t *testing.T) {
	setGoogleEnv(t)
	t.Setenv(envProvider, "github")
	t.Setenv("OAUTH_GITHUB_CLIENT_ID", "id")
	t.Setenv("OAUTH_GITHUB_CLIENT_SECRET", testSecret)
	t.Setenv("OAUTH_GITHUB_REDIRECT_URL", testRedirectURL)

	_, err := SettingsFromEnv(discardLogger)
	require.ErrorContains(t, err, "OAUTH_PROVIDER=github is not supported")
}

func TestSettingsFromEnvValkeyRequiresEncryptionKey(t *testing.T) {
	setGoogleEnv(t)
	t.Setenv("OAUTH_STORAGE_BACKEND", "valkey")
	t.Setenv("OAUTH_VALKEY_ADDR", "127.0.0.1:1")

	_, err := SettingsFromEnv(discardLogger)
	require.ErrorContains(t, err, "OAUTH_ENCRYPTION_KEY")
}

func TestSettingsFromEnvMissingDexIssuer(t *testing.T) {
	clearOAuthEnv(t)
	t.Setenv("OAUTH_ISSUER", testMCPIssuer)
	t.Setenv(envDexClientID, "id")
	t.Setenv("OAUTH_DEX_CLIENT_SECRET", testSecret)

	_, err := SettingsFromEnv(discardLogger)
	require.ErrorContains(t, err, "OAUTH_DEX_ISSUER_URL")
}

func TestSettingsFromEnvMissingIssuer(t *testing.T) {
	setGoogleEnv(t)
	t.Setenv("OAUTH_ISSUER", "")

	_, err := SettingsFromEnv(discardLogger)
	require.ErrorContains(t, err, "OAUTH_ISSUER")
}

func TestSettingsFromEnvUnreadableDexCAFile(t *testing.T) {
	clearOAuthEnv(t)
	t.Setenv("OAUTH_ISSUER", testMCPIssuer)
	t.Setenv("OAUTH_DEX_ISSUER_URL", testDexIssuer)
	t.Setenv(envDexClientID, "mcp-prometheus")
	t.Setenv("OAUTH_DEX_CLIENT_SECRET", testSecret)
	t.Setenv("DEX_CA_FILE", filepath.Join(t.TempDir(), "absent.crt"))

	_, err := SettingsFromEnv(discardLogger)
	require.ErrorContains(t, err, "OAUTH_DEX_CA_FILE")
}

func TestOAuthEnvironment(t *testing.T) {
	tests := []struct {
		name        string
		env         map[string]string
		want        map[string]string
		wantUsed    []string
		wantIgnored []string
	}{
		{
			name: "defaults",
			want: map[string]string{envProvider: providerDex, envClientIDMetadataDocuments: envTrue},
		},
		{
			name: "library names are left to mcp-oauth",
			env:  map[string]string{envProvider: providerGoogle, envClientIDMetadataDocuments: envFalse},
			want: map[string]string{},
		},
		{
			name:     "deprecated name fills its replacement",
			env:      map[string]string{deprecatedDexClientID: "id"},
			want:     map[string]string{envDexClientID: "id", envProvider: providerDex, envClientIDMetadataDocuments: envTrue},
			wantUsed: []string{deprecatedDexClientID},
		},
		{
			name:        "replacement wins over a deprecated name",
			env:         map[string]string{deprecatedDexClientID: "old", envDexClientID: "new", envProvider: providerDex},
			want:        map[string]string{envClientIDMetadataDocuments: envTrue},
			wantUsed:    []string{deprecatedDexClientID},
			wantIgnored: []string{deprecatedDexClientID},
		},
		{
			name:        "replacement's file wins over a deprecated secret",
			env:         map[string]string{deprecatedDexClientSecret: "old", "OAUTH_DEX_CLIENT_SECRET_FILE": "/secret", envProvider: providerDex},
			want:        map[string]string{envClientIDMetadataDocuments: envTrue},
			wantUsed:    []string{deprecatedDexClientSecret},
			wantIgnored: []string{deprecatedDexClientSecret},
		},
		{
			name:     "provider is normalised",
			env:      map[string]string{"MCP_OAUTH_PROVIDER": " Google ", envRedirect: testRedirectURL},
			want:     map[string]string{envProvider: providerGoogle, "OAUTH_GOOGLE_REDIRECT_URL": testRedirectURL, envClientIDMetadataDocuments: envTrue},
			wantUsed: []string{"MCP_OAUTH_PROVIDER", envRedirect},
		},
		{
			name:     "DEX_REDIRECT_URL names the Google callback too",
			env:      map[string]string{envProvider: providerGoogle, envDexRedirectLegacy: testRedirectURL},
			want:     map[string]string{"OAUTH_GOOGLE_REDIRECT_URL": testRedirectURL, envClientIDMetadataDocuments: envTrue},
			wantUsed: []string{envDexRedirectLegacy},
		},
		{
			name:        "the provider's callback URL wins over OAUTH_REDIRECT_URL",
			env:         map[string]string{envRedirect: "https://other.example.com/oauth/callback", "OAUTH_DEX_REDIRECT_URL": testRedirectURL},
			want:        map[string]string{envProvider: providerDex, envClientIDMetadataDocuments: envTrue},
			wantUsed:    []string{envRedirect},
			wantIgnored: []string{envRedirect},
		},
		{
			name:        "OAUTH_REDIRECT_URL wins over DEX_REDIRECT_URL",
			env:         map[string]string{envProvider: providerDex, envRedirect: testRedirectURL, envDexRedirectLegacy: "https://legacy.example.com/oauth/callback"},
			want:        map[string]string{"OAUTH_DEX_REDIRECT_URL": testRedirectURL, envClientIDMetadataDocuments: envTrue},
			wantUsed:    []string{envRedirect, envDexRedirectLegacy},
			wantIgnored: []string{envDexRedirectLegacy},
		},
		{
			name: "booleans and storage keep their earlier parsing",
			env:  map[string]string{"MCP_OAUTH_ALLOW_PUBLIC_REGISTRATION": "1", "VALKEY_TLS_ENABLED": envTrue, "OAUTH_STORAGE": "disk"},
			want: map[string]string{
				"OAUTH_ALLOW_PUBLIC_CLIENT_REGISTRATION": envFalse, "OAUTH_VALKEY_TLS": envTrue, "OAUTH_STORAGE_BACKEND": "memory",
				envProvider: providerDex, envClientIDMetadataDocuments: envTrue,
			},
			wantUsed: []string{"MCP_OAUTH_ALLOW_PUBLIC_REGISTRATION", "OAUTH_STORAGE", "VALKEY_TLS_ENABLED"},
		},
		{
			name: "no provider without the authorization server",
			env:  map[string]string{"OAUTH_ENABLE_AUTHORIZATION_SERVER": envFalse},
			want: map[string]string{envClientIDMetadataDocuments: envTrue},
		},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			set, used := oauthEnvironment(func(name string) (string, bool) {
				value, ok := testCase.env[name]
				return value, ok
			})
			require.Equal(t, testCase.want, set)
			var usedNames, ignoredNames []string
			for _, use := range used {
				usedNames = append(usedNames, use.Name)
				if use.Ignored {
					ignoredNames = append(ignoredNames, use.Name)
				}
			}
			require.Equal(t, testCase.wantUsed, usedNames)
			require.Equal(t, testCase.wantIgnored, ignoredNames)
		})
	}
}

// --- NewHandler with a provider that needs no network ---

// TestNewHandlerGoogleProvider proves the Google path needs none of the Dex
// variables: a Dex CA file is ignored, not fatal.
func TestNewHandlerGoogleProvider(t *testing.T) {
	setGoogleEnv(t)
	t.Setenv("DEX_CA_FILE", filepath.Join(t.TempDir(), "absent.crt"))
	t.Setenv("MCP_OAUTH_ALLOW_PRIVATE_IP_JWKS", envTrue)

	settings, err := SettingsFromEnv(discardLogger)
	require.NoError(t, err)
	h, cleanup, err := NewHandler(t.Context(), settings, nil, discardLogger)
	require.NoError(t, err)
	defer cleanup()
	require.NotNil(t, h)
}

func TestNewHandlerEncryptionKey(t *testing.T) {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i)
	}
	tests := []struct {
		name    string
		encoded string
	}{
		{"base64", base64.StdEncoding.EncodeToString(key)}, // openssl rand -base64 32
		// openssl rand -hex 32. Also valid base64, where it decodes to 48 bytes.
		{"hex", hex.EncodeToString(key)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setGoogleEnv(t)
			t.Setenv("OAUTH_ENCRYPTION_KEY", tt.encoded)
			settings, err := SettingsFromEnv(discardLogger)
			require.NoError(t, err)
			require.NotNil(t, settings.Encryptor)
			h, cleanup, err := NewHandler(t.Context(), settings, nil, discardLogger)
			require.NoError(t, err)
			defer cleanup()
			require.NotNil(t, h)
		})
	}
}

func TestSettingsFromEnvInvalidEncryptionKey(t *testing.T) {
	for name, key := range map[string]string{
		"short base64":           "AQIDBAU=", // 5 bytes, not 32
		"short hex":              "0102030405",
		"neither base64 nor hex": "not a key!",
	} {
		t.Run(name, func(t *testing.T) {
			setGoogleEnv(t)
			t.Setenv("MCP_OAUTH_ENCRYPTION_KEY", key)
			_, err := SettingsFromEnv(discardLogger)
			require.ErrorContains(t, err, "OAUTH_ENCRYPTION_KEY")
		})
	}
}

func TestSettingsFromEnvWarnsWithoutEncryptionKey(t *testing.T) {
	setGoogleEnv(t)
	var logs bytes.Buffer
	_, err := SettingsFromEnv(slog.New(slog.NewTextHandler(&logs, nil)))
	require.NoError(t, err)
	require.Contains(t, logs.String(), "OAUTH_ENCRYPTION_KEY is not set")
	require.Contains(t, logs.String(), "openssl rand -base64 32")
}

// --- private-address JWKS settings ---

func TestSettingsFromEnvDoesNotPassPrivateIPJWKS(t *testing.T) {
	setGoogleEnv(t)
	t.Setenv("MCP_OAUTH_ALLOW_PRIVATE_IP_JWKS", envTrue)

	settings, err := SettingsFromEnv(discardLogger)
	require.NoError(t, err)
	require.False(t, settings.Server.AllowPrivateIPJWKS) //nolint:staticcheck // SA1019: asserting the deprecated field stays unset
	require.Empty(t, settings.Server.AllowPrivateIPJWKSHosts)
}

func TestWarnPrivateIPJWKS(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))

	warnPrivateIPJWKS(false, "", logger)
	require.Empty(t, buf.String())

	warnPrivateIPJWKS(true, "", logger)
	require.Contains(t, buf.String(), "level=WARN")
	require.Contains(t, buf.String(), "MCP_OAUTH_ALLOW_PRIVATE_IP_JWKS")
	require.Contains(t, buf.String(), "has no effect")
	require.Contains(t, buf.String(), "OAUTH_ALLOW_PRIVATE_IP_JWKS_HOSTS")

	buf.Reset()
	warnPrivateIPJWKS(false, "MCP_OAUTH_ALLOW_PRIVATE_URLS", logger)
	require.Contains(t, buf.String(), "DEPRECATED: MCP_OAUTH_ALLOW_PRIVATE_URLS is read as MCP_OAUTH_ALLOW_PRIVATE_IP_JWKS and will be refused in v0.17.0")
}

func pemEncodeCert(t *testing.T, cert *x509.Certificate) []byte {
	t.Helper()
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})
}

func TestPrivateIPJWKSFromEnv(t *testing.T) {
	const canonicalName = "MCP_OAUTH_ALLOW_PRIVATE_IP_JWKS"
	const obsoleteName = "MCP_OAUTH_ALLOW_PRIVATE_URLS"
	const aliasName = "OAUTH_ALLOW_PRIVATE_URLS"

	tests := []struct {
		name           string
		canonical      string
		obsolete       string
		alias          string
		want           bool
		wantDeprecated string
		wantError      string
	}{
		{name: "unset is off"},
		{name: "canonical true", canonical: envTrue, want: true},
		{name: "canonical 1", canonical: "1", want: true},
		{name: "canonical false", canonical: envFalse},
		{name: "canonical malformed", canonical: "yes", wantError: canonicalName},
		{name: "obsolete false", obsolete: envFalse, wantDeprecated: obsoleteName},
		{name: "obsolete true", obsolete: envTrue, want: true, wantDeprecated: obsoleteName},
		{name: "obsolete true wins over canonical false", canonical: envFalse, obsolete: envTrue, want: true, wantDeprecated: obsoleteName},
		{name: "obsolete malformed", canonical: envFalse, obsolete: "yes", wantError: obsoleteName},
		{name: "alias false", alias: envFalse, wantDeprecated: aliasName},
		{name: "alias true wins over canonical false", canonical: envFalse, obsolete: envFalse, alias: envTrue, want: true, wantDeprecated: obsoleteName},
		{name: "alias malformed", canonical: envFalse, obsolete: envFalse, alias: "nope", wantError: aliasName},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			t.Setenv(canonicalName, testCase.canonical)
			t.Setenv(obsoleteName, testCase.obsolete)
			t.Setenv(aliasName, testCase.alias)
			got, deprecated, err := privateIPJWKSFromEnv()
			if testCase.wantError != "" {
				require.ErrorContains(t, err, testCase.wantError)
				return
			}
			require.NoError(t, err)
			require.Equal(t, testCase.want, got)
			require.Equal(t, testCase.wantDeprecated, deprecated)
		})
	}
}
