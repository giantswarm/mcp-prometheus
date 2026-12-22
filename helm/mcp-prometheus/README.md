# mcp-prometheus

CIMD is enabled by default. DCR, which MCP 2026-07-28 deprecates, is off by default;
see the [OAuth registration guide](../../docs/oauth-client-registration.md).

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
| oci://gsoci.azurecr.io/charts/giantswarm | helm-mcp-lib | 0.14.2 |

## Rolling on credential rotation

The server reads its OAuth credentials (the client secret, the token encryption
key, the Valkey password) from files under `/etc/mcp-oauth` at start and never
again, so a rotated credential reaches it only with a new pod:

- The encryption key the chart generates (`oauth.encryptionKey.secretKeyRef`
  unset) is never rotated; the pod carries its `checksum/oauth-encryption-key`.
- The deprecated `app.oauth` block's chart-rendered Secret
  (`app.oauth.dexClientSecret`, `app.oauth.encryptionKey`) is hashed into the
  `checksum/oauth-secret` annotation, which follows every change of those values.
- A Secret of your own cannot be read by the chart. Change a `podAnnotations`
  entry (a hash over the new data, a counter, a date) in the same change that
  rotates the Secret.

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
| httpRoute.rules[0].matches[0].path.type | string | `"PathPrefix"` |  |
| httpRoute.rules[0].matches[0].path.value | string | `"/"` |  |
| httpRoute.rules[0].timeouts.request | string | `"150s"` |  |
| ciliumNetworkPolicy.enabled | bool | `true` |  |
| ciliumNetworkPolicy.ingress | list | `[]` |  |
| ciliumNetworkPolicy.egress | list | `[]` |  |
| nodeSelector | object | `{}` |  |
| tolerations | list | `[]` |  |
| affinity | object | `{}` |  |
| monitoring | object | `{"enabled":true,"serviceMonitor":{"enabled":false,"labels":{}}}` | Deprecated: use observability.metrics. Read only where observability.metrics does not set the key. |
| app.server.transport | string | `"streamable-http"` |  |
| app.server.httpAddr | string | `":8080"` |  |
| app.server.sseEndpoint | string | `"/sse"` |  |
| app.server.messageEndpoint | string | `"/message"` |  |
| app.server.httpEndpoint | string | `"/mcp"` |  |
| app.server.debug | bool | `false` |  |
| app.oauth | object | `{"allowPrivateIPJWKS":false,"allowPrivateURLs":false,"dexCASecret":{"key":"ca.crt","name":""},"dexClientSecret":"","enabled":false,"encryptionKey":"","existingSecret":"","existingSecretChecksum":"","provider":"dex","redirectURL":"","storage":{"type":"memory","valkey":{"existingSecret":"","keyPrefix":"mcp-prometheus:","secretKeyPassword":"valkey-password","tlsEnabled":false,"url":""}},"trustedAudiences":[]}` | Deprecated: use oauth (the library's values). Each key here is read only where the oauth key it maps to is not set, and the whole block is removed in the next release (docs/chart-values-migration.md). |
| app.oauth.allowPrivateIPJWKS | bool | `false` | Deprecated, no effect: the configured issuer host may resolve to a private address without it. |
| app.oauth.allowPrivateURLs | bool | `false` | Deprecated, no effect. |
| app.tenancy.mode | string | `"grafana-organization"` |  |
| app.tenancy.static.tenants | string | `""` |  |
| app.tenancy.static.groups | object | `{}` |  |
| app.env | list | `[]` | Deprecated: use extraEnv (the library's). Environment variables of the server, such as the Prometheus and Alertmanager settings below. The OAuth names MCP_OAUTH_ISSUER, DEX_ISSUER_URL, DEX_CLIENT_ID and DEX_REDIRECT_URL (or their OAUTH_* names) are read as oauth.authorizationServer.issuer, openIDProvider.issuer, openIDProvider.client.id and the callback where those are not set, and are not passed on. |
| gatewayAPI | object | `{"backendTrafficPolicy":{"enabled":false},"enabled":false,"httpRoute":{"hostnames":[],"parentRefs":[]}}` | Deprecated: use httpRoute. |
| gatewayAPI.enabled | bool | `false` | Deprecated: use httpRoute.enabled. |
| gatewayAPI.httpRoute | object | `{"hostnames":[],"parentRefs":[]}` | Deprecated: use httpRoute.parentRefs and httpRoute.hostnames. |
| gatewayAPI.backendTrafficPolicy | object | `{"enabled":false}` | Deprecated, no effect: the route's rule carries the request timeout (httpRoute.rules[].timeouts), so no BackendTrafficPolicy is rendered. |
