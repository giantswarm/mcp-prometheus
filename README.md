# MCP Prometheus

OAuth client registration: CIMD is enabled by default. DCR is deprecated by MCP
2026-07-28 and remains a compatibility fallback. See
[registration, consent, egress and TLS configuration](docs/oauth-client-registration.md).


An [MCP (Model Context Protocol)][mcp] server for Prometheus and Mimir, written in Go.
Deployed in-cluster at Giant Swarm to give AI assistants authenticated, multi-tenant access to metrics infrastructure.

[mcp]: https://modelcontextprotocol.io

## What it does

MCP Prometheus exposes 18 read-only MCP tools that wrap the Prometheus HTTP API:
instant and range PromQL queries, metric/label/series discovery, target and runtime information, TSDB stats, alerting rules, and exemplars.

When deployed with OAuth enabled it acts as a full **OAuth 2.1 Authorization Server** (backed by Dex/OIDC or Google),
so MCP clients authenticate with the server before any tool call.
The server then resolves the authenticated user's Mimir tenant IDs and enforces them on every query.

---

## Contents

- [Architecture](#architecture)
- [Installation](#installation)
- [Configuration reference](#configuration-reference)
- [Transport modes](#transport-modes)
- [OAuth 2.1 authentication](#oauth-21-authentication)
  - [Full OAuth flow](#full-oauth-flow)
  - [SSO token forwarding (deprecated)](#sso-token-forwarding-deprecated)
  - [Access tokens from ID-JAGs (trustedIssuers)](#access-tokens-from-id-jags-trustedissuers)
- [Multi-tenancy](#multi-tenancy)
  - [GrafanaOrganization mode (default)](#grafanaorganization-mode-default)
  - [Static mode](#static-mode)
- [Available tools](#available-tools)
- [Kubernetes deployment (Helm)](#kubernetes-deployment-helm)
- [Development](#development)

---

## Architecture

```
MCP Client (Claude, muster, …)
        │  OAuth 2.1 + MCP over HTTP
        ▼
┌──────────────────────────────────┐
│         mcp-prometheus           │
│                                  │
│  ┌────────────┐  ┌─────────────┐ │
│  │ OAuth 2.1  │  │  MCP Tools  │ │
│  │ server     │  │  (PromQL,   │ │
│  │ (mcp-oauth)│  │   labels, …)│ │
│  └─────┬──────┘  └──────┬──────┘ │
│        │                │        │
│  ┌─────▼──────┐  ┌──────▼──────┐ │
│  │ Dex OIDC   │  │  Tenancy    │ │
│  │ provider   │  │  resolver   │ │
│  └────────────┘  └──────┬──────┘ │
└─────────────────────────┼────────┘
                          │
          ┌───────────────┴──────────────┐
          │                              │
   ┌──────▼───────┐              ┌───────▼──────┐
   │ GrafanaOrg   │              │  Prometheus  │
   │ CRDs (k8s)   │              │  / Mimir     │
   └──────────────┘              └──────────────┘
```

The server listens on two ports:
- **`:8080`** — MCP + OAuth endpoints (served to clients), and the probes `/healthz` and `/readyz`
- **`:9091`** — `/metrics` in the Helm chart (internal only)

---

## Installation

### Pre-built binaries

Download the latest release from the [releases page](https://github.com/giantswarm/mcp-prometheus/releases).

### From source

```bash
git clone https://github.com/giantswarm/mcp-prometheus.git
cd mcp-prometheus
go build -o mcp-prometheus ./...
```

### Kubernetes (Helm)

See [Kubernetes deployment (Helm)](#kubernetes-deployment-helm).

---

## Configuration reference

All configuration is via environment variables.

### Prometheus connection

| Variable | Default | Description |
|---|---|---|
| `PROMETHEUS_URL` | — | Prometheus/Mimir base URL |
| `MCP_ALLOW_BACKEND_URL_OVERRIDES` | `true` | Allow per-call backend destinations; alternate destinations receive no configured credentials or default tenant |
| `PROMETHEUS_USERNAME` | — | Basic auth username |
| `PROMETHEUS_PASSWORD` | — | Basic auth password |
| `PROMETHEUS_TOKEN` | — | Bearer token |
| `PROMETHEUS_ORGID` | — | Default Mimir org/tenant ID |
| `PROMETHEUS_TLS_SKIP_VERIFY` | `false` | Skip TLS verification (dev only) |
| `PROMETHEUS_TLS_CA_CERT` | — | Path to PEM CA certificate |
| `ALERTMANAGER_URL` | — | Alertmanager base URL for `get_alertmanager_alerts` (Mimir: `http://mimir-gateway.mimir/alertmanager`); uses the authentication, TLS and org ID settings above |

### OAuth 2.1

[mcp-oauth][mcp-oauth]'s `oauthconfig` reads the OAuth settings, so every
`OAUTH_*` variable it documents applies. Secrets can also be read from a file named by the
variable plus `_FILE`. The ones mcp-prometheus uses:

| Variable | Default | Description |
|---|---|---|
| `OAUTH_ISSUER` | **required** | Public base URL of this server (e.g. `https://mcp.example.com`) |
| `OAUTH_ALLOW_INSECURE_HTTP` | `false` | Accept an `http://` issuer other than a loopback address (dev only); without it such an issuer fails startup |
| `OAUTH_ENCRYPTION_KEY` | — | 32-byte AES-256-GCM key for token encryption, base64 (`openssl rand -base64 32`) or hex (`openssl rand -hex 32`) |
| `OAUTH_PROVIDER` | `dex` | Identity provider: `dex` or `google` (see the provider tables below) |
| `OAUTH_ALLOW_PUBLIC_CLIENT_REGISTRATION` | `false` | Allow unauthenticated dynamic client registration (dev/MCP Inspector only) |
| `OAUTH_ALLOW_PRIVATE_IP_JWKS_HOSTS` | — | Comma-separated hosts, other than the issuer's own, whose JWKS may resolve to a private address (see [below](#private-address-jwks-fetching)) |
| `OAUTH_TRUSTED_AUDIENCES` | — | Comma-separated client IDs trusted for SSO token forwarding |
| `OAUTH_TRUSTED_ISSUERS` | — | JSON array of issuers whose JWTs are accepted (see [Access tokens from ID-JAGs](docs/id-jag.md)) |
| `OAUTH_ACCESS_TOKEN_FORMAT` | `opaque` | `opaque` or `jwt`; exchanging ID-JAGs for access tokens requires `jwt` |
| `OAUTH_ENABLE_CLIENT_ID_METADATA_DOCUMENTS` | `true` | Accept clients identified by the URL of their Client ID Metadata Document |
| `OAUTH_PRE_REGISTERED_CLIENT_ID_METADATA_DOCUMENTS` | — | JSON array of Client ID Metadata Documents used as configured instead of fetched |
| `OAUTH_STORAGE_BACKEND` | `memory` | Token storage: `memory` or `valkey` |
| `OAUTH_VALKEY_ADDR` | — | Valkey address, `host:port` (required when `OAUTH_STORAGE_BACKEND=valkey`) |
| `OAUTH_VALKEY_PASSWORD` | — | Valkey auth password |
| `OAUTH_VALKEY_TLS` | `false` | Enable TLS for Valkey |
| `OAUTH_VALKEY_KEY_PREFIX` | `mcp:` | Key namespace prefix |
| `MCP_OAUTH_ALLOW_PRIVATE_IP_JWKS` | `false` | Deprecated, no effect (see [below](#private-address-jwks-fetching)); logs a warning when `true` |

### Dex OIDC provider (`OAUTH_PROVIDER=dex`)

| Variable | Default | Description |
|---|---|---|
| `OAUTH_DEX_ISSUER_URL` | **required** | Dex issuer URL (e.g. `https://dex.mc.example.io`) |
| `OAUTH_DEX_CLIENT_ID` | **required** | OAuth client ID registered in Dex |
| `OAUTH_DEX_CLIENT_SECRET` | **required** | OAuth client secret |
| `OAUTH_DEX_REDIRECT_URL` | `OAUTH_ISSUER` + `/oauth/callback` | Callback URL registered in Dex |
| `OAUTH_DEX_CA_FILE` | — | PEM CA file verifying TLS for Dex and JWKS endpoints (private-CA installations). Added on top of the system trust store |

### Google provider (`OAUTH_PROVIDER=google`)

| Variable | Default | Description |
|---|---|---|
| `OAUTH_GOOGLE_CLIENT_ID` | **required** | OAuth client ID of the Google Cloud OAuth client (`….apps.googleusercontent.com`) |
| `OAUTH_GOOGLE_CLIENT_SECRET` | **required** | OAuth client secret of that client |
| `OAUTH_GOOGLE_REDIRECT_URL` | **required** | Callback URL registered at Google (e.g. `https://mcp.example.com/oauth/callback`) |

Google's discovery, token and JWKS endpoints are public, so `OAUTH_DEX_CA_FILE` does not
apply (it is ignored with a warning).
Google ID tokens carry no `groups` claim: pair this provider with
[tenancy mode `none`](#none-mode-single-tenant-prometheus) or a static all-users tenant list.

### Deprecated OAuth variable names

Earlier releases read the names below. They are still read, and each one in use logs a
deprecation warning naming its replacement. When a replacement is also set, directly or through
its `_FILE` variant, the replacement wins and the warning says the deprecated name is ignored.

| Deprecated | Replacement |
|---|---|
| `MCP_OAUTH_ISSUER` | `OAUTH_ISSUER` |
| `MCP_OAUTH_ENCRYPTION_KEY` | `OAUTH_ENCRYPTION_KEY` |
| `MCP_OAUTH_PROVIDER` | `OAUTH_PROVIDER` |
| `MCP_OAUTH_ALLOW_PUBLIC_REGISTRATION` | `OAUTH_ALLOW_PUBLIC_CLIENT_REGISTRATION` |
| `MCP_OAUTH_ALLOW_PRIVATE_IP_JWKS_HOSTS` | `OAUTH_ALLOW_PRIVATE_IP_JWKS_HOSTS` |
| `OAUTH_REDIRECT_URL` | `OAUTH_DEX_REDIRECT_URL` or `OAUTH_GOOGLE_REDIRECT_URL` |
| `DEX_REDIRECT_URL` | `OAUTH_DEX_REDIRECT_URL` or `OAUTH_GOOGLE_REDIRECT_URL`; ignored while either replacement or `OAUTH_REDIRECT_URL` is set |
| `OAUTH_STORAGE` | `OAUTH_STORAGE_BACKEND` |
| `VALKEY_URL` | `OAUTH_VALKEY_ADDR` |
| `VALKEY_PASSWORD` | `OAUTH_VALKEY_PASSWORD` |
| `VALKEY_TLS_ENABLED` | `OAUTH_VALKEY_TLS` |
| `VALKEY_KEY_PREFIX` | `OAUTH_VALKEY_KEY_PREFIX` |
| `DEX_ISSUER_URL` | `OAUTH_DEX_ISSUER_URL` |
| `DEX_CLIENT_ID` | `OAUTH_DEX_CLIENT_ID` |
| `DEX_CLIENT_SECRET` | `OAUTH_DEX_CLIENT_SECRET` |
| `DEX_CA_FILE` | `OAUTH_DEX_CA_FILE` |
| `GOOGLE_CLIENT_ID` | `OAUTH_GOOGLE_CLIENT_ID` |
| `GOOGLE_CLIENT_SECRET` | `OAUTH_GOOGLE_CLIENT_SECRET` |

### Tenancy

| Variable | Default | Description |
|---|---|---|
| `TENANCY_STATIC_GROUP_MAP` | — | JSON map of Dex group → list of Mimir tenant IDs (static mode) |

Tenancy mode is a flag: `--tenancy-mode grafana-organization|static|none` (see [Multi-tenancy](#multi-tenancy)).

### Observability

| Variable | Default | Description |
|---|---|---|
| `OTEL_EXPORTER_OTLP_ENDPOINT` | — | OTLP endpoint for traces, and for metrics unless `OTEL_METRICS_EXPORTER` says otherwise (nothing is exported if unset) |
| `OTEL_EXPORTER_OTLP_PROTOCOL` | `http/protobuf` | `http/protobuf` or `grpc` |
| `OTEL_SERVICE_NAME` | `mcp-prometheus` | Service name in traces and metrics |
| `OTEL_METRICS_EXPORTER` | — | `prometheus` serves `/metrics`; the Helm chart sets it |
| `OTEL_EXPORTER_PROMETHEUS_HOST`, `OTEL_EXPORTER_PROMETHEUS_PORT` | `localhost`, `9464` | Address of `/metrics` |

Tool calls are counted and timed in `mcp.server.operation.duration`
(`mcp_server_operation_duration_seconds` in Prometheus), the metric of the
[OpenTelemetry MCP conventions][otel-mcp], with the tool in `gen_ai_tool_name` and a failure in
`error_type`. It replaces `mcp_prometheus_tool_calls_total` and
`mcp_prometheus_tool_call_duration_seconds`. Each call is also logged as `tool_call` with the
tool, the outcome and the caller's issuer and subject, without its arguments.

A trace continues the `traceparent` in the MCP request's `_meta`, or the one in the HTTP header.

---

## Transport modes

Start the server with `serve --transport <mode>`:

| Mode | Flag | Use case |
|---|---|---|
| `stdio` | `--transport stdio` | Local desktop clients (Claude Desktop, MCP Inspector) |
| `streamable-http` | `--transport streamable-http` | Production in-cluster (the Helm chart's default) |
| `sse` | `--transport sse` | Deprecated, removed in the next release: use `streamable-http` |

OAuth requires `streamable-http` or `sse`. Serving HTTP without OAuth on an address other than
loopback logs a warning, and the next release refuses it.

The Streamable HTTP endpoint is stateless: it issues no session ID, any replica answers any
request, and GET is answered with 405. It serves MCP revision 2026-07-28 and the earlier
Streamable HTTP revisions. A request body is limited to 1 MiB and a tool call to 2 minutes.

A request with a foreign `Origin` header is refused. `MCP_ALLOWED_ORIGINS` lists further browser
origins to trust, and `MCP_ALLOWED_HOSTS` the `Host` values a proxy forwards to a loopback
listener, both comma-separated.

```bash
# Local stdio (no OAuth)
./mcp-prometheus serve

# In-cluster HTTP with OAuth
./mcp-prometheus serve --transport streamable-http --http-addr :8080 --enable-oauth
```

---

## OAuth 2.1 authentication

MCP Prometheus implements OAuth 2.1 ([RFC 9700][rfc9700]) using [mcp-oauth][mcp-oauth] with the platform's
identity provider upstream: [Dex][dex] (default) or Google, selected with `OAUTH_PROVIDER`.
The flow, endpoints and token handling are identical for both; only the upstream login and the
provider-specific environment variables differ.

[rfc9700]: https://datatracker.ietf.org/doc/html/rfc9700
[mcp-oauth]: https://github.com/giantswarm/mcp-oauth
[otel-mcp]: https://github.com/open-telemetry/semantic-conventions-genai/tree/main/docs/mcp
[dex]: https://dexidp.io

### Endpoints

| Path | Method | Purpose |
|---|---|---|
| `/.well-known/oauth-authorization-server` | GET | OAuth server metadata (RFC 8414) |
| `/.well-known/protected-resources` | GET | Protected resource metadata |
| `/oauth/authorize` | GET | Authorization endpoint (redirects to the identity provider) |
| `/oauth/callback` | GET | Identity provider callback (`OAUTH_DEX_REDIRECT_URL` or `OAUTH_GOOGLE_REDIRECT_URL`) |
| `/oauth/token` | POST | Token exchange |
| `/oauth/register` | POST | Dynamic client registration (RFC 7591) |
| `/oauth/revoke` | POST | Token revocation |

### Full OAuth flow

```
MCP Client                mcp-prometheus              Dex OIDC
    │                           │                        │
    │  1. GET /.well-known/…    │                        │
    │──────────────────────────>│                        │
    │  server metadata          │                        │
    │<──────────────────────────│                        │
    │                           │                        │
    │  2. POST /oauth/register  │                        │
    │──────────────────────────>│                        │
    │  client_id + secret       │                        │
    │<──────────────────────────│                        │
    │                           │                        │
    │  3. GET /oauth/authorize  │                        │
    │──────────────────────────>│                        │
    │                           │  4. redirect to Dex    │
    │                           │───────────────────────>│
    │<──────────────────────────────────────────────────│
    │  browser: Dex login UI    │                        │
    │  (user authenticates)     │                        │
    │                           │                        │
    │                           │  5. callback + code    │
    │                           │<───────────────────────│
    │                           │                        │
    │  6. POST /oauth/token     │                        │
    │──────────────────────────>│                        │
    │  access_token + refresh   │                        │
    │<──────────────────────────│                        │
    │                           │                        │
    │  7. MCP tool call         │                        │
    │  Authorization: Bearer …  │                        │
    │──────────────────────────>│                        │
    │                           │  8. validate token     │
    │                           │  resolve tenants       │
    │                           │  forward to Mimir      │
```

The access token is a short-lived JWT signed by mcp-prometheus and validated on every request.
Refresh token rotation is enabled — every refresh issues a new refresh token.

### Token storage

- **`memory`** (default): in-process, lost on restart. Suitable for single-replica deployments and development.
- **`valkey`**: production-grade Redis/Valkey backend. Required for multi-replica deployments.

### Private-address JWKS fetching

The Dex client (OIDC discovery, token and userinfo calls) reaches a Dex whose hostname
resolves to a private IP (RFC-1918 range) without any setting, and it follows `HTTP_PROXY`,
`HTTPS_PROXY` and `NO_PROXY`. On a proxied installation, list the Dex host in `NO_PROXY` when
Dex must be reached directly.

The JWKS fetch that validates forwarded ID tokens (`OAUTH_TRUSTED_AUDIENCES`, e.g. from muster)
keeps its SSRF protection, except that the configured Dex issuer host may resolve to a private
address. The JWKS URL comes from the configured Dex issuer, never from the token. TLS
verification is still enforced.

When the issuer's discovery document puts `jwks_uri` on another host that resolves to an
RFC 1918 or RFC 4193 address, list that host in `OAUTH_ALLOW_PRIVATE_IP_JWKS_HOSTS`
(comma-separated; Helm: the issuer entry's `allowPrivateIPJWKSHosts`, or `extraEnv`). Entries are exact hostnames,
without port. The issuer host needs no entry. Loopback and link-local addresses stay refused
for a listed host.

`MCP_OAUTH_ALLOW_PRIVATE_IP_JWKS` is deprecated and has no effect; setting it to `true` logs a
warning. The chart no longer renders it from `app.oauth.allowPrivateIPJWKS`. Use
`OAUTH_ALLOW_PRIVATE_IP_JWKS_HOSTS` for a JWKS host other than the issuer's.

See [migration instructions](docs/private-jwks-migration.md) for obsolete private-URL settings.

### Private CA (OAUTH_DEX_CA_FILE)

When Dex is served with a certificate from a private/internal CA (e.g. private management
clusters), TLS verification fails with `x509: certificate signed by unknown authority`.
Point `OAUTH_DEX_CA_FILE` at a PEM CA file to add that CA on top of the system trust store.
The pool verifies the Dex provider connection (OIDC discovery, code flow, userinfo)
and the forwarded-ID-token JWKS endpoint.

```bash
OAUTH_DEX_CA_FILE=/etc/ssl/certs/dex-ca/ca.crt
```

In Helm, reference a Secret holding the CA certificate:

```yaml
oauth:
  authorizationServer:
    openIDProvider:
      certificateAuthority:
        secretKeyRef:
          name: mcp-prometheus-dex-ca
          key: ca.crt
```

### SSO token forwarding (deprecated)

When users connect through an upstream MCP aggregator (e.g. [muster][muster]) that has already authenticated them,
the aggregator can forward the user's ID token from the platform IdP directly instead of starting a new OAuth flow.
The MCP authorization specification forbids both accepting a token not issued for this server and passing a
token on, and mcp-oauth 2.0 removes this mode: an aggregator gets an access token for this server instead,
for example by exchanging an ID-JAG ([Access tokens from ID-JAGs](#access-tokens-from-id-jags-trustedissuers)).

[muster]: https://github.com/giantswarm/muster

Configure `OAUTH_TRUSTED_AUDIENCES` with a comma-separated list of the aggregator's OAuth client IDs:

```bash
OAUTH_TRUSTED_AUDIENCES=muster-client,my-aggregator
```

In Helm, list the OpenID Provider in `oauth.resourceServer.trustedIssuers` with the aggregator's client IDs
as `audiences`, and set `requireResourceAccessTokens` to false. An ID token's `aud` is the client ID it was
issued to, and Dex keeps the requesting client in `aud`, so muster is listed by its own client ID:

```yaml
oauth:
  resourceServer:
    requireResourceAccessTokens: false
    trustedIssuers:
      - issuer: https://dex.mc.example.io
        jwksURI: https://dex.mc.example.io/keys
        audiences: [muster-client]
        openIDProvider: true
        acceptedTypHeaders: ["", "JWT"]
        allowPrivateIPJWKSHosts: [dex.mc.example.io]
```

mcp-prometheus will:
1. Detect that the incoming token's audience matches a trusted client ID
2. Verify the token signature against the provider's JWKS endpoint (Dex or Google)
3. Accept the token and proceed with tenant resolution

Tokens **must** still originate from the configured provider's issuer. With the Google
provider, list the platform's Google OAuth client ID (the one muster logs users in with) here.

### Access tokens from ID-JAGs (trustedIssuers)

A client such as muster can get an access token for this server without forwarding the
user's token: it exchanges an Identity Assertion JWT Authorization Grant (ID-JAG) from the
enterprise IdP for an access token at this server's token endpoint. See
[Access tokens from ID-JAGs](docs/id-jag.md).

---

## Multi-tenancy

When OAuth is enabled, every tool call is scoped to the authenticated user's allowed Mimir tenant IDs.
The user can pass an explicit `org_id` parameter; the server validates it against their allowed tenants.
If no `org_id` is given, the query tools inject all allowed tenants as a Mimir pipe-separated
multi-tenant selector, which the querier federates.

Mimir's ruler and Alertmanager serve one tenant per request, so `get_alerts`, `get_rules` and
`get_alertmanager_alerts` address only the tenants of type `alerting` (a tenant of type `data` only
has neither rules nor an Alertmanager and never joins). `get_alertmanager_alerts` reads every alerting
tenant and merges the alerts, each marked with its `tenant`; `org_id`, pipe-separated for several,
narrows the read. `get_alerts` and `get_rules` read a single alerting tenant by itself and, with
several, answer an error naming them until `org_id` picks one. In static mode every configured tenant
counts as alerting.

Three resolution modes are available, selected with `--tenancy-mode` (or `app.tenancy.mode` in Helm):
`grafana-organization` (default), `static`, and `none`.

### GrafanaOrganization mode (default)

**`--tenancy-mode grafana-organization`**

Reads `GrafanaOrganization` custom resources from the Kubernetes API.
Each CR declares which Dex groups have access (`spec.rbac`) and which Mimir tenants map to it
(`spec.tenants`), each with the `types` it carries: `data` (the default) and `alerting`.

```yaml
apiVersion: observability.giantswarm.io/v1alpha2
kind: GrafanaOrganization
metadata:
  name: team-platform
spec:
  rbac:
    admins:
      - github-org:team-platform   # Dex group from LDAP/GitHub
  tenants:
    - name: prod_eu_west
      types: [data, alerting]
    - name: prod_us_east           # data only
```

When a user authenticates:
1. The server reads the `groups` claim from their Dex token
2. It looks up all `GrafanaOrganization` CRs where any group in `spec.rbac` matches
3. It collects all tenants from `spec.tenants` across matching CRs, with their `types`
4. The list of CRs is cached for 60 seconds. While the Kubernetes API fails, the last list is used for up to 5 minutes; then requests are refused

The Helm chart creates a `ClusterRole` + `ClusterRoleBinding` granting `list` on `grafanaorganizations.observability.giantswarm.io` when this mode is active.

### Static mode

**`--tenancy-mode static`**

No Kubernetes API access required. Tenants are configured statically.

#### All-users: same tenants for everyone

```bash
# All authenticated users get these tenant IDs
--static-tenants=prod-eu,prod-us
```

Helm:
```yaml
app:
  tenancy:
    mode: static
    static:
      tenants: "prod-eu,prod-us"
```

#### Group mapping: per-group tenant assignment

When `TENANCY_STATIC_GROUP_MAP` is set (or `app.tenancy.static.groups` in Helm), tenant IDs are resolved per group:

```bash
TENANCY_STATIC_GROUP_MAP='{"team-ops":["prod-eu","prod-us"],"team-dev":["staging"]}'
```

Helm:
```yaml
app:
  tenancy:
    mode: static
    static:
      groups:
        team-ops:
          - prod-eu
          - prod-us
        team-dev:
          - staging
```

The user's allowed tenants are the union of all tenants from their Dex groups.

### None mode (single-tenant Prometheus)

**`--tenancy-mode none`**

For a plain, single-tenant Prometheus (no Mimir, no `X-Scope-OrgID`). OAuth still
authenticates every caller — unauthenticated requests are rejected, forwarded tokens are
validated and the identity is available for auditing — but no tenant is derived from the
identity and no tenant header is injected. An explicit `org_id` tool parameter or
`PROMETHEUS_ORGID` passes through verbatim. The chart creates no `ClusterRole` in this mode.

This is the mode to use with the Google provider (Google tokens have no `groups` claim)
and whenever mcp-prometheus sits behind [muster][muster] in front of a single Prometheus.

Helm:
```yaml
app:
  tenancy:
    mode: none
```

---

## Available tools

All tools accept optional `prometheus_url` and `org_id` parameters for per-call overrides.
Backend URL overrides default to enabled; set `MCP_ALLOW_BACKEND_URL_OVERRIDES=false` to restrict calls to configured endpoints. See [backend destinations](docs/backend-destinations.md) for credential and tenant handling.
Every description and input schema, exactly as a model reads them, is in [docs/tools.md](docs/tools.md), generated by a test.

### Query execution

| Tool | Description |
|---|---|
| `mcp_prometheus_execute_query` | PromQL instant query |
| `mcp_prometheus_execute_range_query` | PromQL range query with `start`, `end`, `step` |

Query tools accept: `timeout`, `limit`, `stats`, `lookback_delta`, `unlimited`.

### Metrics & discovery

| Tool | Description |
|---|---|
| `mcp_prometheus_get_metric_metadata` | Metadata for a specific metric |
| `mcp_prometheus_list_label_names` | All label names |
| `mcp_prometheus_list_label_values` | Values for a specific label |
| `mcp_prometheus_find_series` | Find series by label matchers |

### Targets & system info

| Tool | Description |
|---|---|
| `mcp_prometheus_get_targets` | Scrape target list and health |
| `mcp_prometheus_get_build_info` | Build/version information |
| `mcp_prometheus_get_runtime_info` | Runtime information |
| `mcp_prometheus_get_flags` | Runtime flags |
| `mcp_prometheus_get_config` | Prometheus configuration |
| `mcp_prometheus_get_tsdb_stats` | TSDB cardinality statistics |
| `mcp_prometheus_check_ready` | Readiness check (`/-/ready`), works with Mimir |

### Alerting & rules

| Tool | Description |
|---|---|
| `mcp_prometheus_get_alerts` | Active alerts |
| `mcp_prometheus_get_alertmanagers` | AlertManager discovery |
| `mcp_prometheus_get_rules` | Recording and alerting rules |
| `mcp_prometheus_get_alertmanager_alerts` | Alerts that notify, from Alertmanager: active, not silenced, not inhibited |

`get_rules` accepts the filters of `GET /api/v1/rules`, applied server-side by Prometheus or the
Mimir ruler: `type` (`alert` or `record`), `rule_name`, `rule_group`, `file` (the Mimir rule
namespace) and `exclude_alerts`. Label matchers (`match[]`) are not exposed because the Mimir
ruler ignores them. On Mimir the ruler API serves one tenant per request: under OAuth the caller's
alerting tenant is read by itself and, with several, `org_id` names one (see Multi-tenancy);
without OAuth pass `org_id` when no default tenant is configured. The same holds for `get_alerts`.

`get_alertmanager_alerts` reads `GET /api/v2/alerts` of the Alertmanager at `alertmanager_url` or
`ALERTMANAGER_URL` and returns the alerts that notify, oldest first, each with its fingerprint,
alertname, severity, start time, labels, annotations and receivers. `filter` takes label matchers
(`team="bumblebee"`, `severity=~"page|notify"`) and `receiver` a receiver regex; both are applied
by the Alertmanager. On Mimir the Alertmanager serves one tenant per request: under OAuth every
alerting tenant of the caller is read and the alerts merged, each with its `tenant`, the result
listing the `tenants` read; `org_id`, pipe-separated for several, narrows the read. Without OAuth
pass `org_id` when no default tenant is configured.

### Advanced

| Tool | Description |
|---|---|
| `mcp_prometheus_query_exemplars` | Exemplar queries for trace correlation |
| `mcp_prometheus_get_targets_metadata` | Per-target metric metadata |

Large query results are automatically truncated with guidance for the AI to refine its query.

---

## Kubernetes deployment (Helm)

### Ingress callers

The chart's CiliumNetworkPolicy (helm-mcp-lib's, with the rules below written by the chart) admits only these callers; a direct call from any other pod is dropped, so it cannot skip muster's sign-in, audit trail and per-user authorization. Dropping one cuts that path off, so each has a render test (`helm/mcp-prometheus/tests/ciliumnetworkpolicy_test.yaml`).

| Caller | Port | Admitted | Why |
|---|---|---|---|
| muster (`agent-platform`) | http | always | The client of this server: it signs users in and forwards their calls. |
| teleport-kube-agent (`kube-system`) | http | always | A muster on another cluster reaches this server through Teleport application access, and its calls arrive from the agent. |
| the Gateway's proxies (`envoy-gateway-system`) | http | while `httpRoute.enabled` | They carry the HTTPRoute's traffic to the server. |
| alloy-metrics (`kube-system`) | metrics | while `observability.metrics.enabled` | It scrapes the metrics endpoint. |
| the kubelet (host entity: its own node) | http, metrics | always | Liveness, readiness and startup probes. |

Further rules go into `ciliumNetworkPolicy.ingress` and `ciliumNetworkPolicy.egress`, each item a CiliumNetworkPolicy rule as written.

### Chart values

The chart renders its objects with the [helm-mcp-lib](https://github.com/giantswarm/helm-mcp-lib) library chart, and its OAuth settings are the library's `oauth` values. The keys of earlier releases still work for one release; [the migration table](docs/chart-values-migration.md) maps each to its replacement.

### Releases

Every releasable merge to `main` cuts a release candidate (`vX.Y.Z-rc.N`, a pre-release); a candidate is proven on a test installation, and the stable `vX.Y.Z` is cut by running the Auto Release workflow with `release-type: stable`, which promotes the latest candidate.

### Minimal (no OAuth)

```yaml
extraEnv:
  - name: PROMETHEUS_URL
    value: "http://mimir-gateway.monitoring:8080/prometheus"
  - name: PROMETHEUS_ORGID
    value: "my-tenant"
```

### Production with OAuth + GrafanaOrganization tenancy

The client secret and the Valkey password come from Secrets of your own; the
encryption key is generated by the chart and kept across upgrades.

```yaml
oauth:
  enabled: true
  resourceServer:
    # Accept the ID tokens muster forwards (deprecated, see SSO token forwarding).
    requireResourceAccessTokens: false
    trustedIssuers:
      - issuer: "https://dex.mc.example.io"
        jwksURI: "https://dex.mc.example.io/keys"
        audiences: ["muster-client"]
        openIDProvider: true
        acceptedTypHeaders: ["", "JWT"]
        allowPrivateIPJWKSHosts: ["dex.mc.example.io"]
  authorizationServer:
    issuer: "https://mcp-prometheus.mc.example.io"
    openIDProvider:
      issuer: "https://dex.mc.example.io"
      client:
        id: "mcp-prometheus"
        secretKeyRef:
          name: mcp-prometheus-oauth-credentials
          key: dex-client-secret
    storage:
      type: valkey
      valkey:
        address: "mcp-prometheus-valkey:6379"
        password:
          secretKeyRef:
            name: mcp-prometheus-valkey-auth
            key: default

app:
  tenancy:
    mode: grafana-organization

extraEnv:
  - name: PROMETHEUS_URL
    value: "http://mimir-gateway.monitoring:8080/prometheus"
```

### Google provider + single-tenant Prometheus behind muster

The platform IdP is Google, muster forwards the user's Google ID token
(`auth.forwardToken: true`), and there are no Mimir tenants to resolve.

```yaml
oauth:
  enabled: true
  resourceServer:
    requireResourceAccessTokens: false
    trustedIssuers:
      - issuer: "https://accounts.google.com"
        jwksURI: "https://www.googleapis.com/oauth2/v3/certs"
        audiences: ["1234567890-platform.apps.googleusercontent.com"]   # the platform client muster logs in with
        openIDProvider: true
        acceptedTypHeaders: ["JWT"]
  authorizationServer:
    issuer: "https://mcp-prometheus.example.io"
    openIDProvider:
      type: google
      client:
        id: "1234567890-abc.apps.googleusercontent.com"   # this server's OAuth client
        secretKeyRef:
          name: mcp-prometheus-oauth-credentials
          key: google-client-secret

app:
  tenancy:
    mode: none

extraEnv:
  - name: PROMETHEUS_URL
    value: "http://prometheus-operated.monitoring:9090"
```

### Production with OAuth + static group mapping

```yaml
oauth:
  enabled: true
  authorizationServer:
    issuer: "https://mcp-prometheus.mc.example.io"
    openIDProvider:
      issuer: "https://dex.mc.example.io"
      client:
        id: "mcp-prometheus"
        secretKeyRef:
          name: mcp-prometheus-oauth-credentials
          key: dex-client-secret

app:
  tenancy:
    mode: static
    static:
      groups:
        team-ops:
          - prod-eu
          - prod-us
        team-dev:
          - staging
```

The [chart values migration](docs/chart-values-migration.md) maps the keys of earlier
releases (`app.oauth`, `monitoring`, `gatewayAPI`) to these.

---

## Development

### Project structure

```
mcp-prometheus/
├── cmd/                      # CLI (serve, version)
├── internal/
│   ├── oauth/                # OAuth 2.1 setup (Config, NewHandler)
│   ├── server/               # ServerContext, PrometheusConfig
│   ├── tenancy/              # TenancyResolver, GrafanaOrg + static modes
│   └── tools/prometheus/     # 18 MCP tool registrations
├── helm/mcp-prometheus/      # Helm chart
├── go.mod
└── README.md
```

### Building & testing

```bash
go build -o mcp-prometheus ./...
go test ./...
```

### Code conventions

- Every package has a `doc.go`
- 80%+ unit test coverage on new code
- Run `goimports -w . && go fmt ./...` before committing
- Files kept under 500 lines; GoDoc on all exported members
