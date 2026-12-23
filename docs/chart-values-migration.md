# Chart values migration to helm-mcp-lib

From v0.17.0 the chart renders its objects with the
[helm-mcp-lib](https://github.com/giantswarm/helm-mcp-lib) library chart. Its values
schema documents the keys below. The deprecated keys still work in this release: each is
read only where its replacement is not set, and NOTES.txt lists the deprecated keys a
release sets. The next release removes them.

| Deprecated key | Replacement |
|---|---|
| `app.oauth.enabled` | `oauth.enabled` |
| `app.oauth.provider` (`dex` only) | `oauth.authorizationServer.openIDProvider.type` |
| `app.env` `MCP_OAUTH_ISSUER` (`OAUTH_ISSUER`) | `oauth.authorizationServer.issuer` |
| `app.env` `DEX_ISSUER_URL` (`OAUTH_DEX_ISSUER_URL`) | `oauth.authorizationServer.openIDProvider.issuer` |
| `app.env` `DEX_CLIENT_ID` (`OAUTH_DEX_CLIENT_ID`) | `oauth.authorizationServer.openIDProvider.client.id` |
| `app.env` `DEX_REDIRECT_URL`, `app.oauth.redirectURL` | none: the callback is the issuer plus `/oauth/callback` |
| `app.env` `PROMETHEUS_URL`, `ALERTMANAGER_URL` | `prometheus.url`, `alertmanager.url` |
| `app.env` `MCP_ALLOW_BACKEND_URL_OVERRIDES` | `allowBackendURLOverrides`, `false` by default: the variable alone no longer allows overrides, set the value to `true` |
| `app.env`, its other variables | `extraEnv` |
| `app.tenancy.mode`, `app.tenancy.static.groups` | `tenancy.mode`, `tenancy.static.groups` |
| `app.tenancy.static.tenants` (comma-separated) | `tenancy.static.tenants` (a list) |
| `app.server.transport: sse`, `sseEndpoint`, `messageEndpoint` | none: the sse transport is removed in the next release |
| `app.oauth.existingSecret` | `oauth.authorizationServer.openIDProvider.client.secretKeyRef` and `oauth.encryptionKey.secretKeyRef`, each with its Secret's name and key (`DEX_CLIENT_SECRET` and `MCP_OAUTH_ENCRYPTION_KEY` in the Secrets the installations use, so stored tokens stay readable) |
| `app.oauth.dexClientSecret`, `encryptionKey` | a Secret of your own, referenced as above; without `oauth.encryptionKey.secretKeyRef` the chart generates the key and keeps it across upgrades |
| `app.oauth.dexCASecret` | `oauth.authorizationServer.openIDProvider.certificateAuthority.secretKeyRef` |
| `app.oauth.allowPrivateIPJWKS`, `allowPrivateURLs` | none: they have no effect ([private JWKS](private-jwks-migration.md)) |
| `app.oauth.existingSecretChecksum` | an annotation in `podAnnotations` |
| `app.oauth.storage.type` | `oauth.storage.type` |
| `app.oauth.storage.valkey.url`, `tlsEnabled` | `oauth.storage.valkey.address`, `tls` |
| `app.oauth.storage.valkey.existingSecret`, `secretKeyPassword` | `oauth.storage.valkey.password.secretKeyRef` |
| `app.oauth.storage.valkey.keyPrefix` (default `mcp-prometheus:`) | `oauth.storage.valkey.keyPrefix` (default mcp-oauth's `mcp:`): set the prefix the release used, or its stored sessions are lost |
| `app.oauth.trustedAudiences` | an `oauth.resourceServer.trustedIssuers` entry for the OpenID Provider with these `audiences`, `openIDProvider: true`, its `jwksURI`, `acceptedTypHeaders: ["", "JWT"]` and, for a private Dex, `allowPrivateIPJWKSHosts`, plus `requireResourceAccessTokens: false` ([SSO token forwarding](../README.md#sso-token-forwarding-deprecated)) |
| `monitoring.enabled`, `monitoring.serviceMonitor` | `observability.metrics.enabled`, `observability.metrics.serviceMonitor` |
| `gatewayAPI.enabled`, `gatewayAPI.httpRoute.parentRefs`, `hostnames` | `httpRoute.enabled`, `httpRoute.parentRefs`, `hostnames` |
| `gatewayAPI.backendTrafficPolicy.enabled` | none: the route's rule carries `timeouts.request: 150s` ([Gateway API HTTPRoute timeouts](https://gateway-api.sigs.k8s.io/api-types/httproute/#timeouts-optional)), so the chart renders no Envoy Gateway BackendTrafficPolicy |

Refused from v0.17.0, since no installation sets them. Set the replacement instead:

| Removed key | Replacement |
|---|---|
| `app.oauth.provider: google`, `google.clientID`, `googleClientSecret` | `oauth.authorizationServer.openIDProvider` with `type: google` |
| `app.oauth.storage.valkey.password` | `oauth.storage.valkey.password.secretKeyRef` |
| `app.oauth.allowPublicRegistration` | `oauth.authorizationServer.dynamicClientRegistration` |
| `app.oauth.allowPrivateIPJWKSHosts` | the issuer entry's `allowPrivateIPJWKSHosts` |
| `app.oauth.accessTokenFormat` | `oauth.authorizationServer.accessTokenFormat` |
| `app.oauth.resourceServer.trustedIssuers` | `oauth.resourceServer.trustedIssuers` |
| `app.oauth.resourceServer.trustedIssuers[].idPAuthorizationServer` | an entry in `oauth.authorizationServer.idPAuthorizationServers`, and a `trustedIssuers` entry only where the issuer's bearer tokens must be accepted too ([ID-JAG](id-jag.md)) |
| `app.oauth.clientIDMetadataDocuments.preRegistered` | `oauth.authorizationServer.clientIDMetadataDocuments.preRegistered` |
| `app.server.metricsAddr` | `observability.metrics.port` |
| `app.server.httpAddr`, `httpEndpoint` | `service.port`, `mcp.path` |
| `app.server.transport: stdio` | none: the chart serves HTTP |
| `app.server.debug` | `logging.verbose` |
| `gatewayAPI.httpRoute.labels`, `annotations`, `rules` | `httpRoute.labels`, `annotations`, `rules` |
| `gatewayAPI.backendTrafficPolicy.timeout`, `annotations`, `labels` | `httpRoute.rules[].timeouts` |
| `ingress` | `httpRoute`, or a route of your own |
| `service.appProtocol` | none |
| `ciliumNetworkPolicy.labels`, `annotations` and the `ingress` peer keys (`muster`, `metricsScrapers`, `teleportPeers`, `gatewayPeers`, `additionalPeers`) | the chart writes those rules itself; further rules go into `ciliumNetworkPolicy.ingress` and `egress` as written |

## Changed defaults

- The HTTPRoute's rule sets a request timeout of 150 seconds, above the 2 minutes the server
  gives a tool call. A `httpRoute.rules` list replaces that rule, timeout included.
- `/metrics` moves from port 9091 to 9464, and the probes to the http port.
- `oauth.storage.valkey.tls` defaults to true. For a Valkey without TLS set it to false:
  `app.oauth.storage.valkey.tlsEnabled` defaults to false.
- `requireResourceAccessTokens` defaults to true with the `oauth` keys, as MCP requires, and
  the chart refuses false without `trustedIssuers`.
- The forwarded ID tokens of `app.oauth.trustedAudiences` are validated as tokens of a trusted
  issuer rather than through `OAUTH_TRUSTED_AUDIENCES`.
- Dynamic Client Registration is off. Without an initial access token it registered no client
  before either.
- The server refuses to start with both `tenancy.static.tenants` and `tenancy.static.groups`.
- The credentials are files under `/etc/mcp-oauth` instead of environment variables.
- The CiliumNetworkPolicy allows DNS through Cilium's DNS proxy.
- Autoscaling runs 2 to 6 replicas at 70% CPU when it is turned on.
- The Deployment keeps three old ReplicaSets. The container gets an ephemeral-storage request
  and limit, `GOMEMLIMIT` and `GOGC`, and the pod a startup probe.
- The ServiceMonitor has a 60s interval and the `observability.giantswarm.io/tenant: giantswarm`
  label.
