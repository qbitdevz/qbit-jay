package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"sync"
	"testing"
)

// M9 T3 (L9): under QBIT_JAY_SAVE_DEDUPE=auto no save may lose the text of
// either side. A merge is allowed only for the same words in the same order
// (whitespace is the only difference) or a new text that starts with the old
// one; every other pair stays two memories, however alike.

// mergedOrBoth fails unless both texts (as stored) are still somewhere in the
// project: the content of a live row, or of a version in a row's history.
func textKept(t *testing.T, s *Store, project, text string) bool {
	t.Helper()
	var one int
	err := s.db.QueryRow(
		`SELECT 1 FROM observations WHERE project = ? AND content = ?
		 UNION ALL
		 SELECT 1 FROM observation_versions v JOIN observations o ON o.id = v.observation_id
		 WHERE o.project = ? AND v.content = ? LIMIT 1`, project, text, project, text).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false
	}
	if err != nil {
		t.Fatal(err)
	}
	return true
}

// D1: a symbol is a word. These pairs say opposite things and differ only in
// punctuation, symbols or signs: each must stay two memories.
func TestSaveDedupeSymbolsAreNotNoise(t *testing.T) {
	for name, tc := range map[string]struct{ a, b string }{
		"equals vs not equals":   {"Guard in internal/store: assert a == b before the cache write happens.", "Guard in internal/store: assert a != b before the cache write happens."},
		"greater vs less":        {"Stop the export job when attempts > 5, because the provider throttles beyond that.", "Stop the export job when attempts < 5, because the provider throttles beyond that."},
		"check vs cross":         {"Release checklist item for the export service: smoke test passed ✅ in staging.", "Release checklist item for the export service: smoke test passed ❌ in staging."},
		"C++ vs C#":              {"The native plugin for the parser is written in C++ and built with the shared toolchain.", "The native plugin for the parser is written in C# and built with the shared toolchain."},
		"negative number":        {"Set the clock skew allowance for token validation to -5 seconds on the gateway nodes.", "Set the clock skew allowance for token validation to 5 seconds on the gateway nodes."},
		"percent":                {"The export job may use up to 5 percent of the pool, because the provider throttles beyond.", "The export job may use up to 5% of the pool, because the provider throttles beyond."},
		"plus plus after a word": {"We standardised the native layer on the language C for the parser and the exporter code.", "We standardised the native layer on the language C++ for the parser and the exporter code."},
	} {
		for _, order := range []bool{false, true} {
			s := newDedupeStore(t, SaveDedupeAuto)
			a, b := tc.a, tc.b
			if order {
				a, b = b, a
			}
			dedupeSave(t, s, "alpha", "project", "decision", "First", a, "")
			r := dedupeSave(t, s, "alpha", "project", "decision", "Second", b, "")
			if r.Merge != nil || countLive(t, s) != 2 {
				t.Errorf("%s (reversed=%v): merged as %+v, %d live rows", name, order, r.Merge, countLive(t, s))
			}
		}
	}
}

// D1: a text that differs from the stored one only in whitespace may join it
// (same words, same order), but the new bytes are then in the history.
func TestSaveDedupeWhitespaceOnlyKeepsTheNewBytes(t *testing.T) {
	s := newDedupeStore(t, SaveDedupeAuto)
	first := dedupeSave(t, s, "alpha", "project", "decision", "Same title", dedupeBase, "")
	spaced := strings.Replace(dedupeBase, ", because", ",\n\nbecause", 1)
	r := dedupeSave(t, s, "alpha", "project", "decision", "Same title", spaced, "")
	if r.ID != first.ID || countLive(t, s) != 1 {
		t.Fatalf("whitespace-only difference: %+v", r)
	}
	if !textKept(t, s, "alpha", dedupeBase) || !textKept(t, s, "alpha", spaced) {
		t.Fatalf("a byte of either text is gone (same title, spaced text)")
	}
	// upstream's window rule (same title, hash that ignores case) counts the
	// repeat; its bytes are kept too
	shout := strings.Replace(dedupeBase, "Applies to", "APPLIES TO", 1)
	dedupeSave(t, s, "alpha", "project", "decision", "Same title", shout, "")
	if !textKept(t, s, "alpha", shout) {
		t.Fatalf("the upstream window repeat dropped the new bytes")
	}
	// case is not whitespace: under another title, US and us are not the same word
	upper := dedupeSave(t, s, "alpha", "project", "decision", "Other", strings.Replace(dedupeBase, "Applies to", "APPLIES to", 1), "")
	if upper.Merge != nil {
		t.Fatalf("a text that differs in case merged: %+v", upper.Merge)
	}
}

// D1/D2: with equal titles a merged repeat used to drop its text; a text that
// differs from the stored one by any byte must be somewhere afterwards.
func TestSaveDedupeCJKPunctuationKeepsTheNewText(t *testing.T) {
	s := newDedupeStore(t, SaveDedupeAuto)
	a := "数据库连接池的大小已经确定为四十个连接以避免超时问题发生"
	b := a + "。"
	dedupeSave(t, s, "alpha", "project", "decision", "连接池", a, "")
	dedupeSave(t, s, "alpha", "project", "decision", "连接池", b, "")
	if !textKept(t, s, "alpha", a) || !textKept(t, s, "alpha", b) {
		t.Fatalf("a CJK text lost when only the sentence stop differs")
	}
}

// D2: a shorter new text inside the old one is another statement (a negation
// was cut off), not a repeat.
func TestSaveDedupeShorterContainedTextIsNotARepeat(t *testing.T) {
	for name, tc := range map[string]struct{ old, new string }{
		"never":         {"Never deploy on friday unless the release manager approves the change in writing.", "Deploy on friday unless the release manager approves the change in writing."},
		"do not":        {"Do not enable the cache for the export job unless the provider allows it in writing.", "enable the cache for the export job unless the provider allows it in writing."},
		"same case":     {"We must not enable the cache for the export job unless the provider allows it.", "enable the cache for the export job unless the provider allows it."},
		"subset of old": {dedupeNote, dedupeBase},
	} {
		s := newDedupeStore(t, SaveDedupeAuto)
		dedupeSave(t, s, "alpha", "project", "decision", "Rule", tc.old, "")
		r := dedupeSave(t, s, "alpha", "project", "decision", "Rule", tc.new, "")
		if r.Merge != nil || countLive(t, s) != 2 {
			t.Errorf("%s: merged as %+v, %d live rows", name, r.Merge, countLive(t, s))
		}
	}
}

// D2 (extension side): a new text that starts with the old one continues it;
// a text that merely contains it after a negation, or glues a symbol on the
// last word, does not.
func TestSaveDedupeExtendsOnlyWhenTheNewTextContinuesTheOldOne(t *testing.T) {
	old := "enable the cache for the export job unless the provider allows it in writing"
	for name, newText := range map[string]string{
		"negation in front":  "Do not " + old + ".",
		"symbol on the word": old + "++",
		"digit after":        old + "5",
		"decimal after":      old + ".5 and more",
	} {
		s := newDedupeStore(t, SaveDedupeAuto)
		dedupeSave(t, s, "alpha", "project", "decision", "Rule", old, "")
		if r := dedupeSave(t, s, "alpha", "project", "decision", "Rule", newText, ""); r.Merge != nil {
			t.Errorf("%s: merged as %+v", name, r.Merge)
		}
	}
	s := newDedupeStore(t, SaveDedupeAuto)
	first := dedupeSave(t, s, "alpha", "project", "decision", "Rule", old, "")
	for _, tail := range []string{".", ". Confirmed in review of PR 212.", ", but not on the staging cluster."} {
		s = newDedupeStore(t, SaveDedupeAuto)
		first = dedupeSave(t, s, "alpha", "project", "decision", "Rule", old, "")
		r := dedupeSave(t, s, "alpha", "project", "decision", "Rule", old+tail, "")
		if r.ID != first.ID || r.Merge == nil || r.Merge.Kind != SaveMergeExtends {
			t.Errorf("tail %q: %+v", tail, r)
		}
		if !textKept(t, s, "alpha", old) || !textKept(t, s, "alpha", old+tail) {
			t.Errorf("tail %q: a text is gone", tail)
		}
	}
}

// D3: the number heuristic replaced the text of a memory about something else.
func TestSaveDedupeNumbersDoNotMakeARevision(t *testing.T) {
	for name, tc := range map[string]struct{ old, new string }{
		"region": {
			"We run the billing worker in region eu with 12 replicas to absorb the month end peak load.",
			"We run the billing worker in region us with 12 replicas and 40 shards to absorb the month end peak load."},
		"job": {
			"The nightly export job runs at 30 minutes past midnight on the main cluster and writes to the archive.",
			"The nightly cleanup job runs at 30 minutes past midnight on the main cluster and takes 45 minutes, writes to the archive."},
		"upload": {reviseOld, reviseNew},
	} {
		s := newDedupeStore(t, SaveDedupeAuto)
		dedupeSave(t, s, "alpha", "project", "decision", "Old", tc.old, "")
		r := dedupeSave(t, s, "alpha", "project", "decision", "New", tc.new, "")
		if r.Merge != nil || countLive(t, s) != 2 {
			t.Errorf("%s: merged as %+v, %d live rows", name, r.Merge, countLive(t, s))
		}
	}
}

// D4: a keyed save that joins a memory without a key gives it the key, so the
// next save under that key finds the memory.
func TestSaveDedupeKeyedSaveAttachesItsTopicKey(t *testing.T) {
	for name, text := range map[string]string{"same_content": dedupeBase, "extends": dedupeNote} {
		s := newDedupeStore(t, SaveDedupeAuto)
		first := dedupeSave(t, s, "alpha", "project", "decision", "Export retry limit", dedupeBase, "")
		r := dedupeSave(t, s, "alpha", "project", "decision", "Retry cap", text, "decision/export-retry")
		if r.ID != first.ID || r.Merge == nil {
			t.Fatalf("%s: %+v", name, r)
		}
		obs, _ := s.GetObservation(first.ID)
		if obs.TopicKey == nil || *obs.TopicKey != "decision/export-retry" {
			t.Fatalf("%s: the key is not on the memory: %v", name, obs.TopicKey)
		}
		// the key now finds the memory: an update in place, not a second row
		upd := dedupeSave(t, s, "alpha", "project", "decision", "Retry cap", dedupeNote+" Updated.", "decision/export-retry")
		if upd.ID != first.ID || countLive(t, s) != 1 {
			t.Fatalf("%s: a save under the attached key made %+v (%d rows)", name, upd, countLive(t, s))
		}
	}
	// two different keys stay two memories, also when one is a -v2 of the other
	s := newDedupeStore(t, SaveDedupeAuto)
	dedupeSave(t, s, "alpha", "project", "decision", "Export retry limit", dedupeBase, "decision/export-retry")
	if r := dedupeSave(t, s, "alpha", "project", "decision", "Retry cap", dedupeBase, "decision/export-retry-v2"); r.Merge != nil {
		t.Fatalf("a -v2 key was merged into the first key's memory and its key lost: %+v", r.Merge)
	}
}

// R4: a failing duplicate lookup must not fail the save.
func TestSaveDedupeLookupErrorDegradesToPlainInsert(t *testing.T) {
	old := findMergeTargetFn
	t.Cleanup(func() { findMergeTargetFn = old })
	calls := 0
	findMergeTargetFn = func(*Store, *sql.Tx, string, string, string, string, string, string) (*mergeTarget, error) {
		calls++
		return nil, errors.New("SELECT secret query text failed")
	}
	var logged []string
	oldLog := saveDedupeLogf
	saveDedupeLogf = func(format string, args ...any) { logged = append(logged, fmt.Sprintf(format, args...)) }
	t.Cleanup(func() { saveDedupeLogf = oldLog; saveDedupeLookupOnce = sync.Once{} })
	saveDedupeLookupOnce = sync.Once{}

	s := newDedupeStore(t, SaveDedupeAuto)
	dedupeSave(t, s, "alpha", "project", "decision", "A", dedupeBase, "")
	r := dedupeSave(t, s, "alpha", "project", "decision", "B", dedupeNote, "")
	r2 := dedupeSave(t, s, "alpha", "project", "decision", "C", dedupeBase+" Another note about it.", "")
	if r.Merge != nil || r2.Merge != nil || countLive(t, s) != 3 || calls != 3 {
		t.Fatalf("lookup error: merges %+v %+v, %d rows, %d lookups", r.Merge, r2.Merge, countLive(t, s), calls)
	}
	if len(logged) != 1 {
		t.Fatalf("logged %d times, want once: %q", len(logged), logged)
	}
	for _, l := range logged {
		if strings.Contains(l, "secret") || strings.Contains(l, "SELECT") || strings.Contains(l, "retry limit") {
			t.Fatalf("the log line carries query or save text: %q", l)
		}
	}
}

// R3 (sync): a merge enqueues the observation upsert the normal save path
// enqueues, with the state of the memory after the merge.
func TestSaveDedupeMergeEnqueuesTheSameSyncMutation(t *testing.T) {
	for _, mode := range []SaveDedupeMode{SaveDedupeAuto} {
		s := newDedupeStore(t, mode)
		if err := s.EnrollProject("alpha"); err != nil {
			t.Fatal(err)
		}
		first := dedupeSave(t, s, "alpha", "project", "decision", "Export retry limit", dedupeBase, "")
		lastPayload := func() (syncObservationPayload, int) {
			rows, err := s.db.Query(`SELECT payload, op FROM sync_mutations WHERE entity = ? AND entity_key = (SELECT sync_id FROM observations WHERE id = ?) ORDER BY seq`, SyncEntityObservation, first.ID)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = rows.Close() }()
			var p syncObservationPayload
			n := 0
			for rows.Next() {
				var raw, op string
				if err := rows.Scan(&raw, &op); err != nil {
					t.Fatal(err)
				}
				if op != SyncOpUpsert {
					t.Fatalf("op %q, want upsert", op)
				}
				p = syncObservationPayload{}
				if err := json.Unmarshal([]byte(raw), &p); err != nil {
					t.Fatal(err)
				}
				n++
			}
			return p, n
		}
		check := func(step string, wantMutations int) {
			t.Helper()
			p, n := lastPayload()
			obs, _ := s.GetObservation(first.ID)
			if n != wantMutations {
				t.Fatalf("%s: %d mutations, want %d", step, n, wantMutations)
			}
			if p.Content != obs.Content || p.Title != obs.Title || p.DuplicateCount != obs.DuplicateCount || p.RevisionCount != obs.RevisionCount ||
				(p.TopicKey == nil) != (obs.TopicKey == nil) || (p.TopicKey != nil && *p.TopicKey != *obs.TopicKey) {
				t.Fatalf("%s: last mutation %+v differs from the row %+v", step, p, obs)
			}
		}
		check("insert", 1)
		dedupeSave(t, s, "alpha", "project", "decision", "Retry cap", dedupeBase, "")
		check("same_content", 2)
		dedupeSave(t, s, "alpha", "project", "decision", "Retry cap", dedupeNote, "decision/export-retry")
		check("extends with a key", 3)
	}
}

// Property: for any pair of related texts, either the pair stays two memories
// or the merge is a repeat or a continuation, and in every case both texts,
// byte for byte, are still stored (as a row or in a row's history).
func TestSaveDedupeNeverLosesABytePropertyStyle(t *testing.T) {
	bases := []string{
		"Guard in internal/store: assert a == b before the cache write happens.",
		"Stop the export job when attempts > 5, because the provider throttles beyond that.",
		"Release checklist for the export service: smoke test passed ✅ in staging today.",
		"The native plugin for the parser is written in C++ and built with the shared toolchain.",
		"Set the clock skew allowance for token validation to -5 seconds on the gateway nodes.",
		"Never deploy on friday unless the release manager approves the change in writing.",
		"Do not enable the cache for the export job unless the provider allows it in writing.",
		"数据库连接池的大小已经确定为四十个连接以避免超时问题发生",
		"We run the billing worker in region eu with 12 replicas to absorb the month end peak.",
		dedupeBase,
		"Use `--force` only on the staging cluster; on production the flag is rejected by the gate.",
	}
	swaps := [][2]string{{"==", "!="}, {">", "<"}, {"✅", "❌"}, {"C++", "C#"}, {"-5", "5"}, {"Never ", ""}, {"Do not ", ""}, {" eu ", " us "}, {"5 attempts", "7 attempts"}, {" is ", " is not "}}
	mutate := func(r *rand.Rand, s string) string {
		switch r.Intn(14) {
		case 0:
			return s + "."
		case 1:
			return s + "。"
		case 2:
			return strings.TrimRight(s, ".")
		case 3:
			return "Do not " + strings.ToLower(s[:1]) + s[1:]
		case 4:
			return strings.ToLower(s[:1]) + s[1:]
		case 5:
			return strings.Replace(s, " ", "  ", 2)
		case 6:
			return s + "\n\nConfirmed in the review of PR #212."
		case 7:
			if i := strings.IndexByte(s, ' '); i > 0 {
				return s[i+1:]
			}
			return s
		case 8:
			return strings.ToUpper(s)
		case 9:
			return s
		case 10:
			return strings.TrimSpace(s) + "++"
		case 11:
			return s + " Previously it was 6 workers and 14 hosts."
		default:
			sw := swaps[r.Intn(len(swaps))]
			return strings.Replace(s, sw[0], sw[1], 1)
		}
	}
	r := rand.New(rand.NewSource(20261203))
	s := newDedupeStore(t, SaveDedupeAuto)
	merged := 0
	for i := 0; i < 600; i++ {
		project := fmt.Sprintf("prop%d", i)
		if err := s.CreateSession("s-"+project, project, "/tmp/"+project); err != nil {
			t.Fatal(err)
		}
		a := bases[r.Intn(len(bases))]
		b := mutate(r, a)
		if r.Intn(3) == 0 {
			b = mutate(r, b)
		}
		keyA, keyB := "", ""
		switch r.Intn(4) {
		case 1:
			keyB = "decision/prop-key"
		case 2:
			keyA, keyB = "decision/prop-a", "decision/prop-b"
		}
		titleB := "Title B"
		if r.Intn(2) == 0 {
			titleB = "Title A"
		}
		ra := dedupeSave(t, s, project, "project", "decision", "Title A", a, keyA)
		rb := dedupeSave(t, s, project, "project", "decision", titleB, b, keyB)
		obsA, _ := s.GetObservation(ra.ID)
		_, bStored, err := s.prepareObservationBody(AddObservationParams{Title: titleB, Content: b, TopicKey: keyB})
		if err != nil {
			t.Fatal(err)
		}
		if obsA == nil {
			t.Fatalf("pair %d: first row missing", i)
		}
		aStored := a
		if !textKept(t, s, project, aStored) || !textKept(t, s, project, bStored) {
			t.Fatalf("pair %d lost a text:\n a=%q\n b=%q\n merge=%+v", i, a, b, rb.Merge)
		}
		if rb.Merge == nil {
			continue
		}
		merged++
		na, nb := strings.Join(strings.Fields(a), " "), strings.Join(strings.Fields(bStored), " ")
		if na != nb && !strings.HasPrefix(nb, na) {
			t.Fatalf("pair %d: merged (%s) although the new text neither repeats nor continues the old one:\n a=%q\n b=%q", i, rb.Merge.Kind, a, b)
		}
		if keyB != "" {
			obs, _ := s.GetObservation(rb.ID)
			if obs.TopicKey == nil || *obs.TopicKey != keyB {
				t.Fatalf("pair %d: merged keyed save did not leave its key on the memory: %v", i, obs.TopicKey)
			}
		}
	}
	if merged < 20 {
		t.Fatalf("only %d of 600 pairs merged: the property test does not exercise merges", merged)
	}
}
