// Package oauth provides OAuth 2.1 Authorization Server setup for mcp-prometheus.
//
// It wraps the [github.com/giantswarm/mcp-oauth] library to initialise an HTTP handler
// that exposes the full OAuth 2.1 flow (PKCE, token rotation, dynamic client
// registration) backed by a Dex or Google provider. mcp-oauth's
// oauthconfig.SettingsFromEnv reads the OAUTH_* environment variables.
//
// # Usage
//
//	settings, err := oauth.SettingsFromEnv(logger)
//	if err != nil { ... }
//	handler, cleanup, err := oauth.NewHandler(ctx, settings, []string{"/mcp"}, logger)
//	if err != nil { ... }
//	defer cleanup()
//	handler.RegisterAuthorizationServerMetadataRoutes(mux)
//	handler.RegisterProtectedResourceMetadataRoutes(mux, "/mcp")
//	mux.HandleFunc("/oauth/authorize", handler.ServeAuthorization)
//	mux.Handle("/mcp", handler.ValidateToken(mcpHandler))
package oauth
