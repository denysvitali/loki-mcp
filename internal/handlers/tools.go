package handlers

import (
	"encoding/json"
	"maps"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/viper"
)

// The tool builders below are schema snapshots, not live views. The advertised
// default for `url` is read from viper at the moment a builder is called, so it
// reflects --url/LOKI_URL as resolved at registration time; changing them
// afterwards does not update an already-registered tool. Nothing else in a
// schema depends on configuration, and the configured query filter is
// deliberately invisible here — clients cannot see or opt out of it.
//
// The builders ignore h and never fail; they are pure with respect to Config.
//
// The schemas are registered with mcp.AddTool, so the SDK validates every
// call's arguments against them and fills in the advertised defaults before a
// handler runs. A schema change is therefore a behaviour change, not just
// documentation; testdata/*.tool.json pins them.

// readOnly marks a tool as a side-effect-free read against an external
// system. All three tools only read from Loki. Without it the spec's
// pessimistic defaults (destructive, not read-only) apply, which makes clients
// ask for confirmation on every call.
func readOnly() *mcp.ToolAnnotations {
	f, t := false, true
	return &mcp.ToolAnnotations{
		ReadOnlyHint:    true,
		DestructiveHint: &f,
		IdempotentHint:  true,
		OpenWorldHint:   &t,
	}
}

func prop(typ, description string) *jsonschema.Schema {
	return &jsonschema.Schema{Type: typ, Description: description}
}

func propDefault(description, def string) *jsonschema.Schema {
	raw, _ := json.Marshal(def) // a string always marshals
	return &jsonschema.Schema{Type: "string", Description: description, Default: raw}
}

// commonProps are the arguments every tool accepts: where Loki is, how to
// authenticate, and the time window. formatDesc differs per tool.
func commonProps(formatDesc string) map[string]*jsonschema.Schema {
	return map[string]*jsonschema.Schema{
		"url":      propDefault("Loki server URL (env: LOKI_URL)", viper.GetString("url")),
		"username": prop("string", "Username for basic authentication (env: LOKI_USERNAME)"),
		"password": prop("string", "Password for basic authentication (env: LOKI_PASSWORD)"),
		"token":    prop("string", "Bearer token for authentication (env: LOKI_TOKEN)"),
		"start":    prop("string", "Start of the query window. Accepts \"now\", lookback durations like \"10m\" or \"-10m\" (both mean 10 minutes ago), RFC3339, or \"2006-01-02T15:04:05\" / \"2006-01-02 15:04:05\" / \"2006-01-02\" (parsed as UTC). Default: 1h ago."),
		"end":      prop("string", "End of the query window. Same formats as start. Default: now."),
		"org":      prop("string", "Organization/tenant ID for the query, sent as X-Scope-OrgID (env: LOKI_ORG_ID)"),
		"format":   propDefault(formatDesc, "raw"),
	}
}

func objectSchema(props map[string]*jsonschema.Schema, required ...string) *jsonschema.Schema {
	return &jsonschema.Schema{Type: "object", Properties: props, Required: required}
}

// QueryTool returns the loki_query tool schema, to be registered against
// (*Handlers).HandleQuery. `query` is the only required argument; every other
// argument is optional and falls back to the server's configuration.
func (h *Handlers) QueryTool() *mcp.Tool {
	props := commonProps("Output format: \"raw\" (one line per entry, default), \"json\" (Loki API-shaped streams response), or \"text\" (human-readable grouped listing).")
	maps.Copy(props, map[string]*jsonschema.Schema{
		"query":                 prop("string", "LogQL log query string (for example: {app=\"api\"} |= \"error\")"),
		"direction":             propDefault("Query direction sent to Loki: \"backward\" (newest first, default) or \"forward\" (oldest first).", "backward"),
		"limit":                 prop("number", "Maximum number of log entries requested from Loki before local post-processing (default: 100). Use head/tail to limit after filtering."),
		"head":                  prop("number", "After filtering, keep only the N oldest matching entries (by timestamp) and render them newest-first. Cannot be used with tail."),
		"tail":                  prop("number", "After filtering, keep only the N newest matching entries and render them newest-first. Cannot be used with head."),
		"filter":                prop("string", "Optional local substring filter applied to each log line before head/tail limiting."),
		"filter_case_sensitive": prop("boolean", "When true, the local substring filter is case-sensitive (default: false)."),
	})

	return &mcp.Tool{
		Name:        "loki_query",
		Description: "Run a LogQL query against Grafana Loki and return matching log entries. Results are post-processed (keyword filter, secret filtering, head/tail) and rendered in the requested format.",
		Annotations: readOnly(),
		InputSchema: objectSchema(props, "query"),
	}
}

// LabelNamesTool returns the loki_label_names tool schema, to be registered
// against (*Handlers).HandleLabelNames. It has no required arguments.
//
// The schema advertises no head, tail, filter or limit: label results are
// returned whole and are never post-processed or secret-scanned.
func (h *Handlers) LabelNamesTool() *mcp.Tool {
	return &mcp.Tool{
		Name:        "loki_label_names",
		Description: "List label names known to Grafana Loki within the given time range.",
		Annotations: readOnly(),
		InputSchema: objectSchema(commonProps("Output format: \"raw\" (one label per line, default), \"json\", or \"text\" (numbered list).")),
	}
}

// LabelValuesTool returns the loki_label_values tool schema, to be registered
// against (*Handlers).HandleLabelValues. `label` is the only required
// argument. Otherwise identical to LabelNamesTool.
func (h *Handlers) LabelValuesTool() *mcp.Tool {
	props := commonProps("Output format: \"raw\" (one value per line, default), \"json\", or \"text\" (numbered list).")
	props["label"] = prop("string", "Label name to retrieve values for (for example: \"app\", \"namespace\", \"job\")")

	return &mcp.Tool{
		Name:        "loki_label_values",
		Description: "List values for a specific label in Grafana Loki within the given time range.",
		Annotations: readOnly(),
		InputSchema: objectSchema(props, "label"),
	}
}
