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
| Authorization server issuer | `MCP_OAUTH_ISSUER`, such as `https://mcp-prometheus.example.com` | The ID-JAG's `aud`. With Dex, the key of the client's `idJAGPolicies` audience settings. |
| Resource identifier | The issuer plus the MCP endpoint path, such as `https://mcp-prometheus.example.com/mcp` | The ID-JAG's `resource` and the access token's `aud`. |

With the streamable-http transport, the server describes its MCP endpoint (`--http-endpoint`,
`/mcp` by default) as a protected resource of its own (RFC 9728): the metadata at
`/.well-known/oauth-protected-resource/mcp` names `<issuer>/mcp`. The client sends that
identifier as the `resource`, and the token endpoint refuses any other.

## Settings

Helm values are in brackets.

1. `OAUTH_TRUSTED_ISSUERS` (`app.oauth.resourceServer.trustedIssuers`): an entry for the
   IdP with `idPAuthorizationServer: true` and its `jwksURI`. `audiences` is required by
   the entry format. It lists the `aud` values the server accepts in the issuer's bearer
   tokens, not in its ID-JAGs, so set it to the resource identifier. A private CA goes in
   `certificateAuthority` (`caFile` outside Helm). Any OpenID Provider that issues
   ID-JAGs works.
2. `OAUTH_ACCESS_TOKEN_FORMAT=jwt` (`app.oauth.accessTokenFormat`). The signing key is
   derived from `MCP_OAUTH_ENCRYPTION_KEY`, so every replica signs alike.
3. The client authenticates with `private_key_jwt`. Its client ID is the HTTPS URL of its
   Client ID Metadata Document. The server fetches the document, or uses a copy pinned in
   `OAUTH_PRE_REGISTERED_CLIENT_ID_METADATA_DOCUMENTS`
   (`app.oauth.clientIDMetadataDocuments.preRegistered`) where it cannot reach the
   document's host.

```yaml
app:
  oauth:
    accessTokenFormat: jwt
    resourceServer:
      trustedIssuers:
        - issuer: https://dex.example.com
          jwksURI: https://dex.example.com/keys
          audiences: [https://mcp-prometheus.example.com/mcp]
          idPAuthorizationServer: true
          certificateAuthority:
            secretKeyRef: {name: dex-ca, key: ca.crt}
```

The IdP decides which client may get an ID-JAG for this server and with which claims. With
Dex, that is the client's `idJAGPolicies` (`allowedAudiences`, `audienceClientIDs`,
`audienceClaims: [groups]`), keyed by this server's issuer. The trusted issuer list is a
trust anchor: set it only in the release's own values.
