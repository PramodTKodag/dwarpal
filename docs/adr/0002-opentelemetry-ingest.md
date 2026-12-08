# 0002. OpenTelemetry ingest over OTLP/HTTP

- Status: accepted
- Date: 2026-12-08

## Context

Claude Code natively exports `tool_decision` and `tool_result` events over OpenTelemetry. They are configurable from managed settings, with no extra software on laptops. OTLP can be sent over gRPC or HTTP.

## Decision

Dwarpal ingests OTLP logs over HTTP only (`/v1/logs`, protobuf or JSON, port 4318). Clients set `OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf`.

## Consequences

- Works through corporate proxies and load balancers.
- Easy to debug with curl.
- Simple bearer-token auth.
- gRPC clients are not supported until a design partner needs it.

## Alternatives rejected

- **Supporting both gRPC and HTTP:** doubles receiver code and tests for no v1 gain.
- **Reading from an existing OTel Collector:** most target companies do not run one.
- **A PreToolUse hook:** requires laptop-side install and sits in the execution path.
