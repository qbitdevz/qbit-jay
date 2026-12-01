package mcp

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	mcppkg "github.com/mark3labs/mcp-go/mcp"

	"github.com/qbitdevz/qbit-jay/internal/store"
)

func rankMCPStore(t *testing.T) *store.Store {
	t.Helper()
	s := newMCPTestStore(t)
	if err := s.CreateSession("rank", "engram", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	old, err := s.AddObservation(store.AddObservationParams{SessionID: "rank", Project: "engram", Scope: "project", Type: "decision",
		Title: "Stripe webhook secret rotation", Content: "rotate the stripe webhook signing secret quarterly"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE observations SET created_at='2024-01-01 00:00:00' WHERE id=?`, old); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 25; i++ {
		if _, err := s.AddObservation(store.AddObservationParams{SessionID: "rank", Project: "engram", Scope: "project", Type: "decision",
			Title: fmt.Sprintf("note %02d", i), Content: "generic note"}); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

// rankCall runs the handler from an empty temp directory so the signals do not
// depend on the git state of the checkout running the tests.
func rankCall(t *testing.T, s *store.Store, args map[string]any) map[string]any {
	t.Helper()
	t.Chdir(t.TempDir())
	handler := handleContext(s, MCPConfig{}, NewSessionActivity(10*time.Minute))
	res, err := handler(context.Background(), mcppkg.CallToolRequest{Params: mcppkg.CallToolParams{Arguments: args}})
	if err != nil || res.IsError {
		t.Fatalf("handler: %v %v", err, res)
	}
	return callResultJSON(t, res)
}

func TestMemContextQuerySchemaIsOptionalString(t *testing.T) {
	tool := NewServer(newMCPTestStore(t)).GetTool("mem_context")
	prop, ok := tool.Tool.InputSchema.Properties["query"].(map[string]any)
	if !ok || prop["type"] != "string" {
		t.Fatalf("query must be an optional string: %v", prop)
	}
	for _, name := range tool.Tool.InputSchema.Required {
		if name == "query" {
			t.Fatal("query must remain optional")
		}
	}
}

func TestMemContextQueryInjectsRelevantMemory(t *testing.T) {
	t.Setenv("QBIT_JAY_CONTEXT_RANKER", "relevance")
	t.Setenv("ENGRAM_CONTEXT_RANKER", "")
	s := rankMCPStore(t)

	without := rankCall(t, s, map[string]any{"project": "engram", "compact": true})
	if strings.Contains(without["result"].(string), "Stripe webhook") {
		t.Fatalf("without query the old memory must not be injected:\n%v", without["result"])
	}

	with := rankCall(t, s, map[string]any{"project": "engram", "compact": true, "query": "stripe webhook"})
	text := with["result"].(string)
	if !strings.Contains(text, "Stripe webhook secret rotation") {
		t.Fatalf("query must pull the relevant memory in:\n%s", text)
	}
	if _, ok := with["context_items"]; ok {
		t.Fatalf("the agent-visible envelope must not carry reasons (they cost tokens): %v", with)
	}
	if strings.Contains(text, store.ReasonQuery) {
		t.Fatalf("reasons must not be added to the agent text: %s", text)
	}
}

func TestMemContextRecencyModeIgnoresQuery(t *testing.T) {
	t.Setenv("QBIT_JAY_CONTEXT_RANKER", "recency")
	s := rankMCPStore(t)
	got := rankCall(t, s, map[string]any{"project": "engram", "compact": true, "query": "stripe webhook"})
	if strings.Contains(got["result"].(string), "Stripe webhook") {
		t.Fatalf("recency mode must keep upstream behavior:\n%v", got["result"])
	}
}

func TestMemContextForwardsRankerAndQuery(t *testing.T) {
	t.Setenv("QBIT_JAY_CONTEXT_RANKER", "relevance")
	s := newMCPTestStore(t)
	if err := s.CreateSession("fwd", "engram", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	old := contextHistoryFormatter
	t.Cleanup(func() { contextHistoryFormatter = old })
	var got store.ContextOptions
	contextHistoryFormatter = func(_ *store.Store, _, _ string, opts store.ContextOptions) (string, error) {
		got = opts
		return "fixture", nil
	}
	rankCall(t, s, map[string]any{"project": "engram", "query": "  pagos stripe "})
	if got.Ranker == nil || got.Ranker.Name() != "relevance" || got.Signals.Query != "pagos stripe" {
		t.Fatalf("forwarded options: %+v", got)
	}
	rankCall(t, s, map[string]any{"project": "engram", "query": 42})
	if got.Signals.Query != "" {
		t.Fatalf("a non-string query must be ignored: %q", got.Signals.Query)
	}
}

func TestMemContextRelevanceOmitsEmptySessions(t *testing.T) {
	t.Setenv("QBIT_JAY_CONTEXT_RANKER", "relevance")
	t.Setenv("ENGRAM_CONTEXT_RANKER", "")
	s := newMCPTestStore(t)
	if err := s.CreateSession("empty-only", "engram", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	res, err := handleContext(s, MCPConfig{}, NewSessionActivity(10*time.Minute))(context.Background(), mcppkg.CallToolRequest{Params: mcppkg.CallToolParams{Arguments: map[string]any{"project": "engram"}}})
	if err != nil || res.IsError {
		t.Fatalf("handler: %v %v", err, res)
	}
	if got := callResultJSON(t, res)["result"]; got != "No previous session memories found." {
		t.Fatalf("a store whose only session is empty has nothing to inject, got %q", got)
	}
}

// The default ranker is recency (L13): with the variable unset, `query` is ignored.
func TestMemContextDefaultIgnoresQuery(t *testing.T) {
	t.Setenv("QBIT_JAY_CONTEXT_RANKER", "")
	t.Setenv("ENGRAM_CONTEXT_RANKER", "")
	s := rankMCPStore(t)
	got := rankCall(t, s, map[string]any{"project": "engram", "compact": true, "query": "stripe webhook"})
	if strings.Contains(got["result"].(string), "Stripe webhook") {
		t.Fatalf("the default must keep upstream behavior:\n%v", got["result"])
	}
}
