package oauth

import (
	"cmp"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"

	"github.com/giantswarm/mcp-oauth/oauthconfig"
)

const (
	envProvider       = "OAUTH_PROVIDER"
	envDexCAFile      = "OAUTH_DEX_CA_FILE"
	envDexRedirect    = "OAUTH_DEX_REDIRECT_URL"
	envGoogleRedirect = "OAUTH_GOOGLE_REDIRECT_URL"

	envClientIDMetadataDocuments = "OAUTH_ENABLE_CLIENT_ID_METADATA_DOCUMENTS"

	providerDex    = "dex"
	providerGoogle = "google"

	envTrue = "true"
)

// deprecatedName is an mcp-prometheus variable that an mcp-oauth OAUTH_*
// variable replaces. Normalize, when set, converts a non-empty value of the
// deprecated variable to the replacement's syntax. Secret marks a replacement
// that mcp-oauth also reads from a <Replacement>_FILE path.
type deprecatedName struct {
	Name        string
	Replacement string
	Normalize   func(string) string
	Secret      bool
}

// deprecatedNames lists the deprecated names except those of the callback
// URL, whose replacement depends on the provider.
var deprecatedNames = []deprecatedName{
	{Name: "MCP_OAUTH_ISSUER", Replacement: "OAUTH_ISSUER"},
	{Name: "MCP_OAUTH_PROVIDER", Replacement: envProvider, Normalize: normalizeProvider},
	{Name: "MCP_OAUTH_ENCRYPTION_KEY", Replacement: "OAUTH_ENCRYPTION_KEY", Secret: true},
	{Name: "MCP_OAUTH_ALLOW_PUBLIC_REGISTRATION", Replacement: "OAUTH_ALLOW_PUBLIC_CLIENT_REGISTRATION", Normalize: normalizeTrue},
	{Name: "MCP_OAUTH_ALLOW_PRIVATE_IP_JWKS_HOSTS", Replacement: "OAUTH_ALLOW_PRIVATE_IP_JWKS_HOSTS"},
	{Name: "OAUTH_STORAGE", Replacement: "OAUTH_STORAGE_BACKEND", Normalize: normalizeStorage},
	{Name: "VALKEY_URL", Replacement: "OAUTH_VALKEY_ADDR"},
	{Name: "VALKEY_PASSWORD", Replacement: "OAUTH_VALKEY_PASSWORD", Secret: true},
	{Name: "VALKEY_TLS_ENABLED", Replacement: "OAUTH_VALKEY_TLS", Normalize: normalizeTrue},
	{Name: "VALKEY_KEY_PREFIX", Replacement: "OAUTH_VALKEY_KEY_PREFIX"},
	{Name: "DEX_ISSUER_URL", Replacement: "OAUTH_DEX_ISSUER_URL"},
	{Name: "DEX_CLIENT_ID", Replacement: "OAUTH_DEX_CLIENT_ID"},
	{Name: "DEX_CLIENT_SECRET", Replacement: "OAUTH_DEX_CLIENT_SECRET", Secret: true},
	{Name: "DEX_CA_FILE", Replacement: envDexCAFile},
	{Name: "GOOGLE_CLIENT_ID", Replacement: "OAUTH_GOOGLE_CLIENT_ID"},
	{Name: "GOOGLE_CLIENT_SECRET", Replacement: "OAUTH_GOOGLE_CLIENT_SECRET", Secret: true},
}

// envRedirect and envDexRedirectLegacy are deprecated names of the callback
// URL of either provider. envDexRedirectLegacy applies only while no other
// callback URL variable is set.
const (
	envRedirect          = "OAUTH_REDIRECT_URL"
	envDexRedirectLegacy = "DEX_REDIRECT_URL"
)

// normalizeProvider accepts the provider name in any case and with spaces.
func normalizeProvider(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

// normalizeTrue maps "true" to "true" and every other value to "false".
func normalizeTrue(value string) string {
	return strconv.FormatBool(value == envTrue)
}

// normalizeStorage maps "valkey" to "valkey" and every other value to "memory".
func normalizeStorage(value string) string {
	if value == "valkey" {
		return value
	}
	return "memory"
}

// oauthEnvironment returns the OAUTH_* variables to set before
// oauthconfig.SettingsFromEnv reads the environment: the value of each
// deprecated name under its replacement, then mcp-prometheus's defaults (the
// dex provider and Client ID Metadata Documents on). An empty variable counts
// as unset. It refuses a deprecated name whose replacement is set to another
// value. The second result lists the deprecated names in use.
func oauthEnvironment(getenv func(string) string) (map[string]string, []deprecatedName, error) {
	set := map[string]string{}
	var used []deprecatedName
	value := func(name string) string {
		return cmp.Or(set[name], getenv(name))
	}
	apply := func(deprecated deprecatedName) error {
		old := getenv(deprecated.Name)
		if old != "" && deprecated.Normalize != nil {
			old = deprecated.Normalize(old)
		}
		if old == "" {
			return nil
		}
		used = append(used, deprecated)
		if deprecated.Secret && getenv(deprecated.Replacement+"_FILE") != "" {
			return fmt.Errorf("%s cannot be combined with %s_FILE; set only %s_FILE",
				deprecated.Name, deprecated.Replacement, deprecated.Replacement)
		}
		switch current := value(deprecated.Replacement); current {
		case "":
			set[deprecated.Replacement] = old
		case old:
		default:
			return fmt.Errorf("%s and its deprecated name %s are set to different values; set only %s",
				deprecated.Replacement, deprecated.Name, deprecated.Replacement)
		}
		return nil
	}

	for _, deprecated := range deprecatedNames {
		if err := apply(deprecated); err != nil {
			return nil, nil, err
		}
	}
	// mcp-oauth refuses OAUTH_PROVIDER when the authorization server is off.
	authorizationServer, err := strconv.ParseBool(cmp.Or(getenv("OAUTH_ENABLE_AUTHORIZATION_SERVER"), envTrue))
	if err != nil {
		authorizationServer = true
	}
	if authorizationServer && value(envProvider) == "" {
		set[envProvider] = providerDex
	}
	redirect := ""
	switch value(envProvider) {
	case providerDex:
		redirect = envDexRedirect
	case providerGoogle:
		redirect = envGoogleRedirect
	}
	switch {
	case redirect == "":
	case getenv(envRedirect) != "":
		if err := apply(deprecatedName{Name: envRedirect, Replacement: redirect}); err != nil {
			return nil, nil, err
		}
	case getenv(envDexRedirectLegacy) != "" && value(redirect) == "":
		if err := apply(deprecatedName{Name: envDexRedirectLegacy, Replacement: redirect}); err != nil {
			return nil, nil, err
		}
	}
	if getenv(envClientIDMetadataDocuments) == "" {
		set[envClientIDMetadataDocuments] = envTrue
	}
	return set, used, nil
}

// SettingsFromEnv reads the OAuth settings with oauthconfig.SettingsFromEnv
// from mcp-oauth's OAUTH_* variables, also accepting the deprecated
// mcp-prometheus names in deprecatedNames, and applies mcp-prometheus's
// defaults. The process environment is left as it was found.
func SettingsFromEnv(logger *slog.Logger) (oauthconfig.Settings, error) {
	allowPrivateIPJWKS, deprecatedPrivateURLsEnv, err := privateIPJWKSFromEnv()
	if err != nil {
		return oauthconfig.Settings{}, err
	}
	set, deprecated, err := oauthEnvironment(os.Getenv)
	if err != nil {
		return oauthconfig.Settings{}, err
	}
	for _, name := range deprecated {
		logger.Warn("DEPRECATED: "+name.Name+" is read as "+name.Replacement+"; set "+name.Replacement+" instead",
			"env_var", name.Name, "replacement", name.Replacement)
	}
	caFile := cmp.Or(set[envDexCAFile], os.Getenv(envDexCAFile))
	settings, err := settingsWithEnvironment(set)
	if err != nil {
		return oauthconfig.Settings{}, err
	}

	switch {
	case settings.GitHub != nil:
		return oauthconfig.Settings{}, fmt.Errorf("OAUTH_PROVIDER=github is not supported: use %s or %s", providerDex, providerGoogle)
	case settings.Dex != nil:
		if caFile != "" {
			logger.Info("Using custom CA for Dex and JWKS TLS verification", "caFile", caFile)
		}
		logger.Info("Using Dex OIDC provider", "issuer", settings.Dex.IssuerURL)
	case settings.Google != nil:
		if caFile != "" {
			logger.Warn(envDexCAFile+" is ignored for the Google provider (Google endpoints use public CAs)", "caFile", caFile)
		}
		logger.Info("Using Google OAuth provider")
	}
	if settings.Encryptor == nil {
		if settings.Valkey != nil {
			return oauthconfig.Settings{}, fmt.Errorf("OAUTH_STORAGE_BACKEND=valkey requires OAUTH_ENCRYPTION_KEY")
		}
		logger.Warn("OAUTH_ENCRYPTION_KEY is not set: OAuth tokens are stored unencrypted. Set it for production use to " + encryptionKeyFormat + ".")
	}
	if settings.Valkey != nil {
		// Every release on this key prefix writes the family revocation
		// marker first (mcp-oauth v1.17.2 or newer), so an unindexed
		// namespace can be indexed while serving.
		settings.Valkey.MigrateFamilyRevocationIndex = true
	}
	warnPrivateIPJWKS(allowPrivateIPJWKS, deprecatedPrivateURLsEnv, logger)
	return settings, nil
}

// encryptionKeyFormat is the OAUTH_ENCRYPTION_KEY format mcp-oauth accepts.
const encryptionKeyFormat = "32 random bytes, base64-encoded (openssl rand -base64 32) or hex-encoded (openssl rand -hex 32)"

// settingsWithEnvironment sets the variables in set while
// oauthconfig.SettingsFromEnv reads the environment, then restores them. It
// runs once at startup, before anything else reads the environment.
func settingsWithEnvironment(set map[string]string) (oauthconfig.Settings, error) {
	for name, value := range set {
		previous, wasSet := os.LookupEnv(name)
		if err := os.Setenv(name, value); err != nil {
			return oauthconfig.Settings{}, err
		}
		defer func() {
			if wasSet {
				_ = os.Setenv(name, previous)
			} else {
				_ = os.Unsetenv(name)
			}
		}()
	}
	settings, err := oauthconfig.SettingsFromEnv()
	if err != nil {
		return oauthconfig.Settings{}, fmt.Errorf("oauth: %w", err)
	}
	return settings, nil
}

// privateIPJWKSFromEnv reads MCP_OAUTH_ALLOW_PRIVATE_IP_JWKS and its
// deprecated aliases; any of them set to true permits private JWKS addresses.
// It returns the first deprecated alias set, empty when none is.
func privateIPJWKSFromEnv() (bool, string, error) {
	var allow bool
	var deprecated string
	for _, name := range []string{"MCP_OAUTH_ALLOW_PRIVATE_IP_JWKS", "MCP_OAUTH_ALLOW_PRIVATE_URLS", "OAUTH_ALLOW_PRIVATE_URLS"} {
		raw := os.Getenv(name)
		if raw == "" {
			continue
		}
		value, err := strconv.ParseBool(raw)
		if err != nil {
			return false, "", fmt.Errorf("%s: expected a boolean: %w", name, err)
		}
		if name != "MCP_OAUTH_ALLOW_PRIVATE_IP_JWKS" && deprecated == "" {
			deprecated = name
		}
		allow = allow || value
	}
	return allow, deprecated, nil
}

// warnPrivateIPJWKS warns when a private-address JWKS setting is true, which
// has no effect, and when one of its deprecated aliases is set.
func warnPrivateIPJWKS(allow bool, deprecatedAlias string, logger *slog.Logger) {
	if deprecatedAlias != "" {
		logger.Warn("DEPRECATED: " + deprecatedAlias + " is read as MCP_OAUTH_ALLOW_PRIVATE_IP_JWKS and will be refused in v0.17.0; remove it")
	}
	if !allow {
		return
	}
	logger.Warn("MCP_OAUTH_ALLOW_PRIVATE_IP_JWKS (Helm app.oauth.allowPrivateIPJWKS, aliases MCP_OAUTH_ALLOW_PRIVATE_URLS and OAUTH_ALLOW_PRIVATE_URLS) has no effect and will be removed; the JWKS of the configured issuer host may resolve to a private address without it; list any other JWKS host in OAUTH_ALLOW_PRIVATE_IP_JWKS_HOSTS (Helm app.oauth.allowPrivateIPJWKSHosts)")
}
