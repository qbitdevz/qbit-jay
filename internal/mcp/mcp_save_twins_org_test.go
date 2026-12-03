package mcp

import (
	"testing"

	"github.com/qbitdevz/qbit-jay/internal/store"
)

// L15: the title search ignores org (as upstream does), so a candidate of
// another org is still listed, but it is never marked likely_duplicate and gets
// no content similarity; a candidate of the same org is marked as before.
func TestHandleSave_TitleCandidateOfAnotherOrgIsNeverMarked(t *testing.T) {
	const text = "We decided the retry limit of the export job is 5 attempts because the provider throttles beyond that. Applies to internal/export."
	for _, mode := range []store.SaveDedupeMode{store.SaveDedupeCandidates, store.SaveDedupeAuto} {
		t.Run(string(mode), func(t *testing.T) {
			s := newSaveDedupeMCPStore(t, mode)
			acme := saveEnvelope(t, s, map[string]any{"title": "Export job retry limit", "type": "decision", "org": "acme", "content": text})
			// same words, another org
			other := saveEnvelope(t, s, map[string]any{"title": "Export job retry limit decision", "type": "decision", "org": "globex", "content": text + " Reviewed."})
			c := candidateEntry(t, other, acme["id"])
			if _, ok := c["likely_duplicate"]; ok {
				t.Errorf("a candidate of another org is marked: %v", c)
			}
			if _, ok := c["similarity"]; ok {
				t.Errorf("a candidate of another org has a content similarity: %v", c)
			}
			if _, ok := c["overlap"]; ok {
				t.Errorf("a candidate of another org has an overlap: %v", c)
			}
			// the same org is still marked
			same := saveEnvelope(t, s, map[string]any{"title": "Export job retry limit again", "type": "decision", "org": "acme", "content": "We decided the retry limit of the export job is 5 attempts, as the provider throttles beyond that. Applies to internal/export."})
			if c := candidateEntry(t, same, acme["id"]); c["likely_duplicate"] != true {
				t.Errorf("the same org is not marked: %v", c)
			}
		})
	}
}
