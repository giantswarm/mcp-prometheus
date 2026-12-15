{{/*
Names and selector labels are helm-mcp-lib's. mcp-prometheus.labels, for the
objects the chart renders itself, writes out the same labels as
helm-mcp-lib.labels; app-build-suite's C0001 check looks for the team label
line in this file.
*/}}
{{- define "mcp-prometheus.name" -}}
{{- include "helm-mcp-lib.name" . -}}
{{- end }}

{{- define "mcp-prometheus.fullname" -}}
{{- include "helm-mcp-lib.fullname" . -}}
{{- end }}

{{- define "mcp-prometheus.labels" -}}
{{ include "helm-mcp-lib.selectorLabels" . }}
{{- with .Chart.AppVersion }}
app.kubernetes.io/version: {{ . | quote }}
{{- end }}
app.kubernetes.io/managed-by: {{ .Release.Service | quote }}
helm.sh/chart: {{ include "helm-mcp-lib.chart" . | quote }}
application.giantswarm.io/team: {{ index .Chart.Annotations "io.giantswarm.application.team" | quote }}
{{- end }}

{{- define "mcp-prometheus.selectorLabels" -}}
{{- include "helm-mcp-lib.selectorLabels" . -}}
{{- end }}

{{- define "mcp-prometheus.serviceAccountName" -}}
{{- include "helm-mcp-lib.serviceAccountName" . -}}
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
Dex client secret and the token encryption key.
*/}}
{{- define "mcp-prometheus.oauthSecretData" -}}
OAUTH_DEX_CLIENT_SECRET: {{ .Values.app.oauth.dexClientSecret | b64enc | quote }}
OAUTH_ENCRYPTION_KEY: {{ .Values.app.oauth.encryptionKey | b64enc | quote }}
{{- end }}

{{/*
The app.env variable names this chart reads into oauth.*, by the oauth key
they set: the deprecated names and their OAUTH_* replacements, so a value set
under either name is rendered once, by the library.
*/}}
{{- define "mcp-prometheus.appEnvOAuthNames" -}}
issuer: [OAUTH_ISSUER, MCP_OAUTH_ISSUER]
dexIssuer: [OAUTH_DEX_ISSUER_URL, DEX_ISSUER_URL]
dexClientID: [OAUTH_DEX_CLIENT_ID, DEX_CLIENT_ID]
redirectURL: [OAUTH_DEX_REDIRECT_URL, OAUTH_REDIRECT_URL, DEX_REDIRECT_URL]
{{- end }}

{{/*
The values the chart renders with, as the library reads them, resolved once
per render into .Values: oauth, observability, the probes, httpRoute and
ciliumNetworkPolicy, each set key over the value derived from the deprecated
keys over mcp-prometheus's defaults. The server's own env is kept under
.Values.__mcpPrometheus.env, and the deprecated app.env names read into oauth
under .Values.__mcpPrometheus.deprecatedEnv. Every template that reads one of
these calls this first.
*/}}
{{- define "mcp-prometheus.resolveValues" -}}
{{- if not (hasKey .Values "__mcpPrometheus") -}}
{{- $app := .Values.app -}}
{{- $deprecated := $app.oauth -}}
{{- $fullname := include "mcp-prometheus.fullname" . -}}

{{- /* Literal app.env values by name; valueFrom entries are passed on as they are. */ -}}
{{- $literal := dict -}}
{{- range $app.env -}}
{{- if hasKey . "value" }}{{ $_ := set $literal .name (toString .value) }}{{ end -}}
{{- end -}}
{{- $names := include "mcp-prometheus.appEnvOAuthNames" . | fromYaml -}}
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
  "authorizationServer" (dict "storage" (dict "valkey" (dict "tls" false)))
-}}
{{- $openIDProvider := dict "type" "dex" "client" dict -}}
{{- with $fromEnv.dexIssuer }}{{ $_ := set $openIDProvider "issuer" . }}{{ end -}}
{{- with $fromEnv.dexClientID }}{{ $_ := set $openIDProvider.client "id" . }}{{ end -}}
{{- with $deprecated.dexCASecret.name -}}
{{- $_ := set $openIDProvider "certificateAuthority" (dict "secretKeyRef" (dict "name" . "key" ($deprecated.dexCASecret.key | default "ca.crt"))) -}}
{{- end -}}
{{- $encryptionKey := dict -}}
{{- if $deprecated.existingSecret -}}
{{- $_ := set $openIDProvider.client "secretKeyRef" (dict "name" $deprecated.existingSecret "key" "DEX_CLIENT_SECRET") -}}
{{- $encryptionKey = dict "secretKeyRef" (dict "name" $deprecated.existingSecret "key" "MCP_OAUTH_ENCRYPTION_KEY") -}}
{{- else if eq (include "mcp-prometheus.rendersOAuthSecret" .) "true" -}}
{{- $_ := set $openIDProvider.client "secretKeyRef" (dict "name" (printf "%s-oauth" $fullname) "key" "OAUTH_DEX_CLIENT_SECRET") -}}
{{- $encryptionKey = dict "secretKeyRef" (dict "name" (printf "%s-oauth" $fullname) "key" "OAUTH_ENCRYPTION_KEY") -}}
{{- end -}}
{{- $valkey := dict "address" $deprecated.storage.valkey.url "tls" $deprecated.storage.valkey.tlsEnabled -}}
{{- if $deprecated.enabled }}{{ with $deprecated.storage.valkey.keyPrefix }}{{ $_ := set $valkey "keyPrefix" . }}{{ end }}{{ end -}}
{{- with $deprecated.storage.valkey.existingSecret -}}
{{- $_ := set $valkey "password" (dict "secretKeyRef" (dict "name" . "key" ($deprecated.storage.valkey.secretKeyPassword | default "valkey-password"))) -}}
{{- end -}}
{{- $authorizationServer := dict
  "openIDProvider" $openIDProvider
  "storage" (dict "type" $deprecated.storage.type "valkey" $valkey)
-}}
{{- with $fromEnv.issuer }}{{ $_ := set $authorizationServer "issuer" . }}{{ end -}}
{{- $fromDeprecated := dict "enabled" $deprecated.enabled "authorizationServer" $authorizationServer -}}
{{- with $encryptionKey }}{{ $_ := set $fromDeprecated "encryptionKey" . }}{{ end -}}
{{- $set := deepCopy (.Values.oauth | default dict) -}}
{{- $oauth := mergeOverwrite $defaults $fromDeprecated (deepCopy $set) -}}

{{- /* app.oauth.trustedAudiences: the OpenID Provider listed as a trusted issuer of the ID tokens issued to those clients, with resource access tokens not required, where oauth.resourceServer sets neither. Dex serves its keys at <issuer>/keys and signs ID tokens with no typ or JWT. */ -}}
{{- $setResourceServer := dig "resourceServer" dict $set -}}
{{- if and $deprecated.enabled $deprecated.trustedAudiences (not (hasKey $setResourceServer "trustedIssuers")) -}}
{{- $providerIssuer := required "app.oauth.trustedAudiences needs the OpenID Provider's issuer: oauth.authorizationServer.openIDProvider.issuer, or DEX_ISSUER_URL in app.env" (dig "authorizationServer" "openIDProvider" "issuer" "" $oauth) -}}
{{- $entry := dict
  "issuer" $providerIssuer
  "jwksURI" (printf "%s/keys" (trimSuffix "/" $providerIssuer))
  "audiences" $deprecated.trustedAudiences
  "openIDProvider" true
  "acceptedTypHeaders" (list "" "JWT")
  "allowPrivateIPJWKSHosts" (list (urlParse $providerIssuer).hostname)
-}}
{{- with dig "authorizationServer" "openIDProvider" "certificateAuthority" "secretKeyRef" dict $oauth -}}
{{- if .name }}{{ $_ := set $entry "certificateAuthority" (dict "secretKeyRef" (dict "name" .name "key" (.key | default "ca.crt"))) }}{{ end -}}
{{- end -}}
{{- $resourceServer := $oauth.resourceServer | default dict -}}
{{- $_ := set $resourceServer "trustedIssuers" (list $entry) -}}
{{- if not (hasKey $setResourceServer "requireResourceAccessTokens") }}{{ $_ := set $resourceServer "requireResourceAccessTokens" false }}{{ end -}}
{{- $_ := set $oauth "resourceServer" $resourceServer -}}
{{- end -}}
{{- $_ := set .Values "oauth" $oauth -}}

{{- /* The server's own env: the deprecated settings without an oauth key, then app.env without the names read into oauth. */ -}}
{{- $env := list -}}
{{- if $oauth.enabled -}}
{{- with $deprecated.redirectURL | default $fromEnv.redirectURL -}}
{{- if ne . (printf "%s/oauth/callback" (trimSuffix "/" ($oauth.authorizationServer.issuer | default ""))) -}}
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

{{- /* observability.metrics: monitoring over the port of mcp-prometheus's --metrics-addr, then observability. */ -}}
{{- $monitor := $.Values.monitoring.serviceMonitor -}}
{{- $deprecatedMonitor := dict "enabled" $monitor.enabled "labels" ($monitor.labels | default dict) -}}
{{- $metrics := dict "enabled" $.Values.monitoring.enabled "port" 9091 "serviceMonitor" $deprecatedMonitor -}}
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

{{- /* httpRoute: gatewayAPI.enabled, parentRefs and hostnames, then httpRoute. */ -}}
{{- $deprecatedRoute := $.Values.gatewayAPI.httpRoute -}}
{{- $route := dict "enabled" $.Values.gatewayAPI.enabled "parentRefs" $deprecatedRoute.parentRefs "hostnames" $deprecatedRoute.hostnames -}}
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
{{- $ingress = append $ingress (dict "fromEntities" (list "host") "toPorts" $metricsPort) -}}
{{- end -}}
{{- $egress := list (dict "toEntities" (list "cluster")) -}}
{{- if $oauth.enabled -}}
{{- $egress = append $egress (dict "toEntities" (list "world")) -}}
{{- end -}}
{{- $_ = set $policy "ingress" (concat $ingress ($policy.ingress | default list)) -}}
{{- $_ = set $policy "egress" (concat $egress ($policy.egress | default list)) -}}
{{- $_ = set .Values "ciliumNetworkPolicy" $policy -}}

{{- $_ = set .Values "__mcpPrometheus" (dict "env" $env "deprecatedEnv" (keys $consumed | sortAlpha)) -}}
{{- end -}}
{{- end }}

{{/*
The deprecated keys this release still reads that the values set, one line
each, for NOTES.txt.
*/}}
{{- define "mcp-prometheus.deprecations" -}}
{{- include "mcp-prometheus.resolveValues" . -}}
{{- if .Values.app.oauth.enabled }}
- app.oauth: use oauth.
{{- end }}
{{- with .Values.__mcpPrometheus.deprecatedEnv }}
- app.env {{ join ", " . }}: use oauth.authorizationServer.issuer and oauth.authorizationServer.openIDProvider.
{{- end }}
{{- if .Values.app.env }}
- app.env: use extraEnv.
{{- end }}
{{- if .Values.gatewayAPI.enabled }}
- gatewayAPI.enabled and gatewayAPI.httpRoute: use httpRoute.
{{- end }}
{{- if .Values.gatewayAPI.backendTrafficPolicy.enabled }}
- gatewayAPI.backendTrafficPolicy: no effect, the route's rule carries the request timeout.
{{- end }}
{{- if or (not .Values.monitoring.enabled) .Values.monitoring.serviceMonitor.enabled .Values.monitoring.serviceMonitor.labels }}
- monitoring: use observability.metrics.
{{- end }}
{{- end }}
