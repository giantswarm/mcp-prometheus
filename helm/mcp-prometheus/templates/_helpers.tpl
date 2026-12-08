{{/*
Expand the name of the chart.
*/}}
{{- define "mcp-prometheus.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Create a default fully qualified app name.
We truncate at 63 chars because some Kubernetes name fields are limited to this (by the DNS naming spec).
If release name contains chart name it will be used as a full name.
*/}}
{{- define "mcp-prometheus.fullname" -}}
{{- if .Values.fullnameOverride }}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- $name := default .Chart.Name .Values.nameOverride }}
{{- if contains $name .Release.Name }}
{{- .Release.Name | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" }}
{{- end }}
{{- end }}
{{- end }}

{{/*
Create chart name and version as used by the chart label. A label value is at
most 63 characters and begins and ends alphanumeric: the cut of a long version
(a branch build's <version>-dev.<branch>.<date>.<time>.<sha>, or the
<version>+<digest> helm-controller installs) can land on any run of ".", "_"
(from "+") and "-", so the whole run is trimmed.
*/}}
{{- define "mcp-prometheus.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimAll "-._" }}
{{- end }}

{{/*
Common labels including team annotation
*/}}
{{- define "mcp-prometheus.labels" -}}
helm.sh/chart: {{ include "mcp-prometheus.chart" . }}
{{ include "mcp-prometheus.selectorLabels" . }}
{{- if .Chart.AppVersion }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
application.giantswarm.io/team: {{ index .Chart.Annotations "io.giantswarm.application.team" | quote }}
{{- end }}

{{/*
Selector labels
*/}}
{{- define "mcp-prometheus.selectorLabels" -}}
app.kubernetes.io/name: {{ include "mcp-prometheus.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{/*
Create the name of the service account to use
*/}}
{{- define "mcp-prometheus.serviceAccountName" -}}
{{- if .Values.serviceAccount.create }}
{{- default (include "mcp-prometheus.fullname" .) .Values.serviceAccount.name }}
{{- else }}
{{- default "default" .Values.serviceAccount.name }}
{{- end }}
{{- end }}

{{/*
Create the image path
*/}}
{{- define "mcp-prometheus.image" -}}
{{- printf "%s/%s:%s" .Values.image.registry .Values.image.repository (.Values.image.tag | default .Chart.AppVersion) }}
{{- end }}

{{/*
OAuth identity provider (app.oauth.provider), defaulting to dex and rejecting
anything the binary does not implement so a typo fails at render time.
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
Data of the OAuth credentials Secret the chart renders (templates/oauth-secret.yaml):
the provider's client secret, the token encryption key and, when set, the
Valkey password. Its SHA-256 is the pod template's checksum/oauth-secret
annotation, so the server rolls when one of them changes.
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
Value of the pod template's checksum/oauth-secret annotation: the SHA-256 of
the chart-rendered Secret's data, or app.oauth.existingSecretChecksum verbatim
when the credentials come from an existing Secret the chart cannot read. Empty
while OAuth is off, or while nothing marks the existing Secret's revision.
*/}}
{{- define "mcp-prometheus.oauthSecretChecksum" -}}
{{- if .Values.app.oauth.enabled -}}
{{- if .Values.app.oauth.existingSecret -}}
{{- .Values.app.oauth.existingSecretChecksum -}}
{{- else -}}
{{- include "mcp-prometheus.oauthSecretData" . | sha256sum -}}
{{- end -}}
{{- end -}}
{{- end }}

{{/*
Pod template annotations: podAnnotations plus the OAuth credentials checksum.
Empty when there is nothing to annotate.
*/}}
{{- define "mcp-prometheus.podAnnotations" -}}
{{- $annotations := dict -}}
{{- range $key, $value := .Values.podAnnotations -}}
{{- $_ := set $annotations $key $value -}}
{{- end -}}
{{- with include "mcp-prometheus.oauthSecretChecksum" . -}}
{{- $_ := set $annotations "checksum/oauth-secret" . -}}
{{- end -}}
{{- with $annotations -}}
{{- toYaml . -}}
{{- end -}}
{{- end }}

{{/*
The directory the trusted issuers' CA certificates are mounted at.
*/}}
{{- define "mcp-prometheus.trustedIssuerCADir" -}}
/etc/ssl/certs/trusted-issuers
{{- end }}

{{/*
app.oauth.resourceServer.trustedIssuers as the JSON array OAUTH_TRUSTED_ISSUERS
holds: each entry's certificateAuthority becomes the caFile it is mounted at.
An ID-JAG issuer requires JWT access tokens.
*/}}
{{- define "mcp-prometheus.oauthTrustedIssuers" -}}
{{- $issuers := list -}}
{{- range $i, $entry := .Values.app.oauth.resourceServer.trustedIssuers -}}
{{- $issuer := omit $entry "certificateAuthority" -}}
{{- if $entry.certificateAuthority -}}
{{- $_ := set $issuer "caFile" (printf "%s/trusted-issuer-%d-ca.crt" (include "mcp-prometheus.trustedIssuerCADir" $) $i) -}}
{{- end -}}
{{- if and $entry.idPAuthorizationServer (ne $.Values.app.oauth.accessTokenFormat "jwt") -}}
{{- fail (printf "app.oauth.resourceServer.trustedIssuers[%d].idPAuthorizationServer requires app.oauth.accessTokenFormat jwt" $i) -}}
{{- end -}}
{{- $issuers = append $issuers $issuer -}}
{{- end -}}
{{- toJson $issuers -}}
{{- end }}

{{/*
The projected volume sources of the trusted issuers' CA certificates, as JSON.
*/}}
{{- define "mcp-prometheus.trustedIssuerCASources" -}}
{{- $sources := list -}}
{{- range $i, $entry := .Values.app.oauth.resourceServer.trustedIssuers -}}
{{- with $entry.certificateAuthority -}}
{{- $path := printf "trusted-issuer-%d-ca.crt" $i -}}
{{- if .secretKeyRef -}}
{{- $sources = append $sources (dict "secret" (dict "name" .secretKeyRef.name "items" (list (dict "key" (.secretKeyRef.key | default "ca.crt") "path" $path)))) -}}
{{- else -}}
{{- $sources = append $sources (dict "configMap" (dict "name" (required (printf "app.oauth.resourceServer.trustedIssuers[%d].certificateAuthority needs secretKeyRef or configMapKeyRef" $i) (dig "configMapKeyRef" "name" "" .)) "items" (list (dict "key" (dig "configMapKeyRef" "key" "" . | default "ca.crt") "path" $path)))) -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- toJson $sources -}}
{{- end }}
