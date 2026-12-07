package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// queryRangeBody is a canned /loki/api/v1/query_range response with three
// entries spread over two streams.
const queryRangeBody = `{
  "status": "success",
  "data": {
    "resultType": "streams",
    "result": [
      {
        "stream": {"job": "api"},
        "values": [
          ["1705312800000000000", "alpha ERROR one"],
          ["1705312801000000000", "beta two"]
        ]
      },
      {
        "stream": {"job": "web"},
        "values": [
          ["1705312802000000000", "gamma error three"]
        ]
      }
    ],
    "stats": {}
  }
}`

// newFakeQueryLoki serves queryRangeBody on /loki/api/v1/query_range and
// records the query parameters it was called with.
func newFakeQueryLoki(t *testing.T, body string) (*httptest.Server, *url.Values) {
	t.Helper()

	captured := &url.Values{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*captured = r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, captured
}

// toolHandler is the signature every tool handler has, as registered with
// mcp.AddTool.
type toolHandler func(context.Context, *mcp.CallToolRequest, LokiParams) (*mcp.CallToolResult, any, error)

// invoke binds args into LokiParams the way mcp.AddTool does — a JSON round
// trip — and calls fn. Schema validation and defaulting are the SDK's and are
// covered by the server package's tests, not here.
func invoke(ctx context.Context, fn toolHandler, args map[string]any) (*mcp.CallToolResult, error) {
	raw, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	var params LokiParams
	if err := json.Unmarshal(raw, &params); err != nil {
		return nil, fmt.Errorf("invalid arguments: %w", err)
	}
	res, _, err := fn(ctx, &mcp.CallToolRequest{}, params)
	return res, err
}

func resultText(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()

	if res == nil {
		t.Fatal("nil tool result")
	}
	if len(res.Content) != 1 {
		t.Fatalf("expected exactly one content block, got %d", len(res.Content))
	}
	text, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("expected TextContent, got %T", res.Content[0])
	}
	return text.Text
}

// TestHandleLokiQuery_Formats pins the end-to-end output of each format against
// a canned Loki response.
func TestHandleLokiQuery_Formats(t *testing.T) {
	srv, _ := newFakeQueryLoki(t, queryRangeBody)

	tests := []struct {
		name   string
		format string
		want   string
	}{
		{
			name:   "default format is raw",
			format: "",
			want: "2024-01-15T10:00:00Z {job=\"api\"} alpha ERROR one\n" +
				"2024-01-15T10:00:01Z {job=\"api\"} beta two\n" +
				"2024-01-15T10:00:02Z {job=\"web\"} gamma error three\n",
		},
		{
			name:   "explicit raw",
			format: "raw",
			want: "2024-01-15T10:00:00Z {job=\"api\"} alpha ERROR one\n" +
				"2024-01-15T10:00:01Z {job=\"api\"} beta two\n" +
				"2024-01-15T10:00:02Z {job=\"web\"} gamma error three\n",
		},
		{
			name:   "text",
			format: "text",
			want: "Found 2 streams:\n\n" +
				"Stream {job=\"api\"} 1:\n" +
				"[2024-01-15T10:00:00Z] alpha ERROR one\n" +
				"[2024-01-15T10:00:01Z] beta two\n\n" +
				"Stream {job=\"web\"} 2:\n" +
				"[2024-01-15T10:00:02Z] gamma error three\n\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			args := map[string]any{"query": `{job=~".+"}`, "url": srv.URL}
			if tt.format != "" {
				args["format"] = tt.format
			}

			res, err := invoke(context.Background(), newTestHandlers(t).HandleQuery, args)
			if err != nil {
				t.Fatalf("HandleQuery returned error: %v", err)
			}
			if got := resultText(t, res); got != tt.want {
				t.Errorf("output =\n%q\nwant\n%q", got, tt.want)
			}
		})
	}

	t.Run("json", func(t *testing.T) {
		args := map[string]any{"query": `{job=~".+"}`, "url": srv.URL, "format": "json"}

		res, err := invoke(context.Background(), newTestHandlers(t).HandleQuery, args)
		if err != nil {
			t.Fatalf("HandleQuery returned error: %v", err)
		}
		got := resultText(t, res)
		if !strings.HasPrefix(got, "{\n  \"status\": \"success\",") {
			t.Errorf("expected indented JSON response, got:\n%s", got)
		}
		if !strings.Contains(got, "alpha ERROR one") {
			t.Errorf("expected log lines in JSON output, got:\n%s", got)
		}
	})

	t.Run("unsupported format", func(t *testing.T) {
		args := map[string]any{"query": `{job=~".+"}`, "url": srv.URL, "format": "xml"}

		_, err := invoke(context.Background(), newTestHandlers(t).HandleQuery, args)
		if err == nil {
			t.Fatal("expected error")
		}
		want := "failed to format results: " + unsupportedFormatErr
		if err.Error() != want {
			t.Errorf("error = %q, want %q", err.Error(), want)
		}
	})
}

// TestHandleLokiQuery_RequestParams pins what the handler sends to Loki.
func TestHandleLokiQuery_RequestParams(t *testing.T) {
	tests := []struct {
		name      string
		args      map[string]any
		wantQuery string
		wantLimit string
	}{
		{
			name:      "defaults",
			args:      map[string]any{"query": `{job="api"}`},
			wantQuery: `{job="api"}`,
			wantLimit: "100",
		},
		{
			name:      "explicit limit",
			args:      map[string]any{"query": `{job="api"}`, "limit": float64(7)},
			wantQuery: `{job="api"}`,
			wantLimit: "7",
		},
		{
			// JSON numbers are float64 and are truncated, not rounded.
			name:      "fractional limit truncates",
			args:      map[string]any{"query": `{job="api"}`, "limit": 2.7},
			wantQuery: `{job="api"}`,
			wantLimit: "2",
		},
		{
			name:      "zero limit falls back to the default",
			args:      map[string]any{"query": `{job="api"}`, "limit": float64(0)},
			wantQuery: `{job="api"}`,
			wantLimit: "100",
		},
		{
			name:      "limit that truncates to zero falls back to the default",
			args:      map[string]any{"query": `{job="api"}`, "limit": 0.5},
			wantQuery: `{job="api"}`,
			wantLimit: "100",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, captured := newFakeQueryLoki(t, queryRangeBody)
			args := map[string]any{"url": srv.URL}
			for k, v := range tt.args {
				args[k] = v
			}

			if _, err := invoke(context.Background(), newTestHandlers(t).HandleQuery, args); err != nil {
				t.Fatalf("HandleQuery returned error: %v", err)
			}

			if got := captured.Get("query"); got != tt.wantQuery {
				t.Errorf("query = %q, want %q", got, tt.wantQuery)
			}
			if got := captured.Get("limit"); got != tt.wantLimit {
				t.Errorf("limit = %q, want %q", got, tt.wantLimit)
			}
			if got := captured.Get("direction"); got != "BACKWARD" {
				t.Errorf("direction = %q, want BACKWARD", got)
			}
		})
	}
}

// TestHandleLokiQuery_TimeRange pins start/end handling and their error strings.
func TestHandleLokiQuery_TimeRange(t *testing.T) {
	t.Run("explicit start and end are forwarded", func(t *testing.T) {
		srv, captured := newFakeQueryLoki(t, queryRangeBody)
		args := map[string]any{
			"query": `{job="api"}`,
			"url":   srv.URL,
			"start": "2024-01-15T09:00:00Z",
			"end":   "2024-01-15T10:00:00Z",
		}

		if _, err := invoke(context.Background(), newTestHandlers(t).HandleQuery, args); err != nil {
			t.Fatalf("HandleQuery returned error: %v", err)
		}

		if got, want := captured.Get("start"), fmt.Sprintf("%d", testStart.UnixNano()); got != want {
			t.Errorf("start = %q, want %q", got, want)
		}
		if got, want := captured.Get("end"), fmt.Sprintf("%d", testEnd.UnixNano()); got != want {
			t.Errorf("end = %q, want %q", got, want)
		}
	})

	errTests := []struct {
		name string
		args map[string]any
		want string
	}{
		{
			name: "invalid start",
			args: map[string]any{"query": `{job="api"}`, "start": "nope"},
			want: "invalid start time: unsupported time format: nope",
		},
		{
			name: "invalid end",
			args: map[string]any{"query": `{job="api"}`, "end": "nope"},
			want: "invalid end time: unsupported time format: nope",
		},
	}

	for _, tt := range errTests {
		t.Run(tt.name, func(t *testing.T) {
			srv, _ := newFakeQueryLoki(t, queryRangeBody)
			args := map[string]any{"url": srv.URL}
			for k, v := range tt.args {
				args[k] = v
			}

			_, err := invoke(context.Background(), newTestHandlers(t).HandleQuery, args)
			if err == nil {
				t.Fatal("expected error")
			}
			if err.Error() != tt.want {
				t.Errorf("error = %q, want %q", err.Error(), tt.want)
			}
		})
	}
}

// TestHandleLokiQuery_PostProcessing pins the keyword filter and head/tail
// behaviour, including the re-grouping that happens on the way back to streams.
func TestHandleLokiQuery_PostProcessing(t *testing.T) {
	tests := []struct {
		name  string
		args  map[string]any
		want  []string
		lines int
	}{
		{
			name:  "case-insensitive filter matches both cases",
			args:  map[string]any{"filter": "error"},
			want:  []string{"alpha ERROR one", "gamma error three"},
			lines: 2,
		},
		{
			name:  "case-sensitive filter",
			args:  map[string]any{"filter": "ERROR", "filter_case_sensitive": true},
			want:  []string{"alpha ERROR one"},
			lines: 1,
		},
		{
			name:  "head returns the oldest entries",
			args:  map[string]any{"head": float64(2)},
			want:  []string{"alpha ERROR one", "beta two"},
			lines: 2,
		},
		{
			name:  "tail returns the newest entries",
			args:  map[string]any{"tail": float64(1)},
			want:  []string{"gamma error three"},
			lines: 1,
		},
		{
			name:  "filter and head combine",
			args:  map[string]any{"filter": "error", "head": float64(1)},
			want:  []string{"alpha ERROR one"},
			lines: 1,
		},
		{
			name:  "filter matching nothing yields the empty message",
			args:  map[string]any{"filter": "no-such-line"},
			want:  []string{"No logs found matching the query"},
			lines: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, _ := newFakeQueryLoki(t, queryRangeBody)
			args := map[string]any{"query": `{job=~".+"}`, "url": srv.URL}
			for k, v := range tt.args {
				args[k] = v
			}

			res, err := invoke(context.Background(), newTestHandlers(t).HandleQuery, args)
			if err != nil {
				t.Fatalf("HandleQuery returned error: %v", err)
			}

			got := resultText(t, res)
			lines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
			if len(lines) != tt.lines {
				t.Fatalf("expected %d output lines, got %d:\n%s", tt.lines, len(lines), got)
			}
			for _, want := range tt.want {
				if !strings.Contains(got, want) {
					t.Errorf("expected output to contain %q, got:\n%s", want, got)
				}
			}
		})
	}
}

// singleStreamBody is a canned query_range response for one stream, written
// newest-first the way Loki answers a logproto.BACKWARD query.
const singleStreamBody = `{
  "status": "success",
  "data": {
    "resultType": "streams",
    "result": [
      {
        "stream": {"job": "api"},
        "values": [
          ["1705312803000000000", "fourth (newest)"],
          ["1705312802000000000", "third"],
          ["1705312801000000000", "second"],
          ["1705312800000000000", "first (oldest)"]
        ]
      }
    ],
    "stats": {}
  }
}`

// TestHandleLokiQuery_OrderIsNewestFirst pins that the emitted order matches
// the BACKWARD direction the query asks for, whether or not post-processing
// runs. Enabling the secret filter must not reorder anything.
func TestHandleLokiQuery_OrderIsNewestFirst(t *testing.T) {
	newestFirst := []string{"fourth (newest)", "third", "second", "first (oldest)"}

	// Not parallel: newTestConfig(t, _, true) builds a detector.
	tests := []struct {
		name         string
		secretFilter bool
		args         map[string]any
		want         []string
	}{
		{
			name: "no post-processing keeps Loki's order",
			want: newestFirst,
		},
		{
			name:         "secret filtering does not reorder",
			secretFilter: true,
			want:         newestFirst,
		},
		{
			// "third" is the only line without an "e".
			name: "keyword filter keeps the survivors newest-first",
			args: map[string]any{"filter": "e"},
			want: []string{"fourth (newest)", "second", "first (oldest)"},
		},
		{
			name: "head returns the oldest entries, newest first",
			args: map[string]any{"head": float64(2)},
			want: []string{"second", "first (oldest)"},
		},
		{
			name: "tail returns the newest entries, newest first",
			args: map[string]any{"tail": float64(2)},
			want: []string{"fourth (newest)", "third"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, _ := newFakeQueryLoki(t, singleStreamBody)
			args := map[string]any{"query": `{job="api"}`, "url": srv.URL}
			for k, v := range tt.args {
				args[k] = v
			}

			h := New(newTestConfig(t, "", tt.secretFilter))
			res, err := invoke(context.Background(), h.HandleQuery, args)
			if err != nil {
				t.Fatalf("HandleQuery returned error: %v", err)
			}

			got := strings.Split(strings.TrimSuffix(resultText(t, res), "\n"), "\n")
			if len(got) != len(tt.want) {
				t.Fatalf("got %d lines, want %d:\n%s", len(got), len(tt.want), strings.Join(got, "\n"))
			}
			for i, want := range tt.want {
				if !strings.HasSuffix(got[i], " "+want) {
					t.Errorf("line %d = %q, want it to end with %q", i, got[i], want)
				}
			}
		})
	}
}

// TestHandleLokiQuery_StreamOrderIsStable pins that a post-processed
// multi-stream response comes back in the same order every time. The regrouping
// runs through a map, so a single call would pass by chance.
func TestHandleLokiQuery_StreamOrderIsStable(t *testing.T) {
	srv, _ := newFakeQueryLoki(t, queryRangeBody)
	h := newTestHandlers(t)

	// The keyword filter forces post-processing; both matching lines survive,
	// one per stream, so the output shows the stream order directly.
	args := map[string]any{"query": `{job=~".+"}`, "url": srv.URL, "filter": "error"}

	want := "2024-01-15T10:00:00Z {job=\"api\"} alpha ERROR one\n" +
		"2024-01-15T10:00:02Z {job=\"web\"} gamma error three\n"

	for i := 0; i < 50; i++ {
		res, err := invoke(context.Background(), h.HandleQuery, args)
		if err != nil {
			t.Fatalf("iteration %d: HandleQuery returned error: %v", i, err)
		}
		if got := resultText(t, res); got != want {
			t.Fatalf("iteration %d: output =\n%q\nwant\n%q", i, got, want)
		}
	}
}

// TestHandleLokiQuery_HeadTailRejected pins the mutual-exclusion error.
func TestHandleLokiQuery_HeadTailRejected(t *testing.T) {
	t.Parallel()

	args := map[string]any{"query": `{job="test"}`, "head": float64(5), "tail": float64(5)}

	_, err := invoke(context.Background(), newTestHandlers(t).HandleQuery, args)
	if err == nil {
		t.Fatal("expected error")
	}
	if want := "head and tail parameters are mutually exclusive"; err.Error() != want {
		t.Errorf("error = %q, want %q", err.Error(), want)
	}
}

// TestHandleLokiQuery_BindError pins the argument-binding error prefix.
func TestHandleLokiQuery_BindError(t *testing.T) {
	t.Parallel()

	args := map[string]any{"query": float64(42)}

	_, err := invoke(context.Background(), newTestHandlers(t).HandleQuery, args)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.HasPrefix(err.Error(), "invalid arguments: ") {
		t.Errorf("error = %q, want an argument binding failure", err.Error())
	}
}

// TestHandleLokiQuery_QueryExecutionError pins the wrapper around SDK failures.
func TestHandleLokiQuery_QueryExecutionError(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "parse error", http.StatusBadRequest)
	}))
	t.Cleanup(srv.Close)

	args := map[string]any{"query": `{job="api"}`, "url": srv.URL}

	_, err := invoke(context.Background(), newTestHandlers(t).HandleQuery, args)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.HasPrefix(err.Error(), "query execution failed: ") {
		t.Errorf("error = %q, want a query execution failure", err.Error())
	}
}

// TestHandleLokiQuery_QueryFilterMerge pins that a configured query filter is
// ANDed into the client's stream selector before the query is sent.
func TestHandleLokiQuery_QueryFilterMerge(t *testing.T) {
	t.Parallel()

	h := New(newTestConfig(t, `{namespace="prod"}`, false))

	t.Run("merged into the client query", func(t *testing.T) {
		t.Parallel()

		srv, captured := newFakeQueryLoki(t, queryRangeBody)
		args := map[string]any{"query": `{job="api"}`, "url": srv.URL}

		if _, err := invoke(context.Background(), h.HandleQuery, args); err != nil {
			t.Fatalf("HandleQuery returned error: %v", err)
		}

		if got, want := captured.Get("query"), `{namespace="prod", job="api"}`; got != want {
			t.Errorf("query = %q, want %q", got, want)
		}
	})

	t.Run("unparseable client query is rejected", func(t *testing.T) {
		t.Parallel()

		srv, _ := newFakeQueryLoki(t, queryRangeBody)
		args := map[string]any{"query": "not a logql query", "url": srv.URL}

		_, err := invoke(context.Background(), h.HandleQuery, args)
		if err == nil {
			t.Fatal("expected error")
		}
		if !strings.HasPrefix(err.Error(), "failed to apply query filter: ") {
			t.Errorf("error = %q, want a query filter failure", err.Error())
		}
	})
}

// TestHandleLokiQuery_SecretFiltering pins that lines containing secrets are
// omitted and that the note is appended for non-JSON formats only.
func TestHandleLokiQuery_SecretFiltering(t *testing.T) {
	body := `{
  "status": "success",
  "data": {
    "resultType": "streams",
    "result": [
      {
        "stream": {"job": "api"},
        "values": [
          ["1705312800000000000", "harmless line"],
          ["1705312801000000000", "api_key = \"` + testGenericAPIKey + `\""]
        ]
      }
    ],
    "stats": {}
  }
}`

	h := New(newTestConfig(t, "", true))

	t.Run("raw reports the omission note once, in the warnings block", func(t *testing.T) {
		srv, _ := newFakeQueryLoki(t, body)
		args := map[string]any{"query": `{job="api"}`, "url": srv.URL}

		res, err := invoke(context.Background(), h.HandleQuery, args)
		if err != nil {
			t.Fatalf("HandleQuery returned error: %v", err)
		}

		// The note reaches every format through result.Warnings; raw renders
		// it as the trailing warnings block. HandleQuery used to append a
		// second, untagged copy for raw and text only.
		want := "2024-01-15T10:00:00Z {job=\"api\"} harmless line\n\n" +
			"Warnings:\n" +
			"  - loki-mcp: 1 line omitted due to detected secrets\n"
		if got := resultText(t, res); got != want {
			t.Errorf("output = %q, want %q", got, want)
		}
	})

	t.Run("json carries the note in warnings instead", func(t *testing.T) {
		srv, _ := newFakeQueryLoki(t, body)
		args := map[string]any{"query": `{job="api"}`, "url": srv.URL, "format": "json"}

		res, err := invoke(context.Background(), h.HandleQuery, args)
		if err != nil {
			t.Fatalf("HandleQuery returned error: %v", err)
		}

		got := resultText(t, res)
		if !strings.Contains(got, "1 line omitted due to detected secrets") {
			t.Errorf("expected omission note in warnings, got:\n%s", got)
		}
		if strings.Contains(got, testGenericAPIKey) {
			t.Errorf("secret leaked into JSON output:\n%s", got)
		}
		if strings.HasSuffix(got, "detected secrets") {
			t.Errorf("json output must not have the note appended after the payload:\n%s", got)
		}
	})
}
