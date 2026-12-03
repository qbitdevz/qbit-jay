package store

import (
	"testing"
)

// M9 T4: after a save, the memories of the same project and scope that say the
// same thing in other words (or in the other language) are found by what they
// say, not only by their title. Nothing is merged and nothing stored changes:
// the agent is shown the candidates.

const (
	twinHook      = "Outbound webhooks are retried 7 times with exponential backoff, the first retry after 30 seconds, because customer endpoints are often down while they deploy. Code: internal/webhooks/dispatcher.go"
	twinHookOther = "Callbacks to customer endpoints are retried 7 times with exponential backoff, first retry after 30 seconds, since those endpoints go down during their own deploys. See internal/webhooks/dispatcher.go"

	twinSessionEN = "Session cookies expire after 12 hours of inactivity; the refresh endpoint rotates the token and the server clears the cache. Implemented in internal/auth/session.go"
	twinSessionES = "La sesión caduca tras 12 horas de inactividad; el endpoint de refresco rota el token y el servidor limpia la caché. Implementado en internal/auth/session.go"

	twinBackup = "Nightly backups run at 02:00 UTC and keep the last 14 snapshots in the archive bucket; older ones are pruned by the lifecycle rule. Config in deploy/backup.yaml"
)

func twinStore(t *testing.T) *Store {
	t.Helper()
	return newDedupeStore(t, SaveDedupeOff)
}

func twinIDs(c []Candidate) []int64 {
	out := make([]int64, len(c))
	for i := range c {
		out[i] = c[i].ID
	}
	return out
}

func hasID(ids []int64, id int64) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

func TestFindTwinsFindsTheSameMemoryUnderAnotherTitleAndWording(t *testing.T) {
	s := twinStore(t)
	old := dedupeSave(t, s, "alpha", "project", "decision", "Webhook delivery policy", twinHook, "")
	dedupeSave(t, s, "alpha", "project", "decision", "Backups", twinBackup, "")
	saved := dedupeSave(t, s, "alpha", "project", "decision", "Why callbacks are retried", twinHookOther, "")
	if saved.ID == old.ID {
		t.Fatal("the repeat was merged by upstream; the test needs two rows")
	}
	res, err := s.FindTwins(saved.ID, TwinOptions{Project: "alpha", Scope: "project"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Extra) != 1 || res.Extra[0].ID != old.ID {
		t.Fatalf("extra candidates %v, want only #%d", twinIDs(res.Extra), old.ID)
	}
	c := res.Extra[0]
	if c.Similarity < TwinMarkSimilarity {
		t.Errorf("a near copy scored %.2f, below the mark %.2f", c.Similarity, TwinMarkSimilarity)
	}
	if c.JudgmentID == "" || c.SyncID == "" || c.Title != "Webhook delivery policy" {
		t.Errorf("candidate not usable by mem_judge: %+v", c)
	}
}

func TestFindTwinsTranslatesBothWays(t *testing.T) {
	for _, tc := range []struct {
		name, oldText, newText string
	}{
		{"spanish save, english memory", twinSessionEN, twinSessionES},
		{"english save, spanish memory", twinSessionES, twinSessionEN},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := twinStore(t)
			old := dedupeSave(t, s, "alpha", "project", "decision", "Zzz one", tc.oldText, "")
			saved := dedupeSave(t, s, "alpha", "project", "decision", "Yyy other title", tc.newText, "")
			res, err := s.FindTwins(saved.ID, TwinOptions{Project: "alpha", Scope: "project"})
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Extra) != 1 || res.Extra[0].ID != old.ID {
				t.Fatalf("extra candidates %v, want #%d", twinIDs(res.Extra), old.ID)
			}
		})
	}
}

func TestFindTwinsIgnoresWhatIsNotTheSameMemory(t *testing.T) {
	s := twinStore(t)
	backup := dedupeSave(t, s, "alpha", "project", "decision", "Backups", twinBackup, "")
	otherProject := dedupeSave(t, s, "beta", "project", "decision", "Webhook policy", twinHook, "")
	personal := dedupeSave(t, s, "alpha", "personal", "decision", "Webhook policy", twinHook, "")
	gone := dedupeSave(t, s, "alpha", "project", "decision", "Webhook policy (old)", twinHook, "")
	if err := s.DeleteObservation(gone.ID, false); err != nil {
		t.Fatal(err)
	}
	saved := dedupeSave(t, s, "alpha", "project", "decision", "Why callbacks are retried", twinHookOther, "")
	res, err := s.FindTwins(saved.ID, TwinOptions{Project: "alpha", Scope: "project"})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{backup.ID, otherProject.ID, personal.ID, gone.ID} {
		if hasID(twinIDs(res.Extra), id) {
			t.Errorf("memory #%d is not the same memory and was offered", id)
		}
	}
}

func TestFindTwinsDoesNotRepeatWhatTheAgentAlreadySeesButScoresIt(t *testing.T) {
	s := twinStore(t)
	old := dedupeSave(t, s, "alpha", "project", "decision", "Webhook delivery policy", twinHook, "")
	backup := dedupeSave(t, s, "alpha", "project", "decision", "Backups", twinBackup, "")
	saved := dedupeSave(t, s, "alpha", "project", "decision", "Why callbacks are retried", twinHookOther, "")
	res, err := s.FindTwins(saved.ID, TwinOptions{Project: "alpha", Scope: "project", Shown: []int64{old.ID, backup.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Extra) != 0 {
		t.Errorf("shown candidates offered again: %v", twinIDs(res.Extra))
	}
	if got := res.Similarity[old.ID]; got < TwinMarkSimilarity {
		t.Errorf("the shown twin scored %.2f", got)
	}
	if got := res.Similarity[backup.ID]; got >= TwinMinSimilarity {
		t.Errorf("an unrelated shown memory scored %.2f", got)
	}
}

func TestFindTwinsOffersAtMostTwoAndOnlyAddsPendingRelations(t *testing.T) {
	s := twinStore(t)
	for i, title := range []string{"Policy A", "Policy B", "Policy C", "Policy D"} {
		dedupeSave(t, s, "alpha", "project", "decision", title, twinHook+" Variant "+string(rune('a'+i)), "")
	}
	saved := dedupeSave(t, s, "alpha", "project", "decision", "Why callbacks are retried", twinHookOther, "")
	before := countLive(t, s)
	var contents string
	if err := s.db.QueryRow(`SELECT group_concat(title || content, '|') FROM (SELECT title, content FROM observations ORDER BY id)`).Scan(&contents); err != nil {
		t.Fatal(err)
	}
	res, err := s.FindTwins(saved.ID, TwinOptions{Project: "alpha", Scope: "project"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Extra) != TwinMaxExtra {
		t.Fatalf("%d extra candidates, want the cap %d", len(res.Extra), TwinMaxExtra)
	}
	if res.Extra[0].Similarity < res.Extra[1].Similarity {
		t.Errorf("not best first: %.2f then %.2f", res.Extra[0].Similarity, res.Extra[1].Similarity)
	}
	var after string
	if err := s.db.QueryRow(`SELECT group_concat(title || content, '|') FROM (SELECT title, content FROM observations ORDER BY id)`).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if countLive(t, s) != before || after != contents {
		t.Error("looking for twins changed a stored memory")
	}
	obs, err := s.GetObservation(saved.ID)
	if err != nil {
		t.Fatal(err)
	}
	var pending int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM memory_relations WHERE judgment_status = 'pending' AND source_id = ?`, obs.SyncID).Scan(&pending); err != nil {
		t.Fatal(err)
	}
	if pending != len(res.Extra) {
		t.Errorf("%d pending relations for %d candidates", pending, len(res.Extra))
	}
}

func TestFindTwinsSkipsAPairThatWasAlreadyJudged(t *testing.T) {
	s := twinStore(t)
	old := dedupeSave(t, s, "alpha", "project", "decision", "Webhook delivery policy", twinHook, "")
	saved := dedupeSave(t, s, "alpha", "project", "decision", "Why callbacks are retried", twinHookOther, "")
	first, err := s.FindTwins(saved.ID, TwinOptions{Project: "alpha", Scope: "project"})
	if err != nil || len(first.Extra) != 1 {
		t.Fatalf("setup: %v %v", first.Extra, err)
	}
	if _, err := s.JudgeRelation(JudgeRelationParams{JudgmentID: first.Extra[0].JudgmentID, Relation: "related", MarkedByActor: "test", MarkedByKind: "agent"}); err != nil {
		t.Fatal(err)
	}
	again, err := s.FindTwins(saved.ID, TwinOptions{Project: "alpha", Scope: "project"})
	if err != nil {
		t.Fatal(err)
	}
	if hasID(twinIDs(again.Extra), old.ID) {
		t.Error("a judged pair is offered again")
	}
}

func TestFindTwinsLooksOnlyAtRecentMemories(t *testing.T) {
	s := twinStore(t)
	old := dedupeSave(t, s, "alpha", "project", "decision", "Webhook delivery policy", twinHook, "")
	for i := 0; i < 5; i++ {
		dedupeSave(t, s, "alpha", "project", "decision", "Filler "+string(rune('a'+i)), twinBackup+" Filler number "+string(rune('a'+i)), "")
	}
	saved := dedupeSave(t, s, "alpha", "project", "decision", "Why callbacks are retried", twinHookOther, "")
	// the lookback is by row id: a memory further back than twinLookback saves is not searched
	prev := twinLookback
	t.Cleanup(func() { twinLookback = prev })
	twinLookback = 3
	res, err := s.FindTwins(saved.ID, TwinOptions{Project: "alpha", Scope: "project"})
	if err != nil {
		t.Fatal(err)
	}
	if hasID(twinIDs(res.Extra), old.ID) {
		t.Error("a memory older than the lookback was searched")
	}
	twinLookback = prev
	res, err = s.FindTwins(saved.ID, TwinOptions{Project: "alpha", Scope: "project"})
	if err != nil || !hasID(twinIDs(res.Extra), old.ID) {
		t.Errorf("with the default lookback the twin is not found: %v %v", twinIDs(res.Extra), err)
	}
}

func TestFindTwinsOnAShortSaveFindsNothingAndDoesNotFail(t *testing.T) {
	s := twinStore(t)
	dedupeSave(t, s, "alpha", "project", "decision", "Webhook delivery policy", twinHook, "")
	saved := dedupeSave(t, s, "alpha", "project", "decision", "ok", "done", "")
	res, err := s.FindTwins(saved.ID, TwinOptions{Project: "alpha", Scope: "project"})
	if err != nil || len(res.Extra) != 0 {
		t.Errorf("short save: %v, %v", res.Extra, err)
	}
}
