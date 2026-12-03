package mcp

import (
	"strings"
	"testing"

	"github.com/qbitdevz/qbit-jay/internal/store"
)

// M9 T4: mem_save shows the agent the memory that its save probably repeats,
// found by what it says (other title, other wording, other language), marked
// likely_duplicate when it is close. Nothing is merged; the fields are additive.

const (
	mcpTwinHook      = "Outbound webhooks are retried 7 times with exponential backoff, the first retry after 30 seconds, because customer endpoints are often down while they deploy. Code: internal/webhooks/dispatcher.go"
	mcpTwinHookOther = "Outbound webhook callbacks to customer endpoints are retried 7 times with exponential backoff, the first retry after 30 seconds, since those endpoints are often down while they deploy. See internal/webhooks/dispatcher.go"
	mcpTwinBackup    = "Nightly backups run at 02:00 UTC and keep the last 14 snapshots in the archive bucket; older ones are pruned by the lifecycle rule. Config in deploy/backup.yaml"
	mcpTwinSessionEN = "Session cookies expire after 12 hours of inactivity; the refresh endpoint rotates the token and the server clears the cache. Implemented in internal/auth/session.go"
	mcpTwinSessionES = "La sesión caduca tras 12 horas de inactividad; el endpoint de refresco rota el token y el servidor limpia la caché. Implementado en internal/auth/session.go"
)

func TestHandleSave_ShowsTheTwinMemoryUnderAnotherTitle(t *testing.T) {
	for _, mode := range []store.SaveDedupeMode{store.SaveDedupeCandidates, store.SaveDedupeAuto} {
		t.Run(string(mode), func(t *testing.T) {
			s := newSaveDedupeMCPStore(t, mode)
			twin := saveEnvelope(t, s, map[string]any{"title": "Webhook delivery policy", "type": "decision", "content": mcpTwinHook})
			other := saveEnvelope(t, s, map[string]any{"title": "Backups", "type": "decision", "content": mcpTwinBackup})
			got := saveEnvelope(t, s, map[string]any{"title": "Why callbacks are retried", "type": "decision", "content": mcpTwinHookOther})
			if _, merged := got["merged"]; merged || got["id"] == twin["id"] {
				t.Fatalf("the repeat was merged: %v", got)
			}
			c := candidateEntry(t, got, twin["id"])
			if c["likely_duplicate"] != true {
				t.Errorf("the twin is not marked: %v", c)
			}
			if sim, ok := c["similarity"].(float64); !ok || sim < store.TwinMarkSimilarity || sim > 1 {
				t.Errorf("similarity = %v", c["similarity"])
			}
			if c["judgment_id"] == "" || c["judgment_id"] == nil {
				t.Errorf("the twin cannot be judged: %v", c)
			}
			if got["judgment_required"] != true || got["judgment_id"] != c["judgment_id"] {
				t.Errorf("the marked twin is not the first thing to judge: judgment_id %v, twin %v", got["judgment_id"], c["judgment_id"])
			}
			if msg, _ := got["result"].(string); !strings.Contains(msg, "LIKELY DUPLICATE") || !strings.Contains(msg, "Webhook delivery policy") {
				t.Errorf("the text does not point at the twin: %q", msg)
			}
			if cs, _ := got["candidates"].([]any); cs != nil {
				for _, e := range cs {
					if m, _ := e.(map[string]any); m != nil && m["id"] == other["id"] && m["likely_duplicate"] == true {
						t.Errorf("an unrelated memory is marked: %v", m)
					}
				}
			}
			// both memories are still there: nothing was merged or rewritten
			a, err := s.GetObservation(int64(twin["id"].(float64)))
			if err != nil || a.Content != mcpTwinHook {
				t.Errorf("the twin changed: %+v %v", a, err)
			}
		})
	}
}

func TestHandleSave_ShowsTheTwinAcrossLanguages(t *testing.T) {
	s := newSaveDedupeMCPStore(t, store.SaveDedupeCandidates)
	en := saveEnvelope(t, s, map[string]any{"title": "Session cookie expiry", "type": "decision", "content": mcpTwinSessionEN})
	got := saveEnvelope(t, s, map[string]any{"title": "Caducidad de la sesión", "type": "decision", "content": mcpTwinSessionES})
	c := candidateEntry(t, got, en["id"])
	if sim, _ := c["similarity"].(float64); sim < store.TwinMinSimilarity {
		t.Errorf("the translation scored %v: %v", c["similarity"], c)
	}
}

func TestHandleSave_WithoutCandidatesModeNothingIsAdded(t *testing.T) {
	s := newSaveDedupeMCPStore(t, store.SaveDedupeOff)
	saveEnvelope(t, s, map[string]any{"title": "Webhook delivery policy", "type": "decision", "content": mcpTwinHook})
	got := saveEnvelope(t, s, map[string]any{"title": "Why callbacks are retried", "type": "decision", "content": mcpTwinHookOther})
	if cs, _ := got["candidates"].([]any); len(cs) != 0 {
		t.Errorf("off shows candidates the title lookup does not: %v", cs)
	}
	if got["judgment_required"] != false {
		t.Errorf("judgment_required = %v", got["judgment_required"])
	}
	if strings.Contains(got["result"].(string), "LIKELY DUPLICATE") {
		t.Errorf("off marks a likely duplicate: %q", got["result"])
	}
}

func TestHandleSave_CandidatesModeLeavesTitleCandidatesAndFieldsAlone(t *testing.T) {
	// the same save with the lookup off and on: the candidates of the title
	// lookup are all still there, with the fields they had
	run := func(mode store.SaveDedupeMode) map[string]any {
		s := newSaveDedupeMCPStore(t, mode)
		saveEnvelope(t, s, map[string]any{"title": "Export job retry limit", "type": "decision", "content": mcpDedupeBase})
		saveEnvelope(t, s, map[string]any{"title": "Export job retention", "type": "decision", "content": "Finished exports are kept for 30 days and then deleted by the nightly cleanup. Applies to internal/cleanup."})
		return saveEnvelope(t, s, map[string]any{"title": "Export job retry limit review", "type": "decision", "content": "Review of the export job: nothing else to change today."})
	}
	off, on := run(store.SaveDedupeOff), run(store.SaveDedupeCandidates)
	offC, _ := off["candidates"].([]any)
	onC, _ := on["candidates"].([]any)
	if len(offC) == 0 {
		t.Fatal("setup: the title lookup found nothing")
	}
	for _, e := range offC {
		o := e.(map[string]any)
		found := false
		for _, f := range onC {
			n := f.(map[string]any)
			if n["title"] == o["title"] {
				found = true
				for k := range o {
					if k != "id" && k != "sync_id" && k != "judgment_id" && n[k] != o[k] {
						t.Errorf("field %q of %q changed: %v -> %v", k, o["title"], o[k], n[k])
					}
				}
			}
		}
		if !found {
			t.Errorf("candidate %q disappeared", o["title"])
		}
	}
}
