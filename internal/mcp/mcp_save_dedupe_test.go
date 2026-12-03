package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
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

// L7: the topic_changed warning is gone, also under auto.
func TestHandleSave_NoTopicChangeWarning(t *testing.T) {
	s := newSaveDedupeMCPStore(t, store.SaveDedupeAuto)
	a := saveEnvelope(t, s, map[string]any{"title": "Timeouts", "type": "bugfix", "topic_key": "bugfix/timeouts",
		"content": "- Symptom: requests time out under load\n- Cause: the connection pool is too small\n- Fix: raise the pool to 40 connections"})
	b := saveEnvelope(t, s, map[string]any{"title": "Timeouts (index)", "type": "bugfix", "topic_key": "bugfix/timeouts",
		"content": "- Symptom: requests time out under load\n- Cause: a missing index forces a full scan\n- Fix: added an index on tenant and date"})
	if b["id"] != a["id"] {
		t.Fatalf("a same-topic_key save does not update in place: %v vs %v", b["id"], a["id"])
	}
	if _, ok := b["topic_changed"]; ok {
		t.Fatalf("topic_changed is back: %v", b["topic_changed"])
	}
	if msg, _ := b["result"].(string); strings.Contains(msg, "CONTENT CHANGED") {
		t.Fatalf("the text warns: %q", msg)
	}
}

// randomIDs are the per-row sync ids and judgment ids, random on every run.
var randomIDs = regexp.MustCompile(`(obs|rel)-[0-9a-f]{8,}`)

func deref(p *string) string {
	if p == nil {
		return "<nil>"
	}
	return *p
}

// savedRows is every live row with its history, minus the clocks.
func savedRows(t *testing.T, s *store.Store) string {
	t.Helper()
	obs, err := s.AllObservations("", "", 100)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, o := range obs {
		fmt.Fprintf(&b, "%d|%s|%s|%s|%v|%v|%d|%d\n%s\n", o.ID, o.Type, o.Title, o.Scope, deref(o.Project), deref(o.TopicKey), o.RevisionCount, o.DuplicateCount, o.Content)
		vs, _ := s.GetObservationVersions(o.ID)
		for _, v := range vs {
			fmt.Fprintf(&b, "  v%d %s\n  %s\n", v.Version, v.Title, v.Content)
		}
	}
	return b.String()
}

// L7: with the default configuration (no QBIT_JAY_SAVE_DEDUPE) mem_save answers
// and stores what upstream Engram does: every save of this sequence makes its
// own row, the texts carry no M9 line, and no M9 field exists in the envelope.
func TestHandleSave_DefaultIsUpstream(t *testing.T) {
	seq := []map[string]any{
		{"title": "Export retry limit", "content": mcpDedupeBase, "type": "decision"},
		{"title": "Retry cap of the exporter", "content": mcpDedupeBase, "type": "decision"},
		{"title": "Export retry limit (cont.)", "content": mcpDedupeNote, "type": "decision"},
		{"title": "Export job retry limit decision", "type": "decision", "content": "We decided the retry limit of the export job is 5 attempts, as the provider throttles beyond that. Applies to internal/export."},
		{"title": "Timeouts", "type": "bugfix", "topic_key": "bugfix/timeouts", "content": "- Symptom: requests time out under load\n- Cause: the connection pool is too small\n- Fix: raise the pool to 40 connections"},
		{"title": "Timeouts (index)", "type": "bugfix", "topic_key": "bugfix/timeouts", "content": "- Symptom: requests time out under load\n- Cause: a missing index forces a full scan\n- Fix: added an index on tenant and date"},
	}
	def := newSaveDedupeMCPStore(t, "")
	off := newSaveDedupeMCPStore(t, store.SaveDedupeOff)
	for i, args := range seq {
		a, b := saveEnvelope(t, def, args), saveEnvelope(t, off, args)
		for _, m := range []map[string]any{a, b} {
			delete(m, "sync_id") // random per row
			delete(m, "review_after")
		}
		ja, _ := json.Marshal(a)
		jb, _ := json.Marshal(b)
		if randomIDs.ReplaceAllString(string(ja), "$1-ID") != randomIDs.ReplaceAllString(string(jb), "$1-ID") {
			t.Fatalf("save %d: default %s, off %s", i, randomIDs.ReplaceAllString(string(ja), "$1-ID"), randomIDs.ReplaceAllString(string(jb), "$1-ID"))
		}
		for _, k := range []string{"merged"} {
			if _, ok := a[k]; ok {
				t.Errorf("save %d: field %q", i, k)
			}
		}
		if msg, _ := a["result"].(string); strings.Contains(msg, "Not a new memory") || strings.Contains(msg, "CONTENT CHANGED") || strings.Contains(msg, "LIKELY DUPLICATE") {
			t.Errorf("save %d: M9 text in %q", i, msg)
		}
		list, _ := a["candidates"].([]any)
		for _, c := range list {
			m, _ := c.(map[string]any)
			for _, k := range []string{"overlap", "likely_duplicate"} {
				if _, ok := m[k]; ok {
					t.Errorf("save %d: candidate field %q", i, k)
				}
			}
		}
	}
	// five saves make five rows; the sixth updates the fifth in place (topic_key)
	if rd, ro := savedRows(t, def), savedRows(t, off); rd != ro || strings.Count(rd, "\n  v") != 1 {
		t.Fatalf("stored rows differ or are not upstream's:\n%s\n--- off\n%s", rd, ro)
	}
	if obs, _ := def.AllObservations("", "", 100); len(obs) != 5 {
		t.Fatalf("%d rows, want 5 (one per save, the topic_key save updating in place)", len(obs))
	}
}

func TestHandleSave_OffAddsNothing(t *testing.T) {
	s := newSaveDedupeMCPStore(t, store.SaveDedupeOff)
	saveEnvelope(t, s, map[string]any{"title": "Export retry limit", "content": mcpDedupeBase, "type": "decision"})
	again := saveEnvelope(t, s, map[string]any{"title": "Retry cap of the exporter", "content": mcpDedupeBase, "type": "decision"})
	for _, k := range []string{"merged"} {
		if _, ok := again[k]; ok {
			t.Errorf("off adds %q", k)
		}
	}
	if msg, _ := again["result"].(string); strings.Contains(msg, "already stored") {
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
