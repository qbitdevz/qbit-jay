package store

import (
	"bytes"
	"errors"
	"strings"
	"sync"
	"testing"
)

// L15: the verifier and the native review of PR #45.

func ptrStr(s string) *string { return &s }

func dedupeSaveOrg(t *testing.T, s *Store, project, org, title, content string) AddObservationResult {
	t.Helper()
	r, err := s.AddObservationWithResult(AddObservationParams{
		SessionID: "s-" + project, Type: "decision", Title: title, Content: content,
		Project: project, Scope: "project", Org: org, Dedupe: true,
	})
	if err != nil {
		t.Fatalf("save %q: %v", title, err)
	}
	return r
}

// twinWarm makes the window of alpha/project hold the memory that is going to
// change: a first repeat is saved and compared.
func twinWarm(t *testing.T, s *Store) (twin AddObservationResult) {
	t.Helper()
	twin = dedupeSave(t, s, "alpha", "project", "decision", "Webhook delivery policy", twinHook, "")
	dedupeSave(t, s, "alpha", "project", "decision", "Backups", twinBackup, "")
	first := dedupeSave(t, s, "alpha", "project", "decision", "Why callbacks are retried", twinHookOther, "")
	res, err := s.FindTwins(first.ID, TwinOptions{Project: "alpha", Scope: "project"})
	if err != nil || !hasID(twinIDs(res.Extra), twin.ID) {
		t.Fatalf("setup: twin not found: %v %v", twinIDs(res.Extra), err)
	}
	return twin
}

// D1: a memory moved to another scope after the window kept it is
// not offered to the saves of the old one.
func TestFindTwinsDoesNotOfferAMemoryMovedToAnotherScope(t *testing.T) {
	for _, tc := range []struct {
		name string
		move UpdateObservationParams
	}{
		{"scope", UpdateObservationParams{Scope: ptrStr("personal")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := twinStore(t)
			twin := twinWarm(t, s)
			if _, err := s.UpdateObservation(twin.ID, tc.move); err != nil {
				t.Fatal(err)
			}
			second := dedupeSave(t, s, "alpha", "project", "decision", "Callback retry rules", twinHookOther+" Second look.", "")
			res, err := s.FindTwins(second.ID, TwinOptions{Project: "alpha", Scope: "project"})
			if err != nil {
				t.Fatal(err)
			}
			if hasID(twinIDs(res.Extra), twin.ID) {
				t.Errorf("#%d was offered after it moved to another %s", twin.ID, tc.name)
			}
		})
	}
}

// D2: a candidate the title search lists gets the similarity of what it says
// now, not of what the window kept: a memory rewritten into something else is
// not marked.
func TestFindTwinsScoresShownCandidatesFromTheirCurrentText(t *testing.T) {
	s := twinStore(t)
	twin := twinWarm(t, s)
	other := twinBackup
	if _, err := s.UpdateObservation(twin.ID, UpdateObservationParams{Content: &other}); err != nil {
		t.Fatal(err)
	}
	second := dedupeSave(t, s, "alpha", "project", "decision", "Callback retry rules", twinHookOther+" Second look.", "")
	res, err := s.FindTwins(second.ID, TwinOptions{Project: "alpha", Scope: "project", Shown: []int64{twin.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if sim := res.Similarity[twin.ID]; sim >= TwinMarkSimilarity {
		t.Errorf("a memory rewritten into other text keeps similarity %.2f (a mark)", sim)
	}
	// and one that says the same still scores high
	same := dedupeSave(t, s, "alpha", "project", "decision", "Callback retry policy again", twinHook+" Again.", "")
	res, err = s.FindTwins(same.ID, TwinOptions{Project: "alpha", Scope: "project", Shown: []int64{second.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if sim := res.Similarity[second.ID]; sim < TwinMarkSimilarity {
		t.Errorf("an unchanged twin scores %.2f, below the mark", sim)
	}
}

// Org: content twins respect the org like the topic_key upsert does; a title
// candidate of another org is not scored (so it cannot be marked).
func TestFindTwinsRespectsOrg(t *testing.T) {
	for _, given := range []bool{false, true} {
		name := "saved memory read"
		if given {
			name = "saved memory handed over"
		}
		t.Run(name, func(t *testing.T) {
			s := twinStore(t)
			acme := dedupeSaveOrg(t, s, "alpha", "acme", "Webhook delivery policy", twinHook)
			none := dedupeSaveOrg(t, s, "alpha", "", "Webhook delivery rules", twinHook+" Plain.")
			dedupeSaveOrg(t, s, "alpha", "acme", "Backups", twinBackup)
			find := func(id int64, shown ...int64) TwinResult {
				opts := TwinOptions{Project: "alpha", Scope: "project", Shown: shown}
				if given {
					obs, err := s.GetObservation(id)
					if err != nil {
						t.Fatal(err)
					}
					opts.Saved = &TwinSaved{Title: obs.Title, Content: obs.Content, SyncID: obs.SyncID}
					if obs.Org != nil {
						opts.Saved.Org = *obs.Org
					}
				}
				r, err := s.FindTwins(id, opts)
				if err != nil {
					t.Fatal(err)
				}
				return r
			}
			repeat := dedupeSaveOrg(t, s, "alpha", "acme", "Why callbacks are retried", twinHookOther)
			res := find(repeat.ID, none.ID)
			if got := twinIDs(res.Extra); len(got) != 1 || got[0] != acme.ID {
				t.Errorf("extra %v, want only #%d (same org); #%d is of no org", got, acme.ID, none.ID)
			}
			if _, ok := res.Similarity[none.ID]; ok {
				t.Errorf("a title candidate of another org was scored (%.2f): it could be marked", res.Similarity[none.ID])
			}
			bare := dedupeSaveOrg(t, s, "alpha", "", "Why callbacks are retried too", twinHookOther+" Bare.")
			res = find(bare.ID, acme.ID)
			if hasID(twinIDs(res.Extra), acme.ID) {
				t.Errorf("a memory of org acme was offered to a save without org")
			}
			if _, ok := res.Similarity[acme.ID]; ok {
				t.Errorf("a title candidate of org acme was scored for a save without org")
			}
		})
	}
}

// R3: a failing re-read does not fail the save, says so once per kind of
// failure, and never prints a query.
func TestFindTwinsRereadFailureIsLoggedOnceAndTheSaveGoesOn(t *testing.T) {
	s := twinStore(t)
	twin := dedupeSave(t, s, "alpha", "project", "decision", "Webhook delivery policy", twinHook, "")
	dedupeSave(t, s, "alpha", "project", "decision", "Backups", twinBackup, "")
	var out bytes.Buffer
	prevOut, prevFault := twinLogOut, twinReadFault
	twinLogOut = &out
	twinReadFault = func() error { return errors.New("disk I/O error SELECT secret FROM observations") }
	t.Cleanup(func() { twinLogOut, twinReadFault = prevOut, prevFault })
	for i := 0; i < 3; i++ {
		saved := dedupeSave(t, s, "alpha", "project", "decision", "Why callbacks are retried "+string(rune('a'+i)), twinHookOther+" Round "+string(rune('a'+i)), "")
		res, err := s.FindTwins(saved.ID, TwinOptions{Project: "alpha", Scope: "project"})
		if err != nil {
			t.Fatalf("a failing re-read failed the call: %v", err)
		}
		if len(res.Extra) != 0 {
			t.Errorf("offered %v although nothing could be re-read", twinIDs(res.Extra))
		}
	}
	log := out.String()
	if strings.Count(log, "\n") != 1 || !strings.Contains(log, "FindTwins") {
		t.Errorf("want one log line for three failures, got %q", log)
	}
	if strings.Contains(log, "SELECT") || strings.Contains(log, "secret") {
		t.Errorf("the log line carries the error text or a query: %q", log)
	}
	twinReadFault = nil
	saved := dedupeSave(t, s, "alpha", "project", "decision", "Why callbacks are retried z", twinHookOther+" After.", "")
	if res, err := s.FindTwins(saved.ID, TwinOptions{Project: "alpha", Scope: "project"}); err != nil || len(res.Extra) == 0 {
		t.Errorf("after the failure stops twins are found again (#%d or its repeats): %v %v", twin.ID, twinIDs(res.Extra), err)
	}
}

// R4: a save that lands on an older row (a topic_key update) sees the rows
// between its own lookback bound and the one the window was last read from.
func TestFindTwinsForAnOlderRowSeesTheRowsBeforeTheWindowLowBound(t *testing.T) {
	prev := twinLookback
	t.Cleanup(func() { twinLookback = prev })
	twinLookback = 4
	s := twinStore(t)
	filler := func(i int) AddObservationResult {
		return dedupeSave(t, s, "alpha", "project", "decision", "Filler "+string(rune('a'+i)), twinBackup+" Filler number "+string(rune('a'+i)), "")
	}
	filler(0)
	twin := dedupeSave(t, s, "alpha", "project", "decision", "Webhook delivery policy", twinHook, "")
	filler(1)
	filler(2)
	older := filler(3)
	filler(4)
	newest := dedupeSave(t, s, "alpha", "project", "decision", "Why callbacks are retried", twinHookOther, "")
	// the newest save moves the window past the twin
	if res, err := s.FindTwins(newest.ID, TwinOptions{Project: "alpha", Scope: "project"}); err != nil || hasID(twinIDs(res.Extra), twin.ID) {
		t.Fatalf("setup: %v %v", twinIDs(res.Extra), err)
	}
	// an update lands on the older row: it now says what the twin says
	text := twinHookOther + " Older."
	if _, err := s.UpdateObservation(older.ID, UpdateObservationParams{Content: &text}); err != nil {
		t.Fatal(err)
	}
	res, err := s.FindTwins(older.ID, TwinOptions{Project: "alpha", Scope: "project"})
	if err != nil {
		t.Fatal(err)
	}
	if !hasID(twinIDs(res.Extra), twin.ID) {
		t.Errorf("the older row did not see #%d, inside its own lookback: %v", twin.ID, twinIDs(res.Extra))
	}
}

// The window keeps the same words as the whole text gives: only the start of a
// long memory is read from the database.
func TestFindTwinsWindowWordsEqualThoseOfTheWholeText(t *testing.T) {
	s := twinStore(t)
	long := twinHook + " " + strings.Repeat("é ñ ü alpha beta gamma ", 3000) + " zzzfinal"
	doc := dedupeSave(t, s, "alpha", "project", "decision", "Long document", long, "")
	repeat := dedupeSave(t, s, "alpha", "project", "decision", "Why callbacks are retried", twinHookOther, "")
	if _, err := s.FindTwins(repeat.ID, TwinOptions{Project: "alpha", Scope: "project"}); err != nil {
		t.Fatal(err)
	}
	row := s.twins.rows[doc.ID]
	if row == nil {
		t.Fatal("the long memory is not in the window")
	}
	want := twinWordsOf("Long document", long)
	if len(row.words) != len(want) {
		t.Fatalf("kept %d words, the whole text gives %d", len(row.words), len(want))
	}
	for i := range want {
		if row.words[i].Stem != want[i].Stem {
			t.Fatalf("word %d: kept %q, whole text %q", i, row.words[i].Stem, want[i].Stem)
		}
	}
}

// R1: several goroutines saving and looking for twins in several projects at
// once; run with -race to pin the locking of the shared window.
func TestFindTwinsConcurrentSavesAcrossProjects(t *testing.T) {
	s := twinStore(t)
	projects := twinProjects(t, s, 5)
	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			p := projects[g%len(projects)]
			for i := 0; i < 15; i++ {
				r, err := s.AddObservationWithResult(AddObservationParams{
					SessionID: "s-" + p, Type: "decision", Title: "Item " + string(rune('a'+g)) + string(rune('a'+i)),
					Content: twinBackup + " Round " + strings.Repeat("x", 1+i) + string(rune('a'+g)), Project: p, Scope: "project", Dedupe: true,
				})
				if err != nil {
					t.Errorf("save: %v", err)
					return
				}
				if _, err := s.FindTwins(r.ID, TwinOptions{Project: p, Scope: "project", Shown: []int64{1}}); err != nil {
					t.Errorf("FindTwins: %v", err)
					return
				}
			}
		}(g)
	}
	wg.Wait()
}
