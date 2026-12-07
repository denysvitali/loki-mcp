package server

import (
	"context"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kaiko-ai/loki-mcp/internal/handlers"
	"github.com/kaiko-ai/loki-mcp/internal/logging"
	"github.com/kaiko-ai/loki-mcp/internal/telemetry"
)

// RunStdio serves the MCP tools over stdin and stdout and blocks until the
// client closes stdin, SIGINT or SIGTERM arrives, or the transport fails. It
// returns nil on a clean end of input or a signalled shutdown and the
// transport's error otherwise, and flushes telemetry on every path.
//
// The signal handler is installed here, around (*mcp.Server).Run: the signal
// cancels Run's context, Run closes the connection and returns, and the
// deferred telemetry flush runs. There is no other way to stop it — it takes
// no context and exposes no handle.
//
// stdout belongs to the JSON-RPC stream for the lifetime of this call. Nothing
// may write there: internal/logging keeps every record on stderr and
// telemetry's console exporters do the same, and a single stray line on stdout
// corrupts the protocol and disconnects the client.
func RunStdio(version string, cfg handlers.Config) error {
	logging.Info("Starting MCP server in stdio mode")
	defer shutdownTelemetry()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	err := New(version, cfg).Run(ctx, &mcp.StdioTransport{})
	if err != nil && ctx.Err() == nil {
		return err
	}
	return nil
}

func shutdownTelemetry() {
	// 5s is a best-effort flush window: long enough for a healthy collector,
	// short enough not to hang CLI shutdown on an unreachable one.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := telemetry.Shutdown(ctx); err != nil {
		logging.Errorf("OpenTelemetry shutdown error: %v", err)
	}
}
