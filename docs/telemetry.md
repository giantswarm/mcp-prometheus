# Telemetry

mcp-prometheus reads the standard OpenTelemetry variables, among them:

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

[otel-mcp]: https://github.com/open-telemetry/semantic-conventions-genai/tree/main/docs/mcp
