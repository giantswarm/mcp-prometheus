# mcp-prometheus

CIMD is enabled by default. DCR is deprecated by MCP 2026-07-28 and remains a
compatibility fallback; see the [OAuth registration guide](../../docs/oauth-client-registration.md).

A Helm chart for mcp-prometheus - MCP server for Prometheus metrics

**Homepage:** <https://github.com/giantswarm/mcp-prometheus>

## Maintainers

| Name | Email | URL |
| ---- | ------ | --- |
| Giant Swarm | <team-planeteers@giantswarm.io> |  |

## Source Code

* <https://github.com/giantswarm/mcp-prometheus>

## Requirements

Kubernetes: `>=1.25.0-0`

| Repository | Name | Version |
|------------|------|---------|
| oci://gsoci.azurecr.io/charts/giantswarm | helm-mcp-lib | 0.8.0 |

## Rolling on credential rotation

The server reads its OAuth credentials (the Dex or Google client secret, the
token encryption key, the Valkey password) from a Secret at start and never
again. The pod template carries a `checksum/oauth-secret` annotation so a
changed credential restarts the server:

- With `app.oauth.existingSecret` empty the chart renders the Secret from
  `app.oauth.dexClientSecret` (or `googleClientSecret`), `app.oauth.encryptionKey`
  and `app.oauth.storage.valkey.password`; the annotation is the SHA-256 of that
  Secret's data and follows every change of those values.
- With `app.oauth.existingSecret` set the chart cannot read the Secret; the
  annotation is `app.oauth.existingSecretChecksum` verbatim. Change it in the
  same change that rotates the Secret (a hash over the new data, a counter, a
  date). A Flux `HelmRelease` can instead feed the Secret's keys into the values
  above through `valuesFrom` entries with `targetPath`, so the chart renders the
  Secret itself and the checksum follows the rotation on its own.

## Values

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| replicaCount | int | `1` | Replicas while autoscaling is off. |
| image.registry | string | `"gsoci.azurecr.io"` |  |
| image.repository | string | `"giantswarm/mcp-prometheus"` |  |
| image.pullPolicy | string | `"IfNotPresent"` |  |
| image.tag | string | `""` |  |
| imagePullSecrets | list | `[]` |  |
| nameOverride | string | `""` |  |
| fullnameOverride | string | `""` |  |
| serviceAccount.create | bool | `true` |  |
| serviceAccount.automount | bool | `true` |  |
| serviceAccount.annotations | object | `{}` |  |
| serviceAccount.name | string | `""` |  |
| podAnnotations | object | `{}` |  |
| podLabels | object | `{}` |  |
| podSecurityContext.runAsUser | int | `1000` |  |
| podSecurityContext.runAsGroup | int | `1000` |  |
| podSecurityContext.runAsNonRoot | bool | `true` |  |
| podSecurityContext.fsGroup | int | `1000` |  |
| securityContext.runAsUser | int | `1000` |  |
| securityContext.runAsGroup | int | `1000` |  |
| service.type | string | `"ClusterIP"` |  |
| service.port | int | `8080` |  |
| resources.limits.cpu | string | `"500m"` |  |
| resources.limits.memory | string | `"512Mi"` |  |
| resources.requests.cpu | string | `"100m"` |  |
| resources.requests.memory | string | `"128Mi"` |  |
| livenessProbe | object | `{}` |  |
| readinessProbe | object | `{}` |  |
| startupProbe | object | `{}` |  |
| autoscaling.enabled | bool | `false` |  |
| autoscaling.minReplicas | int | `1` |  |
| autoscaling.maxReplicas | int | `100` |  |
| autoscaling.targetCPUUtilizationPercentage | int | `80` |  |
| observability | object | `{}` |  |
| oauth | object | `{}` |  |
| httpRoute | object | `{}` |  |
| ciliumNetworkPolicy.enabled | bool | `true` |  |
| ciliumNetworkPolicy.ingress | list | `[]` |  |
| ciliumNetworkPolicy.egress | list | `[]` |  |
| nodeSelector | object | `{}` |  |
| tolerations | list | `[]` |  |
| affinity | object | `{}` |  |
| ingress | object | `{"annotations":{},"className":"","enabled":false,"hosts":[{"host":"mcp-prometheus.local","paths":[{"path":"/","pathType":"Prefix"}]}],"tls":[]}` | Deprecated: use httpRoute, or a route of your own. Removed in the next release. |
| monitoring | object | `{"enabled":true,"serviceMonitor":{"enabled":false,"labels":{}}}` | Deprecated: use observability.metrics. Read only where observability.metrics does not set the key. |
| app.server.transport | string | `"streamable-http"` |  |
| app.server.httpAddr | string | `":8080"` |  |
| app.server.sseEndpoint | string | `"/sse"` |  |
| app.server.messageEndpoint | string | `"/message"` |  |
| app.server.httpEndpoint | string | `"/mcp"` |  |
| app.server.debug | bool | `false` |  |
| app.server.metricsAddr | string | `":9091"` | Deprecated: use observability.metrics.port. The port of the observability HTTP server (/metrics, /healthz, /readyz), read where observability.metrics.port is not set. |
| app.oauth | object | `{"accessTokenFormat":"opaque","allowPrivateIPJWKS":false,"allowPrivateIPJWKSHosts":[],"allowPublicRegistration":false,"clientIDMetadataDocuments":{"preRegistered":[]},"dexCASecret":{"key":"ca.crt","name":""},"dexClientSecret":"","enabled":false,"encryptionKey":"","existingSecret":"","existingSecretChecksum":"","google":{"clientID":""},"googleClientSecret":"","provider":"dex","redirectURL":"","resourceServer":{"trustedIssuers":[]},"storage":{"type":"memory","valkey":{"existingSecret":"","keyPrefix":"","password":"","secretKeyPassword":"valkey-password","tlsEnabled":false,"url":""}},"trustedAudiences":[]}` | Deprecated: use oauth (the library's values). Each key here is read only where the oauth key it maps to is not set, and the whole block is removed in the next release. An existingSecret is read with the keys DEX_CLIENT_SECRET (or GOOGLE_CLIENT_SECRET) and MCP_OAUTH_ENCRYPTION_KEY; set oauth.authorizationServer.openIDProvider.client.secretKeyRef and oauth.encryptionKey.secretKeyRef for other keys. trustedAudiences, allowPrivateIPJWKSHosts, allowPublicRegistration, redirectURL and storage.valkey.keyPrefix have no oauth key and are rendered as the environment variables they always were. |
| app.oauth.allowPrivateIPJWKS | bool | `false` | Deprecated, no effect: the configured issuer host may resolve to a private address without it; list any other JWKS host in allowPrivateIPJWKSHosts. |
| app.oauth.allowPrivateIPJWKSHosts | list | `[]` | Hosts, other than the issuer's own, whose JWKS may resolve to an RFC 1918 or RFC 4193 address: a jwks_uri the IdP's discovery document puts on another host. Exact hostnames, no port. The issuer host needs no entry. Loopback and link-local stay refused. |
| app.oauth.accessTokenFormat | string | `"opaque"` | Access token format: "opaque" or "jwt". Rendered as OAUTH_ACCESS_TOKEN_FORMAT. Exchanging ID-JAGs for access tokens (a resourceServer.trustedIssuers entry with idPAuthorizationServer) requires "jwt". JWT access tokens are signed with a key derived from the encryption key, so replicas that share it sign alike. |
| app.oauth.resourceServer.trustedIssuers | list | `[]` | Issuers whose JWTs this server accepts, rendered as OAUTH_TRUSTED_ISSUERS. Each entry takes issuer, jwksURI and audiences (required; the accepted aud of bearer tokens, normally the MCP endpoint URL; an ID-JAG's aud is this server's issuer and is checked apart) and optionally subjectClaim, acceptedTypHeaders, allowedClaims, allowPrivateIPJWKSHosts, openIDProvider, idPAuthorizationServer and certificateAuthority, the PEM CA of the JWKS endpoint as {secretKeyRef: {name, key}} or {configMapKeyRef: {name, key}}. idPAuthorizationServer: true lets a client such as muster exchange the issuer's Identity Assertion JWT Authorization Grants (ID-JAGs) for an access token of this server; it requires accessTokenFormat jwt. The list is a trust anchor: set it only in the release's own values. |
| app.oauth.clientIDMetadataDocuments.preRegistered | list | `[]` | Documents used as configured instead of fetched, rendered as OAUTH_PRE_REGISTERED_CLIENT_ID_METADATA_DOCUMENTS, for installations that cannot reach a client's document host. Copy each from its live URL and review it; a changed list rolls the pods. |
| app.tenancy.mode | string | `"grafana-organization"` |  |
| app.tenancy.static.tenants | string | `""` |  |
| app.tenancy.static.groups | object | `{}` |  |
| app.env | list | `[]` |  |
| gatewayAPI | object | `{"backendTrafficPolicy":{"annotations":{},"enabled":false,"labels":{},"timeout":"0s"},"enabled":false,"httpRoute":{"annotations":{},"hostnames":[],"labels":{},"parentRefs":[],"rules":[]}}` | Deprecated: use httpRoute for the route. backendTrafficPolicy stays here. |
| gatewayAPI.enabled | bool | `false` | Deprecated: use httpRoute.enabled. |
| gatewayAPI.httpRoute | object | `{"annotations":{},"hostnames":[],"labels":{},"parentRefs":[],"rules":[]}` | Deprecated: use httpRoute (parentRefs, hostnames, labels, annotations, rules). A rule without matches matches PathPrefix /. |
