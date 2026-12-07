# mcp-prometheus

CIMD is enabled by default. DCR is deprecated by MCP 2026-07-28 and remains a
compatibility fallback; see the [OAuth registration guide](../../docs/oauth-client-registration.md).

A Helm chart for mcp-prometheus - MCP server for Prometheus metrics

**Homepage:** <https://github.com/giantswarm/mcp-prometheus>

## Maintainers

| Name | Email | Url |
| ---- | ------ | --- |
| Giant Swarm | <team-planeteers@giantswarm.io> |  |

## Source Code

* <https://github.com/giantswarm/mcp-prometheus>

## Requirements

Kubernetes: `>=1.25.0-0`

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
| replicaCount | int | `1` |  |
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
| securityContext.readOnlyRootFilesystem | bool | `true` |  |
| securityContext.allowPrivilegeEscalation | bool | `false` |  |
| securityContext.runAsUser | int | `1000` |  |
| securityContext.runAsGroup | int | `1000` |  |
| securityContext.runAsNonRoot | bool | `true` |  |
| securityContext.seccompProfile.type | string | `"RuntimeDefault"` |  |
| securityContext.capabilities.drop[0] | string | `"ALL"` |  |
| service.type | string | `"ClusterIP"` |  |
| service.port | int | `8080` |  |
| service.appProtocol | string | `""` |  |
| ingress.enabled | bool | `false` |  |
| ingress.className | string | `""` |  |
| ingress.annotations | object | `{}` |  |
| ingress.hosts[0].host | string | `"mcp-prometheus.local"` |  |
| ingress.hosts[0].paths[0].path | string | `"/"` |  |
| ingress.hosts[0].paths[0].pathType | string | `"Prefix"` |  |
| ingress.tls | list | `[]` |  |
| resources.limits.cpu | string | `"500m"` |  |
| resources.limits.memory | string | `"512Mi"` |  |
| resources.requests.cpu | string | `"100m"` |  |
| resources.requests.memory | string | `"128Mi"` |  |
| livenessProbe | object | `{}` |  |
| readinessProbe | object | `{}` |  |
| autoscaling.enabled | bool | `false` |  |
| autoscaling.minReplicas | int | `1` |  |
| autoscaling.maxReplicas | int | `100` |  |
| autoscaling.targetCPUUtilizationPercentage | int | `80` |  |
| volumes[0].name | string | `"tmp"` |  |
| volumes[0].emptyDir | object | `{}` |  |
| volumeMounts[0].name | string | `"tmp"` |  |
| volumeMounts[0].mountPath | string | `"/tmp"` |  |
| ciliumNetworkPolicy.enabled | bool | `true` |  |
| ciliumNetworkPolicy.labels | object | `{}` |  |
| ciliumNetworkPolicy.annotations | object | `{}` |  |
| ciliumNetworkPolicy.ingress.muster.namespace | string | `"agent-platform"` |  |
| ciliumNetworkPolicy.ingress.muster.matchLabels."app.kubernetes.io/name" | string | `"muster"` |  |
| ciliumNetworkPolicy.ingress.metricsScrapers[0].namespace | string | `"kube-system"` |  |
| ciliumNetworkPolicy.ingress.metricsScrapers[0].matchLabels."app.kubernetes.io/instance" | string | `"alloy-metrics"` |  |
| ciliumNetworkPolicy.ingress.teleportPeers[0].namespace | string | `"kube-system"` |  |
| ciliumNetworkPolicy.ingress.teleportPeers[0].matchLabels.app | string | `"teleport-kube-agent"` |  |
| ciliumNetworkPolicy.ingress.gatewayPeers[0].namespace | string | `"envoy-gateway-system"` |  |
| ciliumNetworkPolicy.ingress.gatewayPeers[0].matchLabels."app.kubernetes.io/name" | string | `"envoy"` |  |
| ciliumNetworkPolicy.ingress.additionalPeers | list | `[]` |  |
| monitoring.enabled | bool | `true` |  |
| monitoring.serviceMonitor.enabled | bool | `false` |  |
| monitoring.serviceMonitor.labels | object | `{}` |  |
| nodeSelector | object | `{}` |  |
| tolerations | list | `[]` |  |
| affinity | object | `{}` |  |
| app.server.transport | string | `"streamable-http"` |  |
| app.server.httpAddr | string | `":8080"` |  |
| app.server.sseEndpoint | string | `"/sse"` |  |
| app.server.messageEndpoint | string | `"/message"` |  |
| app.server.httpEndpoint | string | `"/mcp"` |  |
| app.server.debug | bool | `false` |  |
| app.server.metricsAddr | string | `":9091"` |  |
| app.oauth.enabled | bool | `false` |  |
| app.oauth.provider | string | `"dex"` |  |
| app.oauth.redirectURL | string | `""` |  |
| app.oauth.google.clientID | string | `""` |  |
| app.oauth.existingSecret | string | `""` |  |
| app.oauth.existingSecretChecksum | string | `""` |  |
| app.oauth.dexClientSecret | string | `""` |  |
| app.oauth.googleClientSecret | string | `""` |  |
| app.oauth.encryptionKey | string | `""` |  |
| app.oauth.allowPublicRegistration | bool | `false` |  |
| app.oauth.allowPrivateIPJWKS | bool | `false` | Deprecated, no effect: the configured issuer host may resolve to a private address without it; list any other JWKS host in allowPrivateIPJWKSHosts. |
| app.oauth.allowPrivateIPJWKSHosts | list | `[]` | Hosts, other than the issuer's own, whose JWKS may resolve to an RFC 1918 or RFC 4193 address: a jwks_uri the IdP's discovery document puts on another host. Exact hostnames, no port. The issuer host needs no entry. Loopback and link-local stay refused. |
| app.oauth.allowPrivateURLs | bool | `false` | Deprecated, no effect. Refused from v0.14.0. |
| app.oauth.dexCASecret.name | string | `""` |  |
| app.oauth.dexCASecret.key | string | `"ca.crt"` |  |
| app.oauth.storage.type | string | `"memory"` |  |
| app.oauth.storage.valkey.url | string | `""` |  |
| app.oauth.storage.valkey.password | string | `""` |  |
| app.oauth.storage.valkey.existingSecret | string | `""` |  |
| app.oauth.storage.valkey.secretKeyPassword | string | `"valkey-password"` |  |
| app.oauth.storage.valkey.tlsEnabled | bool | `false` |  |
| app.oauth.storage.valkey.keyPrefix | string | `"mcp-prometheus:"` |  |
| app.oauth.trustedAudiences | list | `[]` |  |
| app.oauth.resource | string | `""` | This server's resource identifier (RFC 8707), rendered as OAUTH_RESOURCE: normally the MCP endpoint URL, such as https://mcp-prometheus.example.com/mcp. Clients that bind tokens to the endpoint they call, such as muster redeeming ID-JAGs, require it. Empty uses the issuer. |
| app.oauth.accessTokenFormat | string | `"opaque"` | Access token format: "opaque" or "jwt". Rendered as OAUTH_ACCESS_TOKEN_FORMAT. Redeeming ID-JAGs (a resourceServer.trustedIssuers entry with idPAuthorizationServer) requires "jwt". JWT access tokens are signed with a key derived from the encryption key, so replicas that share it sign alike. |
| app.oauth.resourceServer.trustedIssuers | list | `[]` | Issuers whose JWTs this server accepts, rendered as OAUTH_TRUSTED_ISSUERS. Each entry takes issuer, jwksURI and audiences (required) and optionally subjectClaim, acceptedTypHeaders, allowedClaims, allowPrivateIPJWKSHosts, openIDProvider, idPAuthorizationServer and certificateAuthority, the PEM CA of the JWKS endpoint as {secretKeyRef: {name, key}} or {configMapKeyRef: {name, key}}. idPAuthorizationServer: true lets a client such as muster redeem the issuer's Identity Assertion JWT Authorization Grants (ID-JAGs) for an access token of this server; it requires accessTokenFormat jwt. The list is a trust anchor: set it only in the release's own values. |
| app.oauth.clientIDMetadataDocuments.preRegistered | list | `[]` | Documents used as configured instead of fetched, rendered as OAUTH_PRE_REGISTERED_CLIENT_ID_METADATA_DOCUMENTS, for installations that cannot reach a client's document host. Copy each from its live URL and review it; a changed list rolls the pods. |
| app.tenancy.mode | string | `"grafana-organization"` |  |
| app.tenancy.static.tenants | string | `""` |  |
| app.tenancy.static.groups | object | `{}` |  |
| app.env | list | `[]` |  |
| gatewayAPI.enabled | bool | `false` |  |
| gatewayAPI.httpRoute.parentRefs | list | `[]` |  |
| gatewayAPI.httpRoute.hostnames | list | `[]` |  |
| gatewayAPI.httpRoute.labels | object | `{}` |  |
| gatewayAPI.httpRoute.annotations | object | `{}` |  |
| gatewayAPI.httpRoute.rules | list | `[]` |  |
| gatewayAPI.backendTrafficPolicy.enabled | bool | `false` |  |
| gatewayAPI.backendTrafficPolicy.timeout | string | `"0s"` |  |
| gatewayAPI.backendTrafficPolicy.annotations | object | `{}` |  |
| gatewayAPI.backendTrafficPolicy.labels | object | `{}` |  |
