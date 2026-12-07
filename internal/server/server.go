package server

import (
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kaiko-ai/loki-mcp/internal/handlers"
	"github.com/kaiko-ai/loki-mcp/internal/telemetry"
)

// New returns an MCP server with exactly the three Loki tools registered —
// loki_query, loki_label_names and loki_label_values — every one of them bound
// to a single handler set built from cfg and wrapped in the telemetry
// middleware, so every tool call is traced and counted.
//
// version is advertised to clients as the server version and is otherwise
// unused; the zero handlers.Config is accepted and means no query filter and
// no secret filtering.
//
// New only builds: it opens no listener, starts no goroutine and contacts
// neither Loki nor any collector, so it is safe to call in a test. The
// returned server is not yet serving — pass it to a transport, or use RunStdio
// or RunHTTP, which call New themselves.
//
// Tools are registered with the typed mcp.AddTool, so the SDK validates every
// call against the tool's schema, applies its defaults, and turns a handler's
// Go error into an IsError result the model can read.
func New(version string, cfg handlers.Config) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "Loki MCP Server", Version: version}, nil)
	s.AddReceivingMiddleware(telemetry.ToolMiddleware())

	h := handlers.New(cfg)

	queryTool := h.QueryTool()
	if len(cfg.QueryFilter) > 0 {
		queryTool.Description += " The configured query filter is enforced on every call."
	}

	mcp.AddTool(s, queryTool, h.HandleQuery)
	mcp.AddTool(s, h.LabelNamesTool(), h.HandleLabelNames)
	mcp.AddTool(s, h.LabelValuesTool(), h.HandleLabelValues)

	return s
}
