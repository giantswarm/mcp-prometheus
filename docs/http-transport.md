# HTTP transport

The Streamable HTTP endpoint is stateless: it issues no session ID, any replica answers any
request, and GET is answered with 405. It serves MCP revision 2026-07-28 and the earlier
Streamable HTTP revisions. A request body is limited to 1 MiB and a tool call to 2 minutes.

A request with a foreign `Origin` header is refused. `MCP_ALLOWED_ORIGINS` lists further browser
origins to trust, and `MCP_ALLOWED_HOSTS` the `Host` values a proxy forwards to a loopback
listener, both comma-separated.
