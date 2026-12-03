package store

import (
	"strings"
	"testing"
)

// M9 T4: after a save, the memories of the same project and scope that say the
// same thing in other words (or in the other language) are found by what they
// say, not only by their title. Nothing is merged and nothing stored changes:
// the agent is shown the candidates.

const (
	twinHook      = "Outbound webhooks are retried 7 times with exponential backoff, the first retry after 30 seconds, because customer endpoints are often down while they deploy. Code: internal/webhooks/dispatcher.go"
	twinHookOther = "Outbound webhook callbacks to customer endpoints are retried 7 times with exponential backoff, the first retry after 30 seconds, since those endpoints are often down while they deploy. See internal/webhooks/dispatcher.go"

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
	build := func() (s *Store, oldID, savedID int64) {
		s = twinStore(t)
		old := dedupeSave(t, s, "alpha", "project", "decision", "Webhook delivery policy", twinHook, "")
		for i := 0; i < 5; i++ {
			dedupeSave(t, s, "alpha", "project", "decision", "Filler "+string(rune('a'+i)), twinBackup+" Filler number "+string(rune('a'+i)), "")
		}
		saved := dedupeSave(t, s, "alpha", "project", "decision", "Why callbacks are retried", twinHookOther, "")
		return s, old.ID, saved.ID
	}
	find := func(s *Store, id int64) []int64 {
		res, err := s.FindTwins(id, TwinOptions{Project: "alpha", Scope: "project"})
		if err != nil {
			t.Fatal(err)
		}
		return twinIDs(res.Extra)
	}
	// the lookback is by row id: a memory further back than twinLookback rows is not searched
	prev := twinLookback
	t.Cleanup(func() { twinLookback = prev })
	twinLookback = 3
	s, oldID, savedID := build()
	if hasID(find(s, savedID), oldID) {
		t.Error("a memory older than the lookback was searched")
	}
	twinLookback = prev
	s, oldID, savedID = build()
	if got := find(s, savedID); !hasID(got, oldID) {
		t.Errorf("with the default lookback the twin is not found: %v", got)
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

// The words of the recent memories are kept between saves: what changed after
// they were kept must not be offered as it was.
func TestFindTwinsReadsAgainWhatItOffers(t *testing.T) {
	s := twinStore(t)
	old := dedupeSave(t, s, "alpha", "project", "decision", "Webhook delivery policy", twinHook, "")
	gone := dedupeSave(t, s, "alpha", "project", "decision", "Webhook delivery policy copy", twinHook+" Copy.", "")
	first := dedupeSave(t, s, "alpha", "project", "decision", "Why callbacks are retried", twinHookOther, "")
	if res, err := s.FindTwins(first.ID, TwinOptions{Project: "alpha", Scope: "project"}); err != nil || len(res.Extra) != TwinMaxExtra {
		t.Fatalf("setup: %v %v", twinIDs(res.Extra), err)
	}
	// both are kept now; one is deleted and the other rewritten into something else
	if err := s.DeleteObservation(gone.ID, false); err != nil {
		t.Fatal(err)
	}
	other := twinBackup
	if _, err := s.UpdateObservation(old.ID, UpdateObservationParams{Content: &other}); err != nil {
		t.Fatal(err)
	}
	second := dedupeSave(t, s, "alpha", "project", "decision", "Callback retry rules", twinHookOther+" Second look.", "")
	res, err := s.FindTwins(second.ID, TwinOptions{Project: "alpha", Scope: "project"})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{old.ID, gone.ID} {
		if hasID(twinIDs(res.Extra), id) {
			t.Errorf("#%d was offered after it was deleted or rewritten", id)
		}
	}
	if !hasID(twinIDs(res.Extra), first.ID) {
		t.Errorf("the save made since is not found: %v", twinIDs(res.Extra))
	}
}

// A save that lands on an older row (a topic_key update) is compared with the
// rows before it only, whatever the store has kept from later saves.
func TestFindTwinsForAnOlderRowIgnoresNewerOnes(t *testing.T) {
	s := twinStore(t)
	older := dedupeSave(t, s, "alpha", "project", "decision", "Webhook delivery policy", twinHook, "")
	newer := dedupeSave(t, s, "alpha", "project", "decision", "Why callbacks are retried", twinHookOther, "")
	later := dedupeSave(t, s, "alpha", "project", "decision", "Backups", twinBackup, "")
	if _, err := s.FindTwins(later.ID, TwinOptions{Project: "alpha", Scope: "project"}); err != nil { // keeps both rows, relates neither
		t.Fatal(err)
	}
	_ = newer
	res, err := s.FindTwins(older.ID, TwinOptions{Project: "alpha", Scope: "project"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Extra) != 0 {
		t.Errorf("the oldest row was offered a later one: %v", twinIDs(res.Extra))
	}
}

// Only the start of a long text is compared (a document topic can be 50,000
// characters); the cut never splits a character.
func TestTwinWordsOfLongTextUsesItsStart(t *testing.T) {
	long := strings.Repeat("alpha beta gamma ", 400) + strings.Repeat("é", 3000) + " zzzfinal"
	for _, w := range twinWordsOf("title", long) {
		if strings.HasPrefix(w.Stem, "zzzfinal") {
			t.Fatalf("a word past the first %d bytes was read: %q", twinMaxChars, w.Stem)
		}
	}
	for i := 0; i < 4; i++ { // the limit falls inside a two-byte character for one of these
		text := strings.Repeat("a", twinMaxChars-2+i) + strings.Repeat("é", 20)
		_ = twinWordsOf("title", text)
	}
	if got := twinWordsOf("title", "short text with a few words"); len(got) < 4 {
		t.Errorf("a short text lost words: %v", got)
	}
}

// twinProjects creates sessions for n more projects (p0, p1, ...).
func twinProjects(t *testing.T, s *Store, n int) []string {
	t.Helper()
	out := make([]string, n)
	for i := range out {
		out[i] = "p" + string(rune('0'+i))
		if err := s.CreateSession("s-"+out[i], out[i], "/tmp/"+out[i]); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// An agent that works in many projects at once (the M11 workload has six) must
// not make the store read the same rows again and again: every row of the
// window is read from the database once, whatever the number of projects.
func TestFindTwinsReadsEachRowOnceWhateverTheNumberOfProjects(t *testing.T) {
	s := twinStore(t)
	projects := twinProjects(t, s, 9) // more than the old cap of four windows
	saved := 0
	for i := 0; i < 90; i++ {
		p := projects[i%len(projects)]
		r := dedupeSave(t, s, p, "project", "decision", "Item "+string(rune('a'+i%26))+string(rune('a'+i/26)),
			twinBackup+" Distinct number "+strings.Repeat("x", 1+i%7)+string(rune('a'+i%26)), "")
		saved++
		if _, err := s.FindTwins(r.ID, TwinOptions{Project: p, Scope: "project"}); err != nil {
			t.Fatal(err)
		}
	}
	if got := s.twins.read; got > int64(saved) {
		t.Errorf("%d rows were read from the database for %d saved memories: windows were rebuilt", got, saved)
	}
}

// The window is shared by every project, so a twin is only ever one of the
// saved memory's own project and scope, and it is found among the rows of
// other projects saved in between.
func TestFindTwinsStaysInItsOwnProjectAndScopeAmongMany(t *testing.T) {
	s := twinStore(t)
	projects := twinProjects(t, s, 6)
	twin := dedupeSave(t, s, projects[0], "project", "decision", "Webhook delivery policy", twinHook, "")
	otherProject := dedupeSave(t, s, projects[1], "project", "decision", "Webhook delivery policy", twinHook, "")
	otherScope := dedupeSave(t, s, projects[0], "personal", "decision", "Webhook delivery policy", twinHook, "")
	for i := 0; i < 20; i++ { // other projects save in between
		p := projects[2+i%4]
		r := dedupeSave(t, s, p, "project", "decision", "Backups "+string(rune('a'+i)), twinBackup+" Copy "+string(rune('a'+i)), "")
		if _, err := s.FindTwins(r.ID, TwinOptions{Project: p, Scope: "project"}); err != nil {
			t.Fatal(err)
		}
	}
	saved := dedupeSave(t, s, projects[0], "project", "decision", "Why callbacks are retried", twinHookOther, "")
	res, err := s.FindTwins(saved.ID, TwinOptions{Project: projects[0], Scope: "project"})
	if err != nil {
		t.Fatal(err)
	}
	if got := twinIDs(res.Extra); len(got) != 1 || got[0] != twin.ID {
		t.Errorf("extra candidates %v, want only #%d (not #%d of another project, nor #%d of another scope)", got, twin.ID, otherProject.ID, otherScope.ID)
	}
}

// A caller that has the saved memory already hands it over; the answer is the
// one FindTwins gives after reading it.
func TestFindTwinsGivenTheSavedMemoryAnswersAsWhenItReadsIt(t *testing.T) {
	run := func(give bool) (TwinResult, int64) {
		s := twinStore(t)
		old := dedupeSave(t, s, "alpha", "project", "decision", "Webhook delivery policy", twinHook, "")
		dedupeSave(t, s, "alpha", "project", "decision", "Backups", twinBackup, "")
		saved := dedupeSave(t, s, "alpha", "project", "decision", "Why callbacks are retried", twinHookOther, "")
		opts := TwinOptions{Project: "alpha", Scope: "project"}
		if give {
			obs, err := s.GetObservation(saved.ID)
			if err != nil {
				t.Fatal(err)
			}
			opts.Saved = &TwinSaved{Title: obs.Title, Content: obs.Content, SyncID: obs.SyncID}
		}
		res, err := s.FindTwins(saved.ID, opts)
		if err != nil {
			t.Fatal(err)
		}
		return res, old.ID
	}
	read, oldID := run(false)
	given, _ := run(true)
	if len(read.Extra) != 1 || read.Extra[0].ID != oldID {
		t.Fatalf("setup: extra %v, want only #%d", twinIDs(read.Extra), oldID)
	}
	if len(given.Extra) != 1 || given.Extra[0].ID != oldID || given.Extra[0].Similarity != read.Extra[0].Similarity || given.Extra[0].JudgmentID == "" {
		t.Errorf("with the saved memory given: %+v, want #%d at %v", given.Extra, oldID, read.Extra[0].Similarity)
	}
}
