{{/*
Names and labels are helm-mcp-lib's, so every object the chart renders itself
carries the same labels as the library's.
*/}}
{{- define "mcp-prometheus.name" -}}
{{- include "helm-mcp-lib.name" . -}}
{{- end }}

{{- define "mcp-prometheus.fullname" -}}
{{- include "helm-mcp-lib.fullname" . -}}
{{- end }}

{{- define "mcp-prometheus.labels" -}}
{{- include "helm-mcp-lib.labels" . -}}
{{- end }}

{{- define "mcp-prometheus.selectorLabels" -}}
{{- include "helm-mcp-lib.selectorLabels" . -}}
{{- end }}

{{- define "mcp-prometheus.serviceAccountName" -}}
{{- include "helm-mcp-lib.serviceAccountName" . -}}
{{- end }}

{{/*
OAuth identity provider of the deprecated app.oauth.provider, defaulting to
dex and refusing anything the binary does not implement.
*/}}
{{- define "mcp-prometheus.oauthProvider" -}}
{{- $p := .Values.app.oauth.provider | default "dex" -}}
{{- if not (has $p (list "dex" "google")) -}}
{{- fail (printf "app.oauth.provider must be one of: dex, google (got %q)" $p) -}}
{{- end -}}
{{- $p -}}
{{- end }}

{{/*
Effective tenancy mode (app.tenancy.mode), defaulting to grafana-organization.
*/}}
{{- define "mcp-prometheus.tenancyMode" -}}
{{- .Values.app.tenancy.mode | default "grafana-organization" -}}
{{- end }}

{{/*
"true" while the deprecated app.oauth block has the chart render its own
credentials Secret (templates/oauth-secret.yaml).
*/}}
{{- define "mcp-prometheus.rendersOAuthSecret" -}}
{{- and .Values.app.oauth.enabled (not .Values.app.oauth.existingSecret) -}}
{{- end }}

{{/*
Data of the credentials Secret the deprecated app.oauth block renders: the
provider's client secret, the token encryption key and, when set, the Valkey
password.
*/}}
{{- define "mcp-prometheus.oauthSecretData" -}}
{{- if eq (include "mcp-prometheus.oauthProvider" .) "google" -}}
OAUTH_GOOGLE_CLIENT_SECRET: {{ .Values.app.oauth.googleClientSecret | b64enc | quote }}
{{- else -}}
OAUTH_DEX_CLIENT_SECRET: {{ .Values.app.oauth.dexClientSecret | b64enc | quote }}
{{- end }}
OAUTH_ENCRYPTION_KEY: {{ .Values.app.oauth.encryptionKey | b64enc | quote }}
{{- if .Values.app.oauth.storage.valkey.password }}
OAUTH_VALKEY_PASSWORD: {{ .Values.app.oauth.storage.valkey.password | b64enc | quote }}
{{- end }}
{{- end }}

{{/*
The deprecated OAuth variable names of app.env this chart reads into oauth.*,
by the oauth key they set.
*/}}
{{- define "mcp-prometheus.legacyOAuthEnv" -}}
issuer: [OAUTH_ISSUER, MCP_OAUTH_ISSUER]
dexIssuer: [OAUTH_DEX_ISSUER_URL, DEX_ISSUER_URL]
dexClientID: [OAUTH_DEX_CLIENT_ID, DEX_CLIENT_ID]
googleClientID: [OAUTH_GOOGLE_CLIENT_ID, GOOGLE_CLIENT_ID]
redirectURL: [OAUTH_DEX_REDIRECT_URL, OAUTH_GOOGLE_REDIRECT_URL, OAUTH_REDIRECT_URL, DEX_REDIRECT_URL]
{{- end }}

{{/*
The values the chart renders with, as the library reads them, resolved once
per render into .Values: oauth, observability, the probes, httpRoute and
ciliumNetworkPolicy, each set key over the value derived from the deprecated
keys over mcp-prometheus's defaults. The server's own env is kept under
.Values.__mcpPrometheus.env. Every template that reads one of these calls this
first.
*/}}
{{- define "mcp-prometheus.resolveValues" -}}
{{- if not (hasKey .Values "__mcpPrometheus") -}}
{{- $app := .Values.app -}}
{{- $legacy := $app.oauth -}}
{{- $fullname := include "mcp-prometheus.fullname" . -}}
{{- $provider := include "mcp-prometheus.oauthProvider" . -}}

{{- /* Literal app.env values by name; valueFrom entries are passed on as they are. */ -}}
{{- $literal := dict -}}
{{- range $app.env -}}
{{- if hasKey . "value" }}{{ $_ := set $literal .name (toString .value) }}{{ end -}}
{{- end -}}
{{- $names := include "mcp-prometheus.legacyOAuthEnv" . | fromYaml -}}
{{- $fromEnv := dict -}}
{{- $consumed := dict -}}
{{- range $key, $candidates := $names -}}
{{- range $candidates -}}
{{- if and (hasKey $literal .) (not (hasKey $fromEnv $key)) -}}
{{- $_ := set $fromEnv $key (get $literal .) -}}
{{- end -}}
{{- if hasKey $literal . }}{{ $_ := set $consumed . true }}{{ end -}}
{{- end -}}
{{- end -}}

{{- /* oauth: mcp-prometheus's defaults, then the deprecated app.oauth, then oauth. */ -}}
{{- $defaults := dict
  "enabled" false
  "resourceServer" (dict "requireResourceAccessTokens" false)
  "authorizationServer" (dict "storage" (dict "valkey" (dict "tls" false)))
-}}
{{- $openIDProvider := dict "type" $provider "client" dict -}}
{{- if eq $provider "google" -}}
{{- with $legacy.google.clientID | default $fromEnv.googleClientID }}{{ $_ := set $openIDProvider.client "id" . }}{{ end -}}
{{- else -}}
{{- with $fromEnv.dexIssuer }}{{ $_ := set $openIDProvider "issuer" . }}{{ end -}}
{{- with $fromEnv.dexClientID }}{{ $_ := set $openIDProvider.client "id" . }}{{ end -}}
{{- with $legacy.dexCASecret.name -}}
{{- $_ := set $openIDProvider "certificateAuthority" (dict "secretKeyRef" (dict "name" . "key" ($legacy.dexCASecret.key | default "ca.crt"))) -}}
{{- end -}}
{{- end -}}
{{- $encryptionKey := dict -}}
{{- if $legacy.existingSecret -}}
{{- $_ := set $openIDProvider.client "secretKeyRef" (dict "name" $legacy.existingSecret "key" (ternary "GOOGLE_CLIENT_SECRET" "DEX_CLIENT_SECRET" (eq $provider "google"))) -}}
{{- $encryptionKey = dict "secretKeyRef" (dict "name" $legacy.existingSecret "key" "MCP_OAUTH_ENCRYPTION_KEY") -}}
{{- else if eq (include "mcp-prometheus.rendersOAuthSecret" .) "true" -}}
{{- $_ := set $openIDProvider.client "secretKeyRef" (dict "name" (printf "%s-oauth" $fullname) "key" (ternary "OAUTH_GOOGLE_CLIENT_SECRET" "OAUTH_DEX_CLIENT_SECRET" (eq $provider "google"))) -}}
{{- $encryptionKey = dict "secretKeyRef" (dict "name" (printf "%s-oauth" $fullname) "key" "OAUTH_ENCRYPTION_KEY") -}}
{{- end -}}
{{- $valkey := dict "address" $legacy.storage.valkey.url "tls" $legacy.storage.valkey.tlsEnabled -}}
{{- if $legacy.storage.valkey.existingSecret -}}
{{- $_ := set $valkey "password" (dict "secretKeyRef" (dict "name" $legacy.storage.valkey.existingSecret "key" ($legacy.storage.valkey.secretKeyPassword | default "valkey-password"))) -}}
{{- else if and $legacy.storage.valkey.password (eq (include "mcp-prometheus.rendersOAuthSecret" .) "true") -}}
{{- $_ := set $valkey "password" (dict "secretKeyRef" (dict "name" (printf "%s-oauth" $fullname) "key" "OAUTH_VALKEY_PASSWORD")) -}}
{{- end -}}
{{- $trustedIssuers := list -}}
{{- $idPAuthorizationServers := list -}}
{{- range $legacy.resourceServer.trustedIssuers -}}
{{- $trustedIssuers = append $trustedIssuers (omit . "idPAuthorizationServer") -}}
{{- if .idPAuthorizationServer -}}
{{- $idPAuthorizationServers = append $idPAuthorizationServers (pick . "issuer" "jwksURI" "allowedClaims" "subjectClaim" "allowPrivateIPJWKSHosts" "certificateAuthority") -}}
{{- end -}}
{{- end -}}
{{- $authorizationServer := dict
  "openIDProvider" $openIDProvider
  "dynamicClientRegistration" (dict "enabled" $legacy.allowPublicRegistration)
  "accessTokenFormat" $legacy.accessTokenFormat
  "clientIDMetadataDocuments" (dict "preRegistered" $legacy.clientIDMetadataDocuments.preRegistered)
  "storage" (dict "type" $legacy.storage.type "valkey" $valkey)
-}}
{{- with $fromEnv.issuer }}{{ $_ := set $authorizationServer "issuer" . }}{{ end -}}
{{- with $idPAuthorizationServers }}{{ $_ := set $authorizationServer "idPAuthorizationServers" . }}{{ end -}}
{{- $fromLegacy := dict "enabled" $legacy.enabled "authorizationServer" $authorizationServer -}}
{{- with $encryptionKey }}{{ $_ := set $fromLegacy "encryptionKey" . }}{{ end -}}
{{- with $trustedIssuers }}{{ $_ := set $fromLegacy "resourceServer" (dict "trustedIssuers" .) }}{{ end -}}
{{- $oauth := mergeOverwrite $defaults $fromLegacy (deepCopy (.Values.oauth | default dict)) -}}
{{- $_ := set .Values "oauth" $oauth -}}

{{- /* The server's own env: the deprecated settings without an oauth key, then app.env without the names read into oauth. */ -}}
{{- $env := list -}}
{{- if $oauth.enabled -}}
{{- with $legacy.trustedAudiences -}}
{{- $env = append $env (dict "name" "OAUTH_TRUSTED_AUDIENCES" "value" (join "," .)) -}}
{{- end -}}
{{- with $legacy.allowPrivateIPJWKSHosts -}}
{{- $env = append $env (dict "name" "OAUTH_ALLOW_PRIVATE_IP_JWKS_HOSTS" "value" (join "," .)) -}}
{{- end -}}
{{- if $legacy.allowPublicRegistration -}}
{{- $env = append $env (dict "name" "OAUTH_ALLOW_PUBLIC_CLIENT_REGISTRATION" "value" "true") -}}
{{- end -}}
{{- if and $legacy.storage.valkey.keyPrefix (eq $oauth.authorizationServer.storage.type "valkey") -}}
{{- $env = append $env (dict "name" "OAUTH_VALKEY_KEY_PREFIX" "value" $legacy.storage.valkey.keyPrefix) -}}
{{- end -}}
{{- with $legacy.redirectURL | default $fromEnv.redirectURL -}}
{{- $callback := printf "%s/oauth/callback" (trimSuffix "/" ($oauth.authorizationServer.issuer | default "")) -}}
{{- if ne . $callback -}}
{{- if eq ($oauth.authorizationServer.openIDProvider.type | default "dex") "google" -}}
{{- fail (printf "the redirect URL %q is not the issuer's %q: with the google provider the library renders the issuer's callback; set oauth.authorizationServer.issuer so they agree" . $callback) -}}
{{- end -}}
{{- $env = append $env (dict "name" "OAUTH_DEX_REDIRECT_URL" "value" .) -}}
{{- end -}}
{{- end -}}
{{- if not (empty $app.tenancy.static.groups) -}}
{{- $env = append $env (dict "name" "TENANCY_STATIC_GROUP_MAP" "value" (toJson $app.tenancy.static.groups)) -}}
{{- end -}}
{{- end -}}
{{- range $app.env -}}
{{- if not (and (hasKey . "value") (hasKey $consumed .name)) -}}
{{- $env = append $env . -}}
{{- end -}}
{{- end -}}

{{- /* observability.metrics: monitoring and app.server.metricsAddr, then observability. */ -}}
{{- $monitor := $.Values.monitoring.serviceMonitor -}}
{{- $legacyMonitor := dict "enabled" $monitor.enabled "labels" ($monitor.labels | default dict) -}}
{{- $metrics := dict "enabled" $.Values.monitoring.enabled "port" (regexFind "[0-9]+$" $app.server.metricsAddr | int) "serviceMonitor" $legacyMonitor -}}
{{- $observability := deepCopy ($.Values.observability | default dict) -}}
{{- $_ = set $observability "metrics" (mergeOverwrite $metrics (dig "metrics" dict $observability)) -}}
{{- $_ = set .Values "observability" $observability -}}
{{- $metrics = include "helm-mcp-lib.metrics.values" . | fromJson -}}

{{- /* Probes: /healthz and /readyz are served on the metrics port only. */ -}}
{{- $probes := dict
  "livenessProbe" (dict "httpGet" (dict "path" "/healthz" "port" "metrics"))
  "readinessProbe" (dict "httpGet" (dict "path" "/readyz" "port" "metrics"))
  "startupProbe" (dict "httpGet" (dict "path" "/healthz" "port" "metrics"))
-}}
{{- range $name, $probe := $probes -}}
{{- if not $metrics.enabled -}}
{{- $probe = dict "tcpSocket" (dict "port" "http") -}}
{{- end -}}
{{- $set := get $.Values $name | default dict -}}
{{- if or (hasKey $set "httpGet") (hasKey $set "exec") (hasKey $set "tcpSocket") (hasKey $set "grpc") -}}
{{- $probe = dict -}}
{{- end -}}
{{- $_ := set $.Values $name (mergeOverwrite $probe (deepCopy $set)) -}}
{{- end -}}

{{- /* httpRoute: gatewayAPI.enabled and gatewayAPI.httpRoute, then httpRoute. */ -}}
{{- $legacyRoute := $.Values.gatewayAPI.httpRoute -}}
{{- $route := dict "enabled" $.Values.gatewayAPI.enabled "parentRefs" $legacyRoute.parentRefs "hostnames" $legacyRoute.hostnames "labels" $legacyRoute.labels "annotations" $legacyRoute.annotations -}}
{{- with $legacyRoute.rules -}}
{{- $rules := list -}}
{{- range . -}}
{{- $rules = append $rules (ternary . (mergeOverwrite (dict "matches" (list (dict "path" (dict "type" "PathPrefix" "value" "/")))) .) (hasKey . "matches")) -}}
{{- end -}}
{{- $_ := set $route "rules" $rules -}}
{{- end -}}
{{- $route = mergeOverwrite $route (deepCopy ($.Values.httpRoute | default dict)) -}}
{{- $_ = set .Values "httpRoute" $route -}}

{{- /* ciliumNetworkPolicy: mcp-prometheus's rules, then ciliumNetworkPolicy.ingress and egress. */ -}}
{{- $policy := deepCopy ($.Values.ciliumNetworkPolicy | default dict) -}}
{{- $clients := list
  (dict "matchLabels" (dict "io.kubernetes.pod.namespace" "agent-platform" "app.kubernetes.io/name" "muster"))
  (dict "matchLabels" (dict "io.kubernetes.pod.namespace" "kube-system" "app" "teleport-kube-agent"))
-}}
{{- if $route.enabled -}}
{{- $clients = append $clients (dict "matchLabels" (dict "io.kubernetes.pod.namespace" "envoy-gateway-system" "app.kubernetes.io/name" "envoy")) -}}
{{- end -}}
{{- $ingress := list (dict "fromEndpoints" $clients "toPorts" (list (dict "ports" (list (dict "port" "http" "protocol" "TCP"))))) -}}
{{- if $metrics.enabled -}}
{{- $metricsPort := list (dict "ports" (list (dict "port" "metrics" "protocol" "TCP"))) -}}
{{- $ingress = append $ingress (dict "fromEndpoints" (list (dict "matchLabels" (dict "io.kubernetes.pod.namespace" "kube-system" "app.kubernetes.io/instance" "alloy-metrics"))) "toPorts" $metricsPort) -}}
{{- $ingress = append $ingress (dict "fromEntities" (list "host" "remote-node") "toPorts" $metricsPort) -}}
{{- end -}}
{{- $egress := list (dict "toEntities" (list "cluster")) -}}
{{- if $oauth.enabled -}}
{{- $egress = append $egress (dict "toEntities" (list "world")) -}}
{{- end -}}
{{- $_ = set $policy "ingress" (concat $ingress ($policy.ingress | default list)) -}}
{{- $_ = set $policy "egress" (concat $egress ($policy.egress | default list)) -}}
{{- $_ = set .Values "ciliumNetworkPolicy" $policy -}}

{{- $_ = set .Values "__mcpPrometheus" (dict "env" $env) -}}
{{- end -}}
{{- end }}

{{/*
The deprecated keys this release still reads that the values set, one line
each, for NOTES.txt.
*/}}
{{- define "mcp-prometheus.deprecations" -}}
{{- if .Values.app.oauth.enabled }}
- app.oauth is deprecated: move its settings to oauth (docs/chart-values-migration.md).
{{- end }}
{{- if .Values.gatewayAPI.enabled }}
- gatewayAPI.enabled and gatewayAPI.httpRoute are deprecated: use httpRoute.
{{- end }}
{{- if .Values.ingress.enabled }}
- ingress is deprecated and removed in the next release: use httpRoute.
{{- end }}
{{- if ne (toString .Values.app.server.metricsAddr) ":9091" }}
- app.server.metricsAddr is deprecated: use observability.metrics.port.
{{- end }}
{{- end }}
