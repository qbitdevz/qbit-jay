package mcp

import (
	"context"
	"strings"
	"testing"
	"time"

	mcppkg "github.com/mark3labs/mcp-go/mcp"
	"github.com/qbitdevz/qbit-jay/internal/store"
)

const docTopic = "odd/demo/tasks"

func docMirror(n int) string {
	var b strings.Builder
	for b.Len() < n {
		b.WriteString("- [x] task line with some words and ascii\n")
	}
	return b.String()[:n-1] + "x"
}

func newDocMCPStore(t *testing.T) *store.Store {
	t.Helper()
	s := newMCPTestStore(t)
	if err := s.CreateSession("s-doc", "demo", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	return s
}

func docCall(t *testing.T, h func(context.Context, mcppkg.CallToolRequest) (*mcppkg.CallToolResult, error), args map[string]any) *mcppkg.CallToolResult {
	t.Helper()
	res, err := h(context.Background(), mcppkg.CallToolRequest{Params: mcppkg.CallToolParams{Arguments: args}})
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}
	return res
}

func docSave(t *testing.T, s *store.Store, topic, content string) *mcppkg.CallToolResult {
	return docCall(t, handleSave(s, MCPConfig{}, nil), map[string]any{"title": "ODD mirror", "content": content, "project": "demo", "session_id": "s-doc", "topic_key": topic, "scope": "project", "type": "architecture", "capture_prompt": false})
}

func TestMCPDocumentMirrorRoundTripsExactBytes(t *testing.T) {
	s := newDocMCPStore(t)
	content := docMirror(120_000)
	res := docSave(t, s, docTopic, content)
	if res.IsError {
		t.Fatalf("save failed: %s", callResultText(t, res))
	}
	body := callResultJSON(t, res)
	assertTruncationMetadata(t, body, len(content), 1_000_000, false)
	id := int64(body["id"].(float64))

	got := docCall(t, handleGetObservation(s, MCPConfig{}), map[string]any{"id": float64(id)})
	if got.IsError || !strings.Contains(callResultJSON(t, got)["result"].(string), content) {
		t.Fatalf("mem_get_observation did not return the exact content")
	}

	// mem_update keeps it whole too.
	next := docMirror(125_000)
	up := docCall(t, handleUpdate(s, MCPConfig{}), map[string]any{"id": float64(id), "expected_project": "demo", "content": next})
	if up.IsError {
		t.Fatalf("update failed: %s", callResultText(t, up))
	}
	assertTruncationMetadata(t, callResultJSON(t, up), len(next), 1_000_000, false)
	if obs, _ := s.GetObservation(id); obs.Content != next {
		t.Fatal("updated content differs")
	}
}

func TestMCPDocumentAboveHardLimitIsAToolErrorAndChangesNothing(t *testing.T) {
	s := newDocMCPStore(t)
	orig := docMirror(120_000)
	body := callResultJSON(t, docSave(t, s, docTopic, orig))
	id := int64(body["id"].(float64))
	huge := strings.Repeat("a", 1_000_001)

	wantText := `document observation too large: content is 1000001 bytes, the limit for topic_key "odd/demo/tasks" is 1000000 bytes (QBIT_JAY_DOCUMENT_MAX_LENGTH); nothing was saved`
	for name, res := range map[string]*mcppkg.CallToolResult{
		"mem_save":   docSave(t, s, docTopic, huge),
		"mem_update": docCall(t, handleUpdate(s, MCPConfig{}), map[string]any{"id": float64(id), "expected_project": "demo", "content": huge}),
	} {
		if !res.IsError {
			t.Fatalf("%s: expected isError, got %s", name, callResultText(t, res))
		}
		if text := callResultText(t, res); !strings.Contains(text, wantText) {
			t.Fatalf("%s: error text %q does not contain %q", name, text, wantText)
		}
	}
	obs, _ := s.GetObservation(id)
	if obs.Content != orig {
		t.Fatal("stored observation changed")
	}
	if versions, _ := s.GetObservationVersions(id); len(versions) != 0 {
		t.Fatalf("revision count = %d, want 0", len(versions))
	}
	if all, _ := s.AllObservations("demo", "", 100); len(all) != 1 {
		t.Fatalf("observation count = %d, want 1", len(all))
	}
}

func TestMCPNonDocumentTopicStillTruncatesAtFiftyThousand(t *testing.T) {
	s := newDocMCPStore(t)
	content := strings.Repeat("a", 120_000)
	body := callResultJSON(t, docSave(t, s, "architecture/auth", content))
	assertTruncationMetadata(t, body, 120_000, 50_000, true)
	obs, _ := s.GetObservation(int64(body["id"].(float64)))
	if obs.Content != strings.Repeat("a", 50_000)+"... [truncated]" {
		t.Fatalf("stored %d bytes, want upstream truncation", len(obs.Content))
	}
}

// S3: mem_context and mem_search output size does not depend on the document limit.
func TestMCPDocumentMirrorPreviewsKeepTheirSize(t *testing.T) {
	mirror := docMirror(120_000)
	render := func(mut func(*store.Config)) (ctxText, searchText string) {
		cfg, err := store.DefaultConfig()
		if err != nil {
			t.Fatal(err)
		}
		cfg.DataDir = t.TempDir()
		mut(&cfg)
		s, err := store.New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		if err := s.CreateSession("s-doc", "demo", t.TempDir()); err != nil {
			t.Fatal(err)
		}
		if res := docSave(t, s, docTopic, mirror); res.IsError {
			t.Fatal(callResultText(t, res))
		}
		ctxRes := docCall(t, handleContext(s, MCPConfig{}, NewSessionActivity(10*time.Minute)), map[string]any{"project": "demo"})
		searchRes := docCall(t, handleSearch(s, MCPConfig{}, NewSessionActivity(10*time.Minute)), map[string]any{"query": "task", "project": "demo"})
		return callResultText(t, ctxRes), callResultText(t, searchRes)
	}
	nowCtx, nowSearch := render(func(*store.Config) {})
	// Baseline: feature off, so the same mirror is stored cut at 50,000 as before.
	beforeCtx, beforeSearch := render(func(c *store.Config) { c.DocumentMaxLength = 0 })
	if len(nowCtx) != len(beforeCtx) {
		t.Fatalf("mem_context size changed: %d -> %d", len(beforeCtx), len(nowCtx))
	}
	if len(nowSearch) != len(beforeSearch) {
		t.Fatalf("mem_search size changed: %d -> %d", len(beforeSearch), len(nowSearch))
	}
	if len(nowCtx) > 5_000 || len(nowSearch) > 5_000 {
		t.Fatalf("previews not bounded: context=%d search=%d", len(nowCtx), len(nowSearch))
	}
}
