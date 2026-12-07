# 5. Use the official MCP Go SDK

- **Status:** Accepted
- **Date:** 2026-12-07

## Context

The server was built on `github.com/mark3labs/mcp-go`. The official
`github.com/modelcontextprotocol/go-sdk` is maintained alongside the spec,
ships schema validation, and is the SDK the ecosystem is converging on.

## Decision

Migrate to `go-sdk`, registering tools with the typed `mcp.AddTool[LokiParams, any]`
and an explicit `*jsonschema.Schema` per tool rather than one inferred from
`LokiParams`, so descriptions and defaults stay exactly as before.

## Consequences

- Arguments are validated against the schema before a handler runs; a missing
  required argument or a wrong type is an `IsError` result, not a handler path.
- Handler Go errors are `IsError` results carrying the message, as the spec
  intends for tool-execution failures.
- The wire schema is semantically unchanged (pinned by `testdata/*.tool.json`).
- Legacy SSE is one SDK handler: GET `/sse` streams and announces
  `/sse?sessionid=…` for POSTs. `/mcp` is mounted on the same handler as an
  alias. The server no longer advertises the unused `resources` capability.
- Streamable HTTP is stricter: POSTs to `/stream` must `Accept` both
  `application/json` and `text/event-stream`. Both HTTP handlers reject
  loopback requests carrying a non-loopback `Host` (DNS-rebinding protection).
- On stdio, stdin EOF cancels in-flight requests instead of flushing their
  replies. Real clients close stdin only when they are done.
