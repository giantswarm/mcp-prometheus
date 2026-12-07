package oauth

import (
	"bytes"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"log/slog"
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
)

func TestConfigFromEnvDefaults(t *testing.T) {
	// Clear any OAuth env vars to test defaults. ConfigFromEnv uses os.Getenv,
	// which returns "" whether the var is unset or empty, so t.Setenv(key, "")
	// is equivalent and auto-restores at test end.
	for _, key := range []string{
		"MCP_OAUTH_ISSUER", "MCP_OAUTH_ENCRYPTION_KEY",
		"MCP_OAUTH_ALLOW_PUBLIC_REGISTRATION",
		"MCP_OAUTH_ALLOW_PRIVATE_IP_JWKS",
		"OAUTH_STORAGE", "VALKEY_URL", "VALKEY_PASSWORD",
		"VALKEY_TLS_ENABLED", "VALKEY_KEY_PREFIX",
		"DEX_ISSUER_URL", "DEX_CLIENT_ID", "DEX_CLIENT_SECRET", "DEX_REDIRECT_URL",
		"MCP_OAUTH_PROVIDER", "OAUTH_REDIRECT_URL", "GOOGLE_CLIENT_ID", "GOOGLE_CLIENT_SECRET",
	} {
		t.Setenv(key, "")
	}

	cfg, err := ConfigFromEnv()
	require.NoError(t, err)

	if cfg.Provider != ProviderDex {
		t.Errorf("expected Provider %q by default, got %q", ProviderDex, cfg.Provider)
	}
	if cfg.RedirectURL != "" {
		t.Errorf("expected empty RedirectURL by default, got %q", cfg.RedirectURL)
	}
	if cfg.StorageType != "" {
		t.Errorf("expected empty StorageType by default, got %q", cfg.StorageType)
	}
	if cfg.AllowPublicRegistration {
		t.Error("expected AllowPublicRegistration == false by default")
	}
	if cfg.ValkeyTLS {
		t.Error("expected ValkeyTLS == false by default")
	}
	if cfg.AllowPrivateIPJWKS {
		t.Error("expected AllowPrivateIPJWKS == false by default")
	}
}

func TestConfigFromEnvReadsValues(t *testing.T) {
	t.Setenv("MCP_OAUTH_ISSUER", "https://issuer.example.com")
	t.Setenv("MCP_OAUTH_ENCRYPTION_KEY", "deadbeef")
	t.Setenv("MCP_OAUTH_ALLOW_PUBLIC_REGISTRATION", "true")
	t.Setenv("OAUTH_STORAGE", storageTypeValkey)
	t.Setenv("VALKEY_URL", "valkey://localhost:6379")
	t.Setenv("VALKEY_PASSWORD", testSecret)
	t.Setenv("VALKEY_TLS_ENABLED", "true")
	t.Setenv("VALKEY_KEY_PREFIX", "myapp:")
	t.Setenv("DEX_ISSUER_URL", testDexIssuer)
	t.Setenv("DEX_CLIENT_ID", "mcp-prometheus")
	t.Setenv("DEX_CLIENT_SECRET", "dexsecret")
	t.Setenv("DEX_REDIRECT_URL", "https://app.example.com/oauth/callback")
	t.Setenv("OAUTH_REDIRECT_URL", "")
	t.Setenv("MCP_OAUTH_PROVIDER", "")

	cfg, err := ConfigFromEnv()
	require.NoError(t, err)

	checks := []struct {
		name string
		got  string
		want string
	}{
		{"Issuer", cfg.Issuer, "https://issuer.example.com"},
		{"EncryptionKey", cfg.EncryptionKey, "deadbeef"},
		{"StorageType", cfg.StorageType, storageTypeValkey},
		{"ValkeyURL", cfg.ValkeyURL, "valkey://localhost:6379"},
		{"ValkeyPassword", cfg.ValkeyPassword, testSecret},
		{"ValkeyKeyPrefix", cfg.ValkeyKeyPrefix, "myapp:"},
		{"DexIssuerURL", cfg.DexIssuerURL, testDexIssuer},
		{"DexClientID", cfg.DexClientID, "mcp-prometheus"},
		{"DexClientSecret", cfg.DexClientSecret, "dexsecret"},
		// Legacy DEX_REDIRECT_URL is honoured when OAUTH_REDIRECT_URL is unset.
		{"RedirectURL", cfg.RedirectURL, "https://app.example.com/oauth/callback"},
		{"Provider", cfg.Provider, ProviderDex},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, c.got, c.want)
		}
	}
	if !cfg.AllowPublicRegistration {
		t.Error("expected AllowPublicRegistration == true")
	}
	if !cfg.ValkeyTLS {
		t.Error("expected ValkeyTLS == true")
	}
}

func TestConfigFromEnvAllowPrivateIPJWKS(t *testing.T) {
	t.Setenv("MCP_OAUTH_ALLOW_PRIVATE_IP_JWKS", "true")

	cfg, err := ConfigFromEnv()
	require.NoError(t, err)
	if !cfg.AllowPrivateIPJWKS {
		t.Error("expected AllowPrivateIPJWKS == true when MCP_OAUTH_ALLOW_PRIVATE_IP_JWKS=true")
	}
}

func TestConfigFromEnvGoogleProvider(t *testing.T) {
	t.Setenv("MCP_OAUTH_PROVIDER", " Google ") // normalised: trimmed + lower-cased
	t.Setenv("GOOGLE_CLIENT_ID", testGoogleClientID)
	t.Setenv("GOOGLE_CLIENT_SECRET", testSecret)
	t.Setenv("OAUTH_REDIRECT_URL", testRedirectURL)
	t.Setenv("DEX_REDIRECT_URL", "https://legacy.example.com/oauth/callback")

	cfg, err := ConfigFromEnv()
	require.NoError(t, err)

	if cfg.Provider != ProviderGoogle {
		t.Errorf("Provider: got %q, want %q", cfg.Provider, ProviderGoogle)
	}
	if cfg.GoogleClientID != testGoogleClientID {
		t.Errorf("GoogleClientID: got %q", cfg.GoogleClientID)
	}
	if cfg.GoogleClientSecret != testSecret {
		t.Errorf("GoogleClientSecret: got %q", cfg.GoogleClientSecret)
	}
	// OAUTH_REDIRECT_URL takes precedence over the legacy DEX_REDIRECT_URL.
	if cfg.RedirectURL != testRedirectURL {
		t.Errorf("RedirectURL: got %q, want %q", cfg.RedirectURL, testRedirectURL)
	}
}

// --- NewHandler validation errors (no Dex/network required) ---

func TestNewHandlerUnknownProvider(t *testing.T) {
	cfg := Config{
		Issuer:      testMCPIssuer,
		RedirectURL: testRedirectURL,
		Provider:    "okta",
	}
	_, _, err := NewHandler(t.Context(), cfg, nil, slog.Default())
	if err == nil {
		t.Fatal("expected error for unknown provider")
	}
	if !strings.Contains(err.Error(), "unsupported MCP_OAUTH_PROVIDER") {
		t.Errorf("error should name the env var, got: %v", err)
	}
}

func TestNewHandlerGoogleMissingClientID(t *testing.T) {
	cfg := Config{
		Issuer:             testMCPIssuer,
		RedirectURL:        testRedirectURL,
		Provider:           ProviderGoogle,
		GoogleClientSecret: testSecret,
	}
	_, _, err := NewHandler(t.Context(), cfg, nil, slog.Default())
	if err == nil {
		t.Fatal("expected error when GOOGLE_CLIENT_ID is empty")
	}
	if !strings.Contains(err.Error(), "GOOGLE_CLIENT_ID") {
		t.Errorf("error should name GOOGLE_CLIENT_ID, got: %v", err)
	}
}

func TestNewHandlerGoogleMissingClientSecret(t *testing.T) {
	cfg := Config{
		Issuer:         testMCPIssuer,
		RedirectURL:    testRedirectURL,
		Provider:       ProviderGoogle,
		GoogleClientID: testGoogleClientID,
	}
	_, _, err := NewHandler(t.Context(), cfg, nil, slog.Default())
	if err == nil {
		t.Fatal("expected error when GOOGLE_CLIENT_SECRET is empty")
	}
	if !strings.Contains(err.Error(), "GOOGLE_CLIENT_SECRET") {
		t.Errorf("error should name GOOGLE_CLIENT_SECRET, got: %v", err)
	}
}

// TestNewHandlerGoogleProvider proves the Google path needs none of the DEX_*
// variables. Google's endpoints are static, so no network access is required
// to construct the provider or the server.
func TestNewHandlerGoogleProvider(t *testing.T) {
	cfg := Config{
		Issuer:             testMCPIssuer,
		RedirectURL:        testRedirectURL,
		Provider:           ProviderGoogle,
		GoogleClientID:     testGoogleClientID,
		GoogleClientSecret: testSecret,
		// DEX_CA_FILE / private URLs are dex-only: they must be ignored, not fatal.
		DexCAFile:          filepath.Join(t.TempDir(), "absent.crt"),
		AllowPrivateIPJWKS: true,
	}
	h, cleanup, err := NewHandler(t.Context(), cfg, nil, slog.Default())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer cleanup()
	if h == nil {
		t.Error("expected non-nil handler")
	}
}

func TestNewHandlerMissingIssuer(t *testing.T) {
	cfg := Config{
		DexIssuerURL:    testDexIssuer,
		DexClientID:     "id",
		DexClientSecret: testSecret,
		RedirectURL:     "https://app.example.com/callback",
	}
	_, _, err := NewHandler(t.Context(), cfg, nil, slog.Default())
	if err == nil {
		t.Error("expected error when Issuer is empty")
	}
}

func TestNewHandlerMissingDexIssuer(t *testing.T) {
	cfg := Config{
		Issuer:          testMCPIssuer,
		DexClientID:     "id",
		DexClientSecret: testSecret,
		RedirectURL:     "https://app.example.com/callback",
	}
	_, _, err := NewHandler(t.Context(), cfg, nil, slog.Default())
	if err == nil {
		t.Error("expected error when DexIssuerURL is empty")
	}
}

func TestNewHandlerMissingRedirectURL(t *testing.T) {
	cfg := Config{
		Issuer:          testMCPIssuer,
		DexIssuerURL:    testDexIssuer,
		DexClientID:     "id",
		DexClientSecret: testSecret,
		// RedirectURL intentionally missing
	}
	_, _, err := NewHandler(t.Context(), cfg, nil, slog.Default())
	if err == nil {
		t.Error("expected error when RedirectURL is empty")
	}
}

// --- valkeyConfig / storage settings ---

func TestValkeyConfigMissingURL(t *testing.T) {
	_, err := valkeyConfig(Config{})
	require.ErrorContains(t, err, "VALKEY_URL")
}

func TestValkeyConfig(t *testing.T) {
	got, err := valkeyConfig(Config{ValkeyURL: "valkey:6379", ValkeyPassword: testSecret, ValkeyTLS: true, ValkeyKeyPrefix: "test:"})
	require.NoError(t, err)
	require.Equal(t, "valkey:6379", got.Address)
	require.Equal(t, testSecret, got.Password)
	require.Equal(t, "test:", got.KeyPrefix)
	require.NotNil(t, got.TLS)
	require.True(t, got.MigrateFamilyRevocationIndex)
}

func TestNewHandlerValkeyRequiresEncryptionKey(t *testing.T) {
	cfg := googleConfig()
	cfg.StorageType = storageTypeValkey
	cfg.ValkeyURL = "127.0.0.1:1"
	_, _, err := NewHandler(t.Context(), cfg, nil, slog.Default())
	require.ErrorContains(t, err, "MCP_OAUTH_ENCRYPTION_KEY")
}

// googleConfig is a complete configuration whose provider needs no network.
func googleConfig() Config {
	return Config{
		Issuer:             testMCPIssuer,
		RedirectURL:        testRedirectURL,
		Provider:           ProviderGoogle,
		GoogleClientID:     testGoogleClientID,
		GoogleClientSecret: testSecret,
	}
}

// --- NewHandler with a provider that needs no network ---

func TestNewHandlerMemoryStore(t *testing.T) {
	cfg := googleConfig()
	cfg.AllowPublicRegistration = true
	h, cleanup, err := NewHandler(t.Context(), cfg, nil, slog.Default())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer cleanup()
	if h == nil {
		t.Error("expected non-nil handler")
	}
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
			cfg := googleConfig()
			cfg.EncryptionKey = tt.encoded
			h, cleanup, err := NewHandler(t.Context(), cfg, nil, slog.Default())
			require.NoError(t, err)
			defer cleanup()
			require.NotNil(t, h)
		})
	}
}

func TestNewHandlerInvalidEncryptionKey(t *testing.T) {
	// Every rejected key fails at start with an error that names the format
	// the server expects, so an operator can fix the Secret from the log line.
	tests := []struct {
		name string
		key  string
	}{
		{"short base64", "AQIDBAU="}, // 5 bytes, not 32
		{"short hex", "0102030405"},
		{"neither base64 nor hex", "not a key!"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := googleConfig()
			cfg.EncryptionKey = tt.key
			_, _, err := NewHandler(t.Context(), cfg, nil, slog.Default())
			require.ErrorContains(t, err, "openssl rand -base64 32")
		})
	}
}

func TestServerConfigDoesNotPassPrivateIPJWKS(t *testing.T) {
	for _, provider := range []string{ProviderDex, ProviderGoogle} {
		t.Run(provider, func(t *testing.T) {
			got := serverConfig(Config{Provider: provider, AllowPrivateIPJWKS: true})
			require.False(t, got.AllowPrivateIPJWKS) //nolint:staticcheck // SA1019: asserting the deprecated field stays unset
			require.Empty(t, got.AllowPrivateIPJWKSHosts)
		})
	}
}

func TestConfigFromEnvPrivateIPJWKSHosts(t *testing.T) {
	t.Setenv("MCP_OAUTH_ALLOW_PRIVATE_IP_JWKS_HOSTS", " "+testJWKSHost+", ,jwks.internal.example ")

	cfg, err := ConfigFromEnv()
	require.NoError(t, err)
	require.Equal(t, []string{testJWKSHost, "jwks.internal.example"}, cfg.AllowPrivateIPJWKSHosts)

	t.Setenv("MCP_OAUTH_ALLOW_PRIVATE_IP_JWKS_HOSTS", "")
	cfg, err = ConfigFromEnv()
	require.NoError(t, err)
	require.Empty(t, cfg.AllowPrivateIPJWKSHosts)
}

func TestServerConfigPassesPrivateIPJWKSHosts(t *testing.T) {
	got := serverConfig(Config{
		Issuer:                  testMCPIssuer,
		Provider:                ProviderDex,
		TrustedAudiences:        []string{"muster-client"},
		AllowPrivateIPJWKSHosts: []string{testJWKSHost},
	})
	require.Equal(t, testMCPIssuer, got.Issuer)
	require.Equal(t, []string{"muster-client"}, got.TrustedAudiences)
	require.Equal(t, []string{testJWKSHost}, got.AllowPrivateIPJWKSHosts)
	require.False(t, got.AllowPrivateIPJWKS) //nolint:staticcheck // SA1019: asserting the deprecated field stays unset
}

func TestWarnPrivateIPJWKSInert(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))

	warnPrivateIPJWKSInert(Config{}, logger)
	require.Empty(t, buf.String())

	warnPrivateIPJWKSInert(Config{AllowPrivateIPJWKS: true}, logger)
	require.Contains(t, buf.String(), "level=WARN")
	require.Contains(t, buf.String(), "MCP_OAUTH_ALLOW_PRIVATE_IP_JWKS")
	require.Contains(t, buf.String(), "has no effect")
	require.Contains(t, buf.String(), "MCP_OAUTH_ALLOW_PRIVATE_IP_JWKS_HOSTS")
}

// --- Dex CA file (private-CA installations) ---

func TestConfigFromEnvDexCAFile(t *testing.T) {
	t.Setenv("DEX_CA_FILE", "/etc/ssl/certs/dex-ca/ca.crt")

	cfg, err := ConfigFromEnv()
	require.NoError(t, err)
	if cfg.DexCAFile != "/etc/ssl/certs/dex-ca/ca.crt" {
		t.Errorf("DexCAFile: got %q", cfg.DexCAFile)
	}
}

func pemEncodeCert(t *testing.T, cert *x509.Certificate) []byte {
	t.Helper()
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})
}

func TestNewHandlerUnreadableDexCAFile(t *testing.T) {
	cfg := Config{
		Issuer:          testMCPIssuer,
		DexIssuerURL:    testDexIssuer,
		DexClientID:     "mcp-prometheus",
		DexClientSecret: testSecret,
		RedirectURL:     testMCPIssuer + "/oauth/callback",
		DexCAFile:       filepath.Join(t.TempDir(), "absent.crt"),
	}
	if _, _, err := NewHandler(t.Context(), cfg, nil, slog.Default()); err == nil {
		t.Error("expected error for unreadable DEX_CA_FILE")
	}
}

func TestPrivateIPJWKSFromEnv(t *testing.T) {
	const envFalse = "false"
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
