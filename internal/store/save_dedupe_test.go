package store

import (
	"strings"
	"testing"
)

// M9 (S2): near-duplicate detection on save, inside one project and scope.
// A save is merged only when no content is lost; a topic_key save whose
// content is about something else keeps updating in place and says so.

const (
	dedupeBase = "We decided that the retry limit for the export job is 5 attempts, because the provider throttles beyond that. Applies to internal/export."
	dedupeNote = dedupeBase + " Confirmed in the review of PR #212."
)

func newDedupeStore(t *testing.T, mode SaveDedupeMode) *Store {
	t.Helper()
	cfg := mustDefaultConfig(t)
	cfg.DataDir = t.TempDir()
	cfg.SaveDedupe = mode
	s, err := New(cfg)
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	for _, p := range []string{"alpha", "beta"} {
		if err := s.CreateSession("s-"+p, p, "/tmp/"+p); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func dedupeSave(t *testing.T, s *Store, project, scope, typ, title, content, key string) AddObservationResult {
	t.Helper()
	r, err := s.AddObservationWithResult(AddObservationParams{
		SessionID: "s-" + project, Type: typ, Title: title, Content: content,
		Project: project, Scope: scope, TopicKey: key, Dedupe: true,
	})
	if err != nil {
		t.Fatalf("save %q: %v", title, err)
	}
	return r
}

func countLive(t *testing.T, s *Store) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM observations WHERE deleted_at IS NULL`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestParseSaveDedupeMode(t *testing.T) {
	for in, want := range map[string]SaveDedupeMode{
		"": SaveDedupeAuto, "auto": SaveDedupeAuto, "AUTO": SaveDedupeAuto, "weird": SaveDedupeAuto,
		"off": SaveDedupeOff, "OFF": SaveDedupeOff, " off ": SaveDedupeOff, "0": SaveDedupeOff, "false": SaveDedupeOff, "no": SaveDedupeOff,
	} {
		if got := ParseSaveDedupeMode(in); got != want {
			t.Errorf("ParseSaveDedupeMode(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSaveDedupeSameContentOtherTitleMerges(t *testing.T) {
	s := newDedupeStore(t, SaveDedupeAuto)
	first := dedupeSave(t, s, "alpha", "project", "decision", "Export retry limit", dedupeBase, "")
	again := dedupeSave(t, s, "alpha", "project", "decision", "Retry cap of the report exporter", dedupeBase, "")
	if again.ID != first.ID {
		t.Fatalf("same content under another title made row %d, want %d", again.ID, first.ID)
	}
	if again.Merge == nil || again.Merge.Kind != SaveMergeSameContent || again.Merge.ID != first.ID {
		t.Fatalf("merge = %+v, want kind %q into %d", again.Merge, SaveMergeSameContent, first.ID)
	}
	if n := countLive(t, s); n != 1 {
		t.Fatalf("%d live rows, want 1", n)
	}
	obs, _ := s.GetObservation(first.ID)
	if obs.DuplicateCount != 2 || obs.Title != "Export retry limit" {
		t.Fatalf("duplicate_count %d title %q, want 2 and the first title", obs.DuplicateCount, obs.Title)
	}
	versions, _ := s.GetObservationVersions(first.ID)
	var kept bool
	for _, v := range versions {
		kept = kept || (v.Title == "Retry cap of the report exporter" && v.Content == obs.Content)
	}
	if !kept {
		t.Fatalf("the title the second save came with is not kept in the history: %+v", versions)
	}
}

func TestSaveDedupeExtensionKeepsThePreviousVersion(t *testing.T) {
	s := newDedupeStore(t, SaveDedupeAuto)
	first := dedupeSave(t, s, "alpha", "project", "decision", "Export retry limit", dedupeBase, "")
	again := dedupeSave(t, s, "alpha", "project", "decision", "Export retry limit (cont.)", dedupeNote, "")
	if again.ID != first.ID || again.Merge == nil || again.Merge.Kind != SaveMergeExtends {
		t.Fatalf("extension: id %d merge %+v, want row %d kind %q", again.ID, again.Merge, first.ID, SaveMergeExtends)
	}
	obs, _ := s.GetObservation(first.ID)
	if obs.Content != dedupeNote || obs.Title != "Export retry limit (cont.)" || obs.RevisionCount != 2 {
		t.Fatalf("row after extension: %q %q revision %d", obs.Title, obs.Content, obs.RevisionCount)
	}
	versions, _ := s.GetObservationVersions(first.ID)
	if len(versions) != 1 || versions[0].Content != dedupeBase || versions[0].Title != "Export retry limit" {
		t.Fatalf("history = %+v, want the first title and content", versions)
	}
}

func TestSaveDedupeSubsetOnlyCountsTheRepeat(t *testing.T) {
	s := newDedupeStore(t, SaveDedupeAuto)
	first := dedupeSave(t, s, "alpha", "project", "decision", "Export retry limit", dedupeNote, "")
	again := dedupeSave(t, s, "alpha", "project", "decision", "Export retry limit", dedupeBase, "")
	if again.ID != first.ID || again.Merge == nil || again.Merge.Kind != SaveMergeContained {
		t.Fatalf("subset: id %d merge %+v, want row %d kind %q", again.ID, again.Merge, first.ID, SaveMergeContained)
	}
	obs, _ := s.GetObservation(first.ID)
	if obs.Content != dedupeNote || obs.DuplicateCount != 2 {
		t.Fatalf("row changed: %q duplicate_count %d", obs.Content, obs.DuplicateCount)
	}
}

func TestSaveDedupeNeverMergesDifferentContent(t *testing.T) {
	s := newDedupeStore(t, SaveDedupeAuto)
	dedupeSave(t, s, "alpha", "project", "decision", "Export retry limit", dedupeBase, "")
	other := "We decided that the retry limit for the import job is 9 attempts, because the queue drops messages after that. Applies to internal/import."
	r := dedupeSave(t, s, "alpha", "project", "decision", "Import retry limit", other, "")
	if r.Merge != nil || countLive(t, s) != 2 {
		t.Fatalf("different content merged: %+v, %d rows", r.Merge, countLive(t, s))
	}
	// a changed value is different content even when the words are the same
	edited := strings.Replace(dedupeBase, "5 attempts", "7 attempts", 1)
	r = dedupeSave(t, s, "alpha", "project", "decision", "Export retry limit", edited, "")
	if r.Merge != nil || countLive(t, s) != 3 {
		t.Fatalf("a changed value merged: %+v", r.Merge)
	}
}

func TestSaveDedupeStaysInsideProjectScopeAndType(t *testing.T) {
	s := newDedupeStore(t, SaveDedupeAuto)
	dedupeSave(t, s, "alpha", "project", "decision", "Export retry limit", dedupeBase, "")
	for name, r := range map[string]AddObservationResult{
		"other project": dedupeSave(t, s, "beta", "project", "decision", "Retry cap", dedupeBase, ""),
		"other scope":   dedupeSave(t, s, "alpha", "personal", "decision", "Retry cap", dedupeBase, ""),
		"other type":    dedupeSave(t, s, "alpha", "project", "bugfix", "Retry cap", dedupeBase, ""),
	} {
		if r.Merge != nil {
			t.Errorf("%s: merged %+v", name, r.Merge)
		}
	}
	if n := countLive(t, s); n != 4 {
		t.Fatalf("%d rows, want 4", n)
	}
}

func TestSaveDedupeRespectsDifferentTopicKeys(t *testing.T) {
	s := newDedupeStore(t, SaveDedupeAuto)
	dedupeSave(t, s, "alpha", "project", "decision", "Export retry limit", dedupeBase, "decision/export-retry")
	r := dedupeSave(t, s, "alpha", "project", "decision", "Retry cap", dedupeBase, "decision/other-topic")
	if r.Merge != nil || countLive(t, s) != 2 {
		t.Fatalf("two explicit topics were merged: %+v", r.Merge)
	}
	// a key against a row without one, and the other way round, is the same memory
	s2 := newDedupeStore(t, SaveDedupeAuto)
	first := dedupeSave(t, s2, "alpha", "project", "decision", "Export retry limit", dedupeBase, "")
	r = dedupeSave(t, s2, "alpha", "project", "decision", "Retry cap", dedupeBase, "decision/export-retry")
	if r.ID != first.ID || r.Merge == nil {
		t.Fatalf("a keyed repeat of an unkeyed memory was not merged: %+v", r)
	}
}

func TestSaveDedupeSizeGuards(t *testing.T) {
	s := newDedupeStore(t, SaveDedupeAuto)
	short := "retry limit is 5 attempts"
	dedupeSave(t, s, "alpha", "project", "decision", "Retry", short, "")
	if r := dedupeSave(t, s, "alpha", "project", "decision", "Retry limit", short+" for sure", ""); r.Merge != nil {
		t.Fatalf("a text under the minimum size was merged: %+v", r.Merge)
	}
	// a fragment of a long memory is a note of its own, not a repeat of it
	long := dedupeBase + " " + strings.Repeat("More background about the provider contract and its limits. ", 6)
	dedupeSave(t, s, "alpha", "project", "decision", "Export contract", long, "")
	if r := dedupeSave(t, s, "alpha", "project", "decision", "Retry fragment", dedupeBase, ""); r.Merge != nil {
		t.Fatalf("a small fragment of a long memory was merged: %+v", r.Merge)
	}
}

func TestSaveDedupeOffIsToday(t *testing.T) {
	s := newDedupeStore(t, SaveDedupeOff)
	first := dedupeSave(t, s, "alpha", "project", "decision", "Export retry limit", dedupeBase, "")
	r := dedupeSave(t, s, "alpha", "project", "decision", "Retry cap", dedupeBase, "")
	if r.ID == first.ID || r.Merge != nil || countLive(t, s) != 2 {
		t.Fatalf("off merged: %+v", r)
	}
	a := dedupeSave(t, s, "alpha", "project", "bugfix", "Cause A", "- Symptom: requests time out under load\n- Cause: the pool is too small\n- Fix: raise the pool to 40", "bugfix/t")
	b := dedupeSave(t, s, "alpha", "project", "bugfix", "Cause B", "- Symptom: requests time out under load\n- Cause: a missing index forces a full scan\n- Fix: add an index on tenant and date", "bugfix/t")
	if b.ID != a.ID || b.TopicChange != nil {
		t.Fatalf("off: id %d (want %d) topic change %+v (want none)", b.ID, a.ID, b.TopicChange)
	}
}

func TestSaveDedupeTopicKeyChangeWarns(t *testing.T) {
	s := newDedupeStore(t, SaveDedupeAuto)
	a := dedupeSave(t, s, "alpha", "project", "bugfix", "Timeouts under load", "- Symptom: requests time out under load\n- Cause: the connection pool is too small\n- Fix: raise the pool to 40 connections", "bugfix/timeouts")
	if a.TopicChange != nil {
		t.Fatalf("a first save warned: %+v", a.TopicChange)
	}
	b := dedupeSave(t, s, "alpha", "project", "bugfix", "Timeouts under load (index)", "- Symptom: requests time out under load\n- Cause: a missing index forces a full scan\n- Fix: added an index on tenant and date", "bugfix/timeouts")
	if b.ID != a.ID {
		t.Fatalf("a same-topic_key save no longer updates in place: %d vs %d", b.ID, a.ID)
	}
	if b.TopicChange == nil || b.TopicChange.PreviousVersion != 1 || b.TopicChange.Overlap >= 0.6 {
		t.Fatalf("topic change = %+v, want previous version 1 and a low overlap", b.TopicChange)
	}
	versions, _ := s.GetObservationVersions(a.ID)
	if len(versions) != 1 || !strings.Contains(versions[0].Content, "connection pool is too small") {
		t.Fatalf("the previous content is not in the history: %+v", versions)
	}
	obs, _ := s.GetObservation(a.ID)
	if !strings.Contains(obs.Content, "missing index") {
		t.Fatalf("the row does not hold the new content: %q", obs.Content)
	}
}

func TestSaveDedupeTopicKeyLegitUpdateDoesNotWarn(t *testing.T) {
	s := newDedupeStore(t, SaveDedupeAuto)
	v1 := "**What**: Set the token expiry to 91 minutes.\n**Why**: so retries do not pile up.\n**Where**: internal/payments/config.go\n**Learned**: keep this aligned with the client contract."
	v2 := "**What**: Set the token expiry to 108 minutes.\n**Why**: to cut support tickets.\n**Where**: internal/payments/config.go\n**Learned**: keep this aligned with the client contract. It was 91 minutes."
	dedupeSave(t, s, "alpha", "project", "decision", "Token expiry", v1, "decision/token-expiry")
	r := dedupeSave(t, s, "alpha", "project", "decision", "Token expiry updated", v2, "decision/token-expiry")
	if r.TopicChange != nil {
		t.Fatalf("a legitimate update warned: %+v", r.TopicChange)
	}
	r = dedupeSave(t, s, "alpha", "project", "decision", "Token expiry updated", v2, "decision/token-expiry")
	if r.TopicChange != nil {
		t.Fatalf("an identical re-save warned: %+v", r.TopicChange)
	}
}

func TestContentOverlap(t *testing.T) {
	if got := ContentOverlap("Retry limit is 5", "retry LIMIT is 5, and more words follow here"); got != 1 {
		t.Errorf("containment overlap = %v, want 1", got)
	}
	if got := ContentOverlap("alpha beta gamma delta", "epsilon zeta eta theta"); got != 0 {
		t.Errorf("disjoint overlap = %v, want 0", got)
	}
	if got := ContentOverlap("", "anything"); got != 0 {
		t.Errorf("empty overlap = %v, want 0", got)
	}
}

func TestSaveDedupeIgnoresPunctuationNotWords(t *testing.T) {
	s := newDedupeStore(t, SaveDedupeAuto)
	first := dedupeSave(t, s, "alpha", "project", "bugfix", "Index fix", "Root cause: a missing index forces a full scan. We applied: an index on tenant and date; the timeouts stopped.", "")
	again := dedupeSave(t, s, "alpha", "project", "bugfix", "Index fix", "Root cause: a missing index forces a full scan. We applied: an index on tenant and date; the timeouts stopped (see PR #116)", "")
	if again.ID != first.ID || again.Merge == nil || again.Merge.Kind != SaveMergeExtends {
		t.Fatalf("a note after the last word, with other punctuation, was not an extension: %+v", again)
	}
	// a changed word is a different text
	changed := dedupeSave(t, s, "alpha", "project", "bugfix", "Index fix", "Root cause: a missing index forces a full scan. We applied: an index on tenant only; the timeouts stopped (see PR #116)", "")
	if changed.Merge != nil {
		t.Fatalf("a changed word merged: %+v", changed.Merge)
	}
}

func TestSameTopicFamily(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"decision/auth-limit", "decision/auth-limit", true},
		{"decision/auth-limit", "decision/auth-limit-v2", true},
		{"decision/auth-limit-v2", "decision/auth-limit-v3", true},
		{"decision/auth-limit", "decision/auth-timeout", false},
		{"decision/auth", "decision/auth-limit", false},
		{"decision/auth-v2x", "decision/auth", false},
	} {
		if got := sameTopicFamily(c.a, c.b); got != c.want {
			t.Errorf("sameTopicFamily(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestSaveDedupeKeyedExtensionOfAnUnkeyedMemory(t *testing.T) {
	s := newDedupeStore(t, SaveDedupeAuto)
	first := dedupeSave(t, s, "alpha", "project", "decision", "Export retry limit", dedupeBase, "")
	again := dedupeSave(t, s, "alpha", "project", "decision", "Export retry limit", dedupeNote, "decision/export-retry")
	if again.ID != first.ID || again.Merge == nil || again.Merge.Kind != SaveMergeExtends {
		t.Fatalf("a keyed note on an unkeyed memory: %+v", again)
	}
	// but not a text over the ordinary limit, which only a document topic may hold
	s.cfg.MaxObservationLength = 100
	long := dedupeNote + " " + strings.Repeat("and more words ", 20)
	r := dedupeSave(t, s, "alpha", "project", "decision", "Export retry limit", long, "decision/export-retry-2")
	if r.Merge != nil && r.Merge.Kind == SaveMergeExtends && r.ID == first.ID {
		t.Fatalf("a text over the limit moved into an unkeyed memory")
	}
}

const (
	reviseOld = "We decided that worker concurrency for the upload pipeline is 6 workers, 12 per host at most, to avoid hammering the database. Applies to internal/upload."
	reviseNew = "We decided that worker concurrency for the upload pipeline is 14 workers, 12 per host at most, to match the client contract. Applies to internal/upload. Previously it was 6 workers."
)

func TestSaveDedupeRevisionQuotingThePreviousValue(t *testing.T) {
	s := newDedupeStore(t, SaveDedupeAuto)
	// the numbers are the two-digit-or-longer ones: 12 is in both texts, 14 is new, 6 is a single digit
	first := dedupeSave(t, s, "alpha", "project", "decision", "Upload concurrency", reviseOld, "")
	r := dedupeSave(t, s, "alpha", "project", "decision", "Upload concurrency, new value", reviseNew, "")
	if r.ID != first.ID || r.Merge == nil || r.Merge.Kind != SaveMergeRevises {
		t.Fatalf("a revision that repeats the old numbers and adds one: %+v", r)
	}
	obs, _ := s.GetObservation(first.ID)
	versions, _ := s.GetObservationVersions(first.ID)
	if obs.Content != reviseNew || len(versions) != 1 || versions[0].Content != reviseOld {
		t.Fatalf("row %q, history %+v: the replaced text must be in the history", obs.Content, versions)
	}
}

func TestSaveDedupeRevisionNeedsEveryOldNumberAndANewOne(t *testing.T) {
	for name, tc := range map[string]struct{ old, new string }{
		"another subject, another value": {
			"We decided that the retry limit for client Acme is 25 attempts, because their API throttles beyond that. Applies to internal/export.",
			"We decided that the retry limit for client Globex is 40 attempts, because their API throttles beyond that. Applies to internal/export."},
		"an old number is missing": {
			"We decided that the retry limit for the export job is 25 attempts and the backoff is 30 seconds. Applies to internal/export.",
			"We decided that the retry limit for the export job is 40 attempts and the delay is 90 seconds. Applies to internal/export."},
		"no new number": {
			"We decided that the retry limit for the export job is 25 attempts, because the provider throttles. Applies to internal/export.",
			"We chose that the retry limit for the export job stays at 25 attempts, because the provider throttles. Applies to internal/export, see the runbook."},
		"too different": {
			"The retry limit for the export job is 25 attempts, because the provider throttles beyond that.",
			"Rotate the signing keys of the billing service every 25 days; the old key stays valid for 40 more days after rotation."},
	} {
		s := newDedupeStore(t, SaveDedupeAuto)
		dedupeSave(t, s, "alpha", "project", "decision", "Old", tc.old, "")
		if r := dedupeSave(t, s, "alpha", "project", "decision", "New", tc.new, ""); r.Merge != nil && r.Merge.Kind == SaveMergeRevises {
			t.Errorf("%s: merged as a revision", name)
		}
	}
}

func TestSaveDedupeOnlyForCallersThatAsk(t *testing.T) {
	s := newDedupeStore(t, SaveDedupeAuto)
	first := dedupeSave(t, s, "alpha", "project", "decision", "Export retry limit", dedupeBase, "")
	// the CLI, the HTTP API and imports do not set Dedupe: nobody would tell the agent
	r, err := s.AddObservationWithResult(AddObservationParams{SessionID: "s-alpha", Type: "decision", Title: "Retry cap", Content: dedupeBase, Project: "alpha", Scope: "project"})
	if err != nil {
		t.Fatal(err)
	}
	if r.ID == first.ID || r.Merge != nil || countLive(t, s) != 2 {
		t.Fatalf("a save that did not ask was merged: %+v", r)
	}
}
