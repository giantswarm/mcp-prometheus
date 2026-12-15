# Access tokens from ID-JAGs

A client such as muster can get an access token for mcp-prometheus without forwarding the
user's token and without a sign-in here. It exchanges the user's token at the enterprise
IdP (the IdP Authorization Server) for an Identity Assertion JWT Authorization Grant
(ID-JAG) for this server, then exchanges the ID-JAG for an access token at this server's
token endpoint with the JWT bearer grant (`urn:ietf:params:oauth:grant-type:jwt-bearer`),
in an Access Token Request. The flow is defined by
[MCP Enterprise-Managed Authorization](https://github.com/modelcontextprotocol/ext-auth/blob/main/specification/stable/enterprise-managed-authorization/2026-07-28/enterprise-managed-authorization.mdx)
and [draft-ietf-oauth-identity-assertion-authz-grant](https://datatracker.ietf.org/doc/draft-ietf-oauth-identity-assertion-authz-grant/).
The access token carries the ID-JAG's `groups`, so tenant resolution works as for a sign-in.

## Identifiers

| Identifier | Value | Where it is used |
|---|---|---|
| Authorization server issuer | `OAUTH_ISSUER`, such as `https://mcp-prometheus.example.com` | The ID-JAG's `aud`. With Dex, the key of the client's `idJAGPolicies` audience settings. |
| Resource identifier | The issuer plus the MCP endpoint path, such as `https://mcp-prometheus.example.com/mcp` | The ID-JAG's `resource` and the access token's `aud`. |

With the streamable-http transport, the server describes its MCP endpoint (`--http-endpoint`,
`/mcp` by default) as a protected resource of its own (RFC 9728): the metadata at
`/.well-known/oauth-protected-resource/mcp` names `<issuer>/mcp`. The client sends that
identifier as the `resource`, and the token endpoint refuses any other.

## Settings

Helm values are in brackets.

1. `OAUTH_IDP_AUTHORIZATION_SERVERS` (`oauth.authorizationServer.idPAuthorizationServers`):
   an entry for the IdP with its `issuer`. The JWKS URI is read from the issuer's metadata
   unless `jwksURI` is set. A private CA goes in `certificateAuthority` (`caFile` outside
   Helm). The server accepts the IdP's ID-JAGs at its token endpoint and none of its other
   tokens as bearer tokens, unless `OAUTH_TRUSTED_ISSUERS`
   (`oauth.resourceServer.trustedIssuers`) lists it as well. The chart lists Dex there while
   `app.oauth.trustedAudiences` is set, for the ID tokens muster forwards. Any OpenID
   Provider that issues ID-JAGs works.
2. `OAUTH_ACCESS_TOKEN_FORMAT=jwt` (`oauth.authorizationServer.accessTokenFormat`). The
   signing key is derived from `OAUTH_ENCRYPTION_KEY`, so every replica signs alike.
3. The client authenticates with `private_key_jwt`. Its client ID is the HTTPS URL of its
   Client ID Metadata Document. The server fetches the document, or uses a copy pinned in
   `OAUTH_PRE_REGISTERED_CLIENT_ID_METADATA_DOCUMENTS`
   (`oauth.authorizationServer.clientIDMetadataDocuments.preRegistered`) where it cannot
   reach the document's host.

```yaml
oauth:
  enabled: true
  authorizationServer:
    accessTokenFormat: jwt
    idPAuthorizationServers:
      - issuer: https://dex.example.com
        certificateAuthority:
          secretKeyRef: {name: dex-ca, key: ca.crt}
```

The IdP decides which client may get an ID-JAG for this server and with which claims. With
Dex, that is the client's `idJAGPolicies` (`allowedAudiences`, `audienceClientIDs`,
`audienceClaims: [groups]`), keyed by this server's issuer. The trusted issuer list is a
trust anchor: set it only in the release's own values.

## Target configuration

Once every client of the server gets its access token from an ID-JAG, the server accepts only
access tokens issued for its resource, and the IdP is trusted only as an IdP Authorization
Server: no `trustedIssuers` entry, no forwarded ID token
([MCP authorization](https://modelcontextprotocol.io/specification/2025-11-25/basic/authorization),
[RFC 8707 section 2](https://www.rfc-editor.org/rfc/rfc8707.html#section-2)).

```yaml
oauth:
  enabled: true
  resourceServer:
    requireResourceAccessTokens: true
  authorizationServer:
    issuer: https://mcp-prometheus.example.com
    accessTokenFormat: jwt
    idPAuthorizationServers:
      - issuer: https://dex.example.com
    openIDProvider:
      issuer: https://dex.example.com
      client:
        id: mcp-prometheus
        secretKeyRef: {name: mcp-prometheus-oauth-credentials, key: dex-client-secret}
```

mcp-oauth still requires the OpenID Provider client while its authorization server runs, even
when no one signs in here; it is only used for a sign-in at this server.
