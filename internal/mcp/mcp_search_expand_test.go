package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	mcppkg "github.com/mark3labs/mcp-go/mcp"
	"github.com/qbitdevz/qbit-jay/internal/store"
)

// M4.1 (B): the match marker in mem_search output, text and structured, and
// the byte-identical output with the expansion off.

func newExpandMCPStore(t *testing.T, mode store.SearchExpandMode) *store.Store {
	t.Helper()
	cfg, err := store.DefaultConfig()
	if err != nil {
		t.Fatalf("DefaultConfig: %v", err)
	}
	cfg.DataDir = t.TempDir()
	cfg.SearchExpand = mode
	s, err := store.New(cfg)
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.CreateSession("s-exp", "engram", "/tmp"); err != nil {
		t.Fatal(err)
	}
	for _, p := range [][2]string{
		{"Exponential backoff for retries", "The search index retries failed writes with exponential backoff"},
		{"Cache invalidation", "Invalidate the session cache after a deploy"},
	} {
		if _, err := s.AddObservation(store.AddObservationParams{SessionID: "s-exp", Type: "decision", Title: p[0], Content: p[1], Project: "engram", Scope: "project"}); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

type searchEnvelope struct {
	Result  string           `json:"result"`
	Results []map[string]any `json:"results"`
}

func runExpandSearch(t *testing.T, s *store.Store, query string, extra map[string]any) (string, searchEnvelope) {
	t.Helper()
	args := map[string]any{"query": query, "project": "engram", "scope": "project"}
	for k, v := range extra {
		args[k] = v
	}
	res, err := handleSearch(s, MCPConfig{}, NewSessionActivity(10*time.Minute))(context.Background(),
		mcppkg.CallToolRequest{Params: mcppkg.CallToolParams{Arguments: args}})
	if err != nil || res.IsError {
		t.Fatalf("search %q: %v %v", query, err, res)
	}
	raw := callResultText(t, res)
	var env searchEnvelope
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		t.Fatalf("decode %q: %v", raw, err)
	}
	return raw, env
}

func TestHandleSearchMarksExpandedResultsInTextAndStructuredForm(t *testing.T) {
	s := newExpandMCPStore(t, store.SearchExpandAuto)
	_, env := runExpandSearch(t, s, "reintentos con espera exponencial", nil)
	if len(env.Results) != 1 || env.Results[0]["match"] != "expanded" {
		t.Fatalf("structured results = %v, want one result with match expanded", env.Results)
	}
	if !strings.Contains(env.Result, "| scope: project | match: expanded\n") {
		t.Fatalf("text lacks the match marker: %q", env.Result)
	}
	if !strings.Contains(env.Result, "Results marked match: expanded or match: approximate") {
		t.Fatalf("text lacks the explanation footer: %q", env.Result)
	}
	// Compact form carries the field too.
	_, compact := runExpandSearch(t, s, "reintentos con espera exponencial", map[string]any{"response_format": "compact"})
	if len(compact.Results) != 1 || compact.Results[0]["match"] != "expanded" {
		t.Fatalf("compact results = %v", compact.Results)
	}
}

func TestHandleSearchUnmarkedResultsKeepTheirFormat(t *testing.T) {
	on := newExpandMCPStore(t, store.SearchExpandAuto)
	off := newExpandMCPStore(t, store.SearchExpandOff)
	// A query answered as written: no marker, no footer, and the same text
	// whether the expansion is on or off (apart from timestamps, which the
	// two stores stamp themselves).
	_, a := runExpandSearch(t, on, "exponential backoff", nil)
	_, b := runExpandSearch(t, off, "exponential backoff", nil)
	for _, env := range []searchEnvelope{a, b} {
		if len(env.Results) != 1 {
			t.Fatalf("results = %v", env.Results)
		}
		if _, has := env.Results[0]["match"]; has || strings.Contains(env.Result, "match:") {
			t.Fatalf("unmarked result carries a marker: %v %q", env.Results[0], env.Result)
		}
	}
	if len(a.Results[0]) != len(b.Results[0]) {
		t.Fatalf("structured entries differ: %v vs %v", a.Results[0], b.Results[0])
	}
}

func TestHandleSearchExpansionOffIsTheOldOutput(t *testing.T) {
	off := newExpandMCPStore(t, store.SearchExpandOff)
	raw, env := runExpandSearch(t, off, "reintentos con espera exponencial", nil)
	if len(env.Results) != 0 || strings.Contains(raw, "match") {
		t.Fatalf("off: the Spanish query must find nothing and mention no match, got %s", raw)
	}
	if !strings.Contains(env.Result, "No memories found for:") {
		t.Fatalf("off: %q", env.Result)
	}
}
