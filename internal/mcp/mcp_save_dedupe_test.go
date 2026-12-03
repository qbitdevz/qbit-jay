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

// M9: the additive fields of the mem_save response, and the response without
// them when QBIT_JAY_SAVE_DEDUPE=off.

const (
	mcpDedupeBase = "We decided that the retry limit for the export job is 5 attempts, because the provider throttles beyond that. Applies to internal/export."
	mcpDedupeNote = mcpDedupeBase + " Confirmed in the review of PR #212."
)

func newSaveDedupeMCPStore(t *testing.T, mode store.SaveDedupeMode) *store.Store {
	t.Helper()
	cfg, err := store.DefaultConfig()
	if err != nil {
		t.Fatal(err)
	}
	cfg.DataDir = t.TempDir()
	cfg.SaveDedupe = mode
	s, err := store.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func saveEnvelope(t *testing.T, s *store.Store, args map[string]any) map[string]any {
	t.Helper()
	h := handleSave(s, MCPConfig{}, NewSessionActivity(10*time.Minute))
	res, err := h(context.Background(), mcppkg.CallToolRequest{Params: mcppkg.CallToolParams{Arguments: args}})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("save error: %s", callResultText(t, res))
	}
	var env map[string]any
	if err := json.Unmarshal([]byte(callResultText(t, res)), &env); err != nil {
		t.Fatal(err)
	}
	return env
}

func TestHandleSave_MergeIsReported(t *testing.T) {
	s := newSaveDedupeMCPStore(t, store.SaveDedupeAuto)
	first := saveEnvelope(t, s, map[string]any{"title": "Export retry limit", "content": mcpDedupeBase, "type": "decision"})
	if _, ok := first["merged"]; ok {
		t.Fatalf("a first save reports a merge: %v", first["merged"])
	}
	again := saveEnvelope(t, s, map[string]any{"title": "Retry cap of the exporter", "content": mcpDedupeBase, "type": "decision"})
	merged, _ := again["merged"].(map[string]any)
	if merged == nil || merged["kind"] != "same_content" || merged["id"] != first["id"] || again["id"] != first["id"] {
		t.Fatalf("merged = %v id %v, want same_content into %v", again["merged"], again["id"], first["id"])
	}
	if msg, _ := again["result"].(string); !strings.Contains(msg, "already stored as memory #") {
		t.Fatalf("the text does not say the save joined a memory: %q", msg)
	}
	ext := saveEnvelope(t, s, map[string]any{"title": "Export retry limit (cont.)", "content": mcpDedupeNote, "type": "decision"})
	if m, _ := ext["merged"].(map[string]any); m == nil || m["kind"] != "extends" {
		t.Fatalf("extension = %v", ext["merged"])
	}
}

func TestHandleSave_TopicChangeWarning(t *testing.T) {
	s := newSaveDedupeMCPStore(t, store.SaveDedupeAuto)
	a := saveEnvelope(t, s, map[string]any{"title": "Timeouts", "type": "bugfix", "topic_key": "bugfix/timeouts",
		"content": "- Symptom: requests time out under load\n- Cause: the connection pool is too small\n- Fix: raise the pool to 40 connections"})
	if _, ok := a["topic_changed"]; ok {
		t.Fatal("a first save warns")
	}
	b := saveEnvelope(t, s, map[string]any{"title": "Timeouts (index)", "type": "bugfix", "topic_key": "bugfix/timeouts",
		"content": "- Symptom: requests time out under load\n- Cause: a missing index forces a full scan\n- Fix: added an index on tenant and date"})
	if b["id"] != a["id"] {
		t.Fatalf("a same-topic_key save does not update in place: %v vs %v", b["id"], a["id"])
	}
	changed, _ := b["topic_changed"].(map[string]any)
	if changed == nil || changed["previous_version"] != float64(1) {
		t.Fatalf("topic_changed = %v", b["topic_changed"])
	}
	msg, _ := b["result"].(string)
	if !strings.Contains(msg, "CONTENT CHANGED") || !strings.Contains(msg, "include_history") {
		t.Fatalf("the text does not warn or say where the old version is: %q", msg)
	}
}

func TestHandleSave_OffAddsNothing(t *testing.T) {
	s := newSaveDedupeMCPStore(t, store.SaveDedupeOff)
	saveEnvelope(t, s, map[string]any{"title": "Export retry limit", "content": mcpDedupeBase, "type": "decision"})
	again := saveEnvelope(t, s, map[string]any{"title": "Retry cap of the exporter", "content": mcpDedupeBase, "type": "decision"})
	for _, k := range []string{"merged", "topic_changed"} {
		if _, ok := again[k]; ok {
			t.Errorf("off adds %q", k)
		}
	}
	if msg, _ := again["result"].(string); strings.Contains(msg, "already stored") || strings.Contains(msg, "CONTENT CHANGED") {
		t.Errorf("off changes the text: %q", msg)
	}
}

func candidateEntry(t *testing.T, env map[string]any, id any) map[string]any {
	t.Helper()
	list, _ := env["candidates"].([]any)
	for _, c := range list {
		if m, _ := c.(map[string]any); m != nil && m["id"] == id {
			return m
		}
	}
	t.Fatalf("no candidate %v in %v", id, env["candidates"])
	return nil
}

func TestHandleSave_CandidatesAreMarkedWhenTheyLookLikeTheSave(t *testing.T) {
	s := newSaveDedupeMCPStore(t, store.SaveDedupeAuto)
	same := saveEnvelope(t, s, map[string]any{"title": "Export job retry limit", "type": "decision",
		"content": "We decided the retry limit of the export job is 5 attempts because the provider throttles beyond that. Applies to internal/export."})
	other := saveEnvelope(t, s, map[string]any{"title": "Export job retention", "type": "decision",
		"content": "Finished exports are kept for 30 days and then deleted by the nightly cleanup. Applies to internal/cleanup."})
	// the same facts in other words: not a repeat of either text, so it is saved and its candidates are marked
	got := saveEnvelope(t, s, map[string]any{"title": "Export job retry limit decision", "type": "decision",
		"content": "We decided the retry limit of the export job is 5 attempts, as the provider throttles beyond that. Applies to internal/export."})
	if _, merged := got["merged"]; merged {
		t.Fatalf("a changed word was merged: %v", got["merged"])
	}
	c := candidateEntry(t, got, same["id"])
	if c["likely_duplicate"] != true {
		t.Errorf("the near copy is not marked: %v", c)
	}
	if o, ok := c["overlap"].(float64); !ok || o < 0.8 {
		t.Errorf("overlap = %v", c["overlap"])
	}
	if msg, _ := got["result"].(string); !strings.Contains(msg, "LIKELY DUPLICATE") {
		t.Errorf("the text does not point at the likely duplicate: %q", msg)
	}
	if o, ok := got["candidates"].([]any); ok {
		for _, e := range o {
			if m, _ := e.(map[string]any); m != nil && m["id"] == other["id"] && m["likely_duplicate"] == true {
				t.Errorf("an unrelated memory is marked: %v", m)
			}
		}
	}
}

func TestHandleSave_OffDoesNotMarkCandidates(t *testing.T) {
	s := newSaveDedupeMCPStore(t, store.SaveDedupeOff)
	first := saveEnvelope(t, s, map[string]any{"title": "Export job retry limit", "type": "decision",
		"content": "We decided the retry limit of the export job is 5 attempts because the provider throttles beyond that. Applies to internal/export."})
	got := saveEnvelope(t, s, map[string]any{"title": "Export job retry limit decision", "type": "decision",
		"content": "We decided the retry limit of the export job is 5 attempts, as the provider throttles beyond that. Applies to internal/export."})
	c := candidateEntry(t, got, first["id"])
	if _, ok := c["likely_duplicate"]; ok {
		t.Errorf("off marks a candidate: %v", c)
	}
	if _, ok := c["overlap"]; ok {
		t.Errorf("off adds overlap: %v", c)
	}
}
