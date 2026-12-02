package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"testing"
	"time"
)

func newExpandStore(t *testing.T, mode SearchExpandMode) *Store {
	t.Helper()
	cfg := mustDefaultConfig(t)
	cfg.DataDir = t.TempDir()
	cfg.DedupeWindow = time.Hour
	cfg.SearchExpand = mode
	s, err := New(cfg)
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.CreateSession("s-exp", "demo", "/tmp"); err != nil {
		t.Fatal(err)
	}
	return s
}

func addExpandMemories(t *testing.T, s *Store, titles ...[2]string) {
	t.Helper()
	for _, tc := range titles {
		if _, err := s.AddObservation(AddObservationParams{SessionID: "s-exp", Type: "decision", Title: tc[0], Content: tc[1], Project: "demo", Scope: "project"}); err != nil {
			t.Fatalf("add %q: %v", tc[0], err)
		}
	}
}

type expandHit struct{ title, match string }

func previewHits(t *testing.T, s *Store, q, mode string, limit int) []expandHit {
	t.Helper()
	res, err := s.SearchPreviewsContext(context.Background(), q, SearchOptions{Project: "demo", Limit: limit, MatchMode: mode})
	if err != nil {
		t.Fatalf("search %q: %v", q, err)
	}
	full, err := s.SearchContext(context.Background(), q, SearchOptions{Project: "demo", Limit: limit, MatchMode: mode})
	if err != nil {
		t.Fatalf("full search %q: %v", q, err)
	}
	if len(full) != len(res) {
		t.Fatalf("%q: previews %d results, full search %d", q, len(res), len(full))
	}
	out := make([]expandHit, len(res))
	for i, r := range res {
		if full[i].ID != r.ID || full[i].Match != r.Match {
			t.Fatalf("%q result %d: previews #%d %q, full search #%d %q", q, i, r.ID, r.Match, full[i].ID, full[i].Match)
		}
		out[i] = expandHit{r.Title, r.Match}
	}
	return out
}

var expandCorpus = [][2]string{
	{"Exponential backoff for retries", "The search index retries failed writes with exponential backoff"},
	{"Retry budget", "A retry budget limits the retries of one request"},
	{"Cache invalidation", "Invalidate the session cache after a deploy"},
	{"Reintentos con espera exponencial", "El indice de busqueda reintenta con espera exponencial"},
}

func TestSearchExpandCrossLanguageIsMarkedExpanded(t *testing.T) {
	s := newExpandStore(t, SearchExpandAuto)
	addExpandMemories(t, s, expandCorpus[0], expandCorpus[2])
	got := previewHits(t, s, "reintentos con espera exponencial", "", 10)
	// Spanish words match no English memory: the expansion finds it.
	if len(got) == 0 || got[0] != (expandHit{"Exponential backoff for retries", MatchExpanded}) {
		t.Fatalf("got %v", got)
	}
}

func TestSearchExpandKeepsOriginalResultsFirstAndUnchanged(t *testing.T) {
	off := newExpandStore(t, SearchExpandOff)
	on := newExpandStore(t, SearchExpandAuto)
	for _, s := range []*Store{off, on} {
		addExpandMemories(t, s, expandCorpus...)
	}
	for _, q := range []string{"reintentos con espera exponencial", "exponential backoff", "retry", "cache deploy", "retries budget exponencial"} {
		for _, mode := range []string{"", "any"} {
			before := previewHits(t, off, q, mode, 10)
			after := previewHits(t, on, q, mode, 10)
			if len(after) < len(before) {
				t.Fatalf("%q/%q lost results: %v -> %v", q, mode, before, after)
			}
			for i, h := range before {
				if after[i] != h || h.match != "" {
					t.Fatalf("%q/%q: prefix changed at %d: %v -> %v", q, mode, i, before, after)
				}
			}
			for _, h := range after[len(before):] {
				if h.match == "" {
					t.Fatalf("%q/%q: appended result without a marker: %v", q, mode, after)
				}
			}
		}
	}
	// The Spanish memory is an original result of the Spanish query, ahead of the English one.
	got := previewHits(t, on, "reintentos con espera exponencial", "", 10)
	if len(got) < 2 || got[0] != (expandHit{"Reintentos con espera exponencial", ""}) || got[1].match != MatchExpanded {
		t.Fatalf("got %v", got)
	}
}

func TestSearchExpandTierOrderAndApproximateMarker(t *testing.T) {
	s := newExpandStore(t, SearchExpandAuto)
	addExpandMemories(t, s, expandCorpus[0], expandCorpus[1], expandCorpus[2])
	// "zzzquux" is in no memory and not in the vocabulary: the AND tiers find
	// nothing, the OR fill finds what matches any word.
	got := previewHits(t, s, "reintentos zzzquux", "", 10)
	if len(got) == 0 {
		t.Fatal("no approximate results")
	}
	for _, h := range got {
		if h.match != MatchApproximate {
			t.Fatalf("got %v, want only approximate", got)
		}
	}
	// With an expanded AND match available, expanded results come before the
	// approximate ones, and the order of tiers is original, expanded, approximate.
	addExpandMemories(t, s, expandCorpus[3])
	got = previewHits(t, s, "reintentos espera exponencial", "", 10)
	rank := map[string]int{"": 0, MatchExpanded: 1, MatchApproximate: 2}
	for i := 1; i < len(got); i++ {
		if rank[got[i].match] < rank[got[i-1].match] {
			t.Fatalf("tiers out of order: %v", got)
		}
	}
}

func TestSearchExpandWithoutTranslationHasNoExpandedTier(t *testing.T) {
	s := newExpandStore(t, SearchExpandAuto)
	addExpandMemories(t, s, expandCorpus[0], expandCorpus[1], expandCorpus[2])
	// Nothing in the vocabulary applies to "backoff zzzquux": only the
	// approximate fill follows the original results.
	for _, h := range previewHits(t, s, "backoff zzzquux", "", 10) {
		if h.match != MatchApproximate {
			t.Fatalf("got a %q result without a translation", h.match)
		}
	}
	if got := previewHits(t, s, "backoff zzzquux", "any", 10); len(got) == 0 || got[0].match != "" {
		t.Fatalf("any mode, no translation: got %v, want only the original results", got)
	}
}

func TestSearchExpandAnyModeHasOneExpandedTier(t *testing.T) {
	s := newExpandStore(t, SearchExpandAuto)
	addExpandMemories(t, s, expandCorpus[0], expandCorpus[2])
	for _, h := range previewHits(t, s, "reintentos zzzquux", "any", 10) {
		if h.match == MatchApproximate {
			t.Fatalf("match_mode any must not produce approximate results")
		}
	}
}

func TestSearchExpandDoesNothingWhenTheOriginalFillsTheLimit(t *testing.T) {
	s := newExpandStore(t, SearchExpandAuto)
	addExpandMemories(t, s, expandCorpus[0], expandCorpus[1])
	calls := 0
	s.hooks.queryItContext = func(ctx context.Context, db *sql.DB, q string, args ...any) (rowScanner, error) {
		calls++
		rows, err := db.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, err
		}
		return sqlRowScanner{rows: rows}, nil
	}
	got := previewHits(t, s, "retries", "", 1) // both memories match; limit 1 is full
	if len(got) != 1 || got[0].match != "" {
		t.Fatalf("got %v", got)
	}
	// previews + full search: one query each, no expansion tier.
	if calls != 2 {
		t.Fatalf("%d queries, want 2 (no expansion tier when the limit is filled)", calls)
	}
}

func TestSearchExpandOnlyBelowTheFloor(t *testing.T) {
	s := newExpandStore(t, SearchExpandAuto)
	calls := 0
	s.hooks.queryItContext = func(ctx context.Context, db *sql.DB, q string, args ...any) (rowScanner, error) {
		calls++
		rows, err := db.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, err
		}
		return sqlRowScanner{rows: rows}, nil
	}
	add := func(i int) {
		n := string(rune('A' + i))
		addExpandMemories(t, s, [2]string{"Cache note " + n, "session cache number " + n})
	}
	// "cache" has a vocabulary entry. With one original result fewer than the
	// floor the tiers run (and fill up to the limit).
	for i := 0; i < searchExpandBelow-1; i++ {
		add(i)
	}
	calls = 0
	if got := previewHits(t, s, "cache", "", 10); len(got) != searchExpandBelow-1 {
		t.Fatalf("got %v", got)
	}
	if calls <= 2 {
		t.Fatalf("%d queries: the expansion tiers did not run below the floor", calls)
	}
	// At the floor they do not: one query for the previews, one for the full search.
	add(searchExpandBelow)
	calls = 0
	if got := previewHits(t, s, "cache", "", 10); len(got) != searchExpandBelow {
		t.Fatalf("got %v", got)
	}
	if calls != 2 {
		t.Fatalf("%d queries, want 2: no tier at or above the floor", calls)
	}
}

func TestSearchExpandOffIsByteIdentical(t *testing.T) {
	off := newExpandStore(t, SearchExpandOff)
	addExpandMemories(t, off, expandCorpus...)
	for _, q := range []string{"reintentos con espera exponencial", "retries", "reintentos zzzquux"} {
		res, err := off.SearchPreviewsContext(context.Background(), q, SearchOptions{Project: "demo", Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(res)
		if strings.Contains(string(raw), `"match"`) {
			t.Fatalf("off: %q carries a match field: %s", q, raw)
		}
		full, err := off.SearchContext(context.Background(), q, SearchOptions{Project: "demo", Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		raw, _ = json.Marshal(full)
		if strings.Contains(string(raw), `"match"`) {
			t.Fatalf("off: %q full search carries a match field: %s", q, raw)
		}
	}
	// And the Spanish query finds only what it found before.
	got := previewHits(t, off, "reintentos con espera exponencial", "", 10)
	if len(got) != 1 || got[0].title != "Reintentos con espera exponencial" {
		t.Fatalf("got %v", got)
	}
}

func TestSearchExpandSkipsTopicKeysAndShortWords(t *testing.T) {
	s := newExpandStore(t, SearchExpandAuto)
	addExpandMemories(t, s, expandCorpus[0])
	if got := previewHits(t, s, "architecture/missing-key", "", 10); len(got) != 0 {
		t.Fatalf("topic-key query expanded: %v", got)
	}
	// A short word that is not a function word keeps the LIKE fallback, unexpanded.
	if got := previewHits(t, s, "go reintentos", "", 10); len(got) != 0 {
		t.Fatalf("LIKE-fallback query expanded: %v", got)
	}
}

func TestParseSearchExpandMode(t *testing.T) {
	for in, want := range map[string]SearchExpandMode{"": SearchExpandAuto, "auto": SearchExpandAuto, "AUTO": SearchExpandAuto, "weird": SearchExpandAuto,
		"off": SearchExpandOff, "OFF": SearchExpandOff, " off ": SearchExpandOff, "0": SearchExpandOff, "false": SearchExpandOff, "no": SearchExpandOff} {
		if got := ParseSearchExpandMode(in); got != want {
			t.Errorf("ParseSearchExpandMode(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSearchExpandFailingTierKeepsOriginalResults(t *testing.T) {
	s := newExpandStore(t, SearchExpandAuto)
	addExpandMemories(t, s, expandCorpus[0])
	n := 0
	s.hooks.queryItContext = func(ctx context.Context, db *sql.DB, q string, args ...any) (rowScanner, error) {
		n++
		if n > 1 {
			return nil, errors.New("tier failed") // not the caller's context: a tier failure
		}
		rows, err := db.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, err
		}
		return sqlRowScanner{rows: rows}, nil
	}
	res, err := s.SearchPreviewsContext(context.Background(), "exponential reintentos", SearchOptions{Project: "demo", Limit: 10, MatchMode: "any"})
	if err != nil {
		t.Fatalf("a failing tier must not fail the search: %v", err)
	}
	if len(res) != 1 || res[0].Match != "" {
		t.Fatalf("got %+v", res)
	}
}

// ─── follow-ups of the PR review ─────────────────────────────────────────────

func TestTierFailureClass(t *testing.T) {
	for msg, want := range map[string]string{
		"database is locked":                          tierClassBusy,
		"SQL logic error: database table is locked":   tierClassBusy,
		"disk I/O error":                              tierClassIO,
		"database or disk is full":                    tierClassIO,
		`fts5: syntax error near "secretquery"`:       tierClassFTS,
		"SQL logic error: malformed MATCH expression": tierClassFTS,
		"unterminated string":                         tierClassFTS,
		"something nobody has seen":                   tierClassOther,
	} {
		if got := classifyTierError(errors.New(msg)); got != want {
			t.Errorf("classify(%q) = %s, want %s", msg, got, want)
		}
	}
	if got := classifyTierError(context.DeadlineExceeded); got != tierClassTimeout {
		t.Errorf("deadline = %s", got)
	}
	if got := classifyTierError(fmt.Errorf("wrapped: %w", context.DeadlineExceeded)); got != tierClassTimeout {
		t.Errorf("wrapped deadline = %s", got)
	}
}

func TestSanitizeTierError(t *testing.T) {
	got := sanitizeTierError(errors.New(`fts5: syntax error near "secretquery" and 'other secret' and ` + "`third`"))
	if strings.Contains(got, "secret") || strings.Contains(got, "third") {
		t.Fatalf("query text survived: %q", got)
	}
	long := sanitizeTierError(errors.New(strings.Repeat("x", 1000)))
	if len([]rune(long)) > 121 {
		t.Fatalf("not truncated: %d runes", len([]rune(long)))
	}
	if strings.ContainsAny(sanitizeTierError(errors.New("a\nb\r\nc")), "\r\n") {
		t.Fatal("newlines kept")
	}
}

// failingTierStore is an auto store whose every expansion tier fails with the
// error returned by next, with its own clock and log.
func failingTierStore(t *testing.T, next func() error) (*Store, *bytes.Buffer, *time.Time) {
	t.Helper()
	s := newExpandStore(t, SearchExpandAuto)
	addExpandMemories(t, s, expandCorpus[0])
	var buf bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(prev) })
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	s.tierLog.now = func() time.Time { return now }
	n := 0
	s.hooks.queryItContext = func(ctx context.Context, db *sql.DB, q string, args ...any) (rowScanner, error) {
		n++
		if n%3 != 1 { // the original query of each search is the first of its three
			return nil, next()
		}
		rows, err := db.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, err
		}
		return sqlRowScanner{rows: rows}, nil
	}
	return s, &buf, &now
}

func searchOnce(t *testing.T, s *Store, q string) {
	t.Helper()
	// "reintentos zzzquux" has a translated word: two tiers, both fail.
	if _, err := s.SearchPreviewsContext(context.Background(), q, SearchOptions{Project: "demo", Limit: 10}); err != nil {
		t.Fatalf("a failing tier must not fail the search: %v", err)
	}
}

func TestSearchExpandLogsAFailingTierOncePerClassPerInterval(t *testing.T) {
	msg := "database is locked"
	s, buf, now := failingTierStore(t, func() error { return errors.New(msg) })
	count := func() int { return strings.Count(buf.String(), "search expansion tier failed") }

	searchOnce(t, s, "reintentos zzzquux")
	searchOnce(t, s, "espera zzzquux") // same class, another query, same interval
	if got := count(); got != 1 {
		t.Fatalf("logged %d times within the interval, want 1:\n%s", got, buf.String())
	}
	if !strings.Contains(buf.String(), tierClassBusy) {
		t.Fatalf("log lacks the class:\n%s", buf.String())
	}

	// Another class logs at once.
	msg = "disk I/O error"
	searchOnce(t, s, "reintentos zzzquux")
	if got := count(); got != 2 || !strings.Contains(buf.String(), tierClassIO) {
		t.Fatalf("logged %d times for two classes, want 2:\n%s", got, buf.String())
	}

	// After the interval the same class is logged again, with what was suppressed.
	msg = "database is locked"
	*now = now.Add(tierLogInterval + time.Second)
	searchOnce(t, s, "reintentos zzzquux")
	if got := count(); got != 3 {
		t.Fatalf("logged %d times after the interval, want 3:\n%s", got, buf.String())
	}
	// 3 failures were suppressed before (2 tiers x 2 searches minus the logged one).
	if !strings.Contains(buf.String(), "suppressed") {
		t.Fatalf("no count of suppressed failures:\n%s", buf.String())
	}
	// Just under the interval again: silent.
	searchOnce(t, s, "reintentos zzzquux")
	*now = now.Add(tierLogInterval - time.Minute)
	searchOnce(t, s, "reintentos zzzquux")
	if got := count(); got != 3 {
		t.Fatalf("logged %d times inside the interval, want 3:\n%s", got, buf.String())
	}
}

func TestSearchExpandLogNeverHoldsQueryTextNorGrows(t *testing.T) {
	i := 0
	s, buf, _ := failingTierStore(t, func() error {
		i++
		return fmt.Errorf(`fts5: syntax error near "topsecret%d"`, i) // a different message every time
	})
	for j := 0; j < 20; j++ {
		searchOnce(t, s, fmt.Sprintf("reintentos zzzquux%d", j))
	}
	if strings.Contains(buf.String(), "topsecret") {
		t.Fatalf("query-derived text was logged:\n%s", buf.String())
	}
	if got := strings.Count(buf.String(), "search expansion tier failed"); got != 1 {
		t.Fatalf("logged %d times for one class, want 1:\n%s", got, buf.String())
	}
	s.tierLog.mu.Lock()
	n := len(s.tierLog.state)
	s.tierLog.mu.Unlock()
	if n > 5 {
		t.Fatalf("%d classes tracked, want at most 5", n)
	}
}

// Independent of order and of -count: the state belongs to the store.
func TestSearchExpandLogStateIsPerStore(t *testing.T) {
	for i := 0; i < 2; i++ {
		s, buf, _ := failingTierStore(t, func() error { return errors.New("database is locked") })
		searchOnce(t, s, "reintentos zzzquux")
		if got := strings.Count(buf.String(), "search expansion tier failed"); got != 1 {
			t.Fatalf("store %d logged %d times, want 1 (state leaked from another store?)", i, got)
		}
	}
}

func TestRunExpansionTiersReturnsACancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	fetch := func(expansionTier) ([]int64, error) { return nil, errors.New("tier failed") }
	got, err := runExpansionTiers(ctx, []expansionTier{{fts: `"a"`, match: MatchExpanded}}, []int64{}, 10,
		func(id int64) int64 { return id }, func(*int64, string) {}, fetch, func(error) {})
	if !errors.Is(err, context.Canceled) || got != nil {
		t.Fatalf("got %v, %v; want the cancellation, not a skipped tier", got, err)
	}
	// A live context skips the failing tier and keeps what it had.
	got, err = runExpansionTiers(context.Background(), []expansionTier{{fts: `"a"`, match: MatchExpanded}}, []int64{7}, 10,
		func(id int64) int64 { return id }, func(*int64, string) {}, fetch, func(error) {})
	if err != nil || len(got) != 1 || got[0] != 7 {
		t.Fatalf("got %v, %v", got, err)
	}
}

// The term-count guard of the LIKE fallback also covers a query whose short
// words are function words: dropping them used to move a 9,000-term query to
// the FTS5 path, which has no such cap (51 KB took seconds).
func TestSearchRejectsOversizedQueriesWhoseShortWordsAreFunctionWords(t *testing.T) {
	for _, mode := range []SearchExpandMode{SearchExpandOff, SearchExpandAuto} {
		s := newExpandStore(t, mode)
		addExpandMemories(t, s, expandCorpus[0])
		q := strings.Repeat("tiempo de espera ", 3000) // 51 KB, 9,000 terms
		for _, matchMode := range []string{"", "all", "any"} {
			if _, err := s.SearchPreviewsContext(context.Background(), q, SearchOptions{Project: "demo", MatchMode: matchMode}); !errors.Is(err, ErrFTSQueryTooLarge) {
				t.Errorf("mode %q/%q previews: err = %v, want ErrFTSQueryTooLarge", mode, matchMode, err)
			}
			if _, err := s.SearchContext(context.Background(), q, SearchOptions{Project: "demo", MatchMode: matchMode}); !errors.Is(err, ErrFTSQueryTooLarge) {
				t.Errorf("mode %q/%q full: err = %v, want ErrFTSQueryTooLarge", mode, matchMode, err)
			}
		}
		// Under the cap it still works.
		if _, err := s.SearchPreviewsContext(context.Background(), strings.Repeat("tiempo de espera ", 100), SearchOptions{Project: "demo"}); err != nil {
			t.Errorf("300 terms: %v", err)
		}
	}
}

func TestSearchExpandIsSkippedForQueriesOverTheTermCap(t *testing.T) {
	s := newExpandStore(t, SearchExpandAuto)
	addExpandMemories(t, s, expandCorpus[0])
	calls := 0
	s.hooks.queryItContext = func(ctx context.Context, db *sql.DB, q string, args ...any) (rowScanner, error) {
		calls++
		rows, err := db.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, err
		}
		return sqlRowScanner{rows: rows}, nil
	}
	// 1,000 long words, no function word: the original query runs, the
	// expansion tiers (one OR phrase per word) do not.
	if _, err := s.SearchPreviewsContext(context.Background(), strings.Repeat("tiempo espera ", 500), SearchOptions{Project: "demo", Limit: 10}); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("%d queries, want 1: no tier above %d terms", calls, maxFTSShortTermQueryTerms)
	}
}

// Brackets that belong to a word survive the cleaning ("f()"), in both match modes.
func TestSearchKeepsBracketedWordsAndTheLikeFallback(t *testing.T) {
	for _, mode := range []string{"", "any"} {
		s := newTestStore(t)
		if err := s.CreateSession("s-br", "demo", "/tmp"); err != nil {
			t.Fatal(err)
		}
		for _, p := range [][2]string{{"Call helper", "call f() twice before foo() returns"}, {"Other", "nothing here"}} {
			if _, err := s.AddObservation(AddObservationParams{SessionID: "s-br", Type: "note", Title: p[0], Content: p[1], Project: "demo", Scope: "project"}); err != nil {
				t.Fatal(err)
			}
		}
		queries := []string{"f()", "call f()", "foo()", "(foo())", "the f() call?"}
		if mode == "any" {
			// match_mode any keeps the query as written (the LIKE scan, newest first).
			queries = []string{"f()", "call f()", "foo()"}
		}
		for _, q := range queries {
			got := m41Titles(t, s, q, mode)
			found := false
			for _, title := range got {
				found = found || title == "Call helper"
			}
			if !found || (mode == "" && got[0] != "Call helper") {
				t.Errorf("mode %q: %q found %v, want Call helper (first in all mode)", mode, q, got)
			}
		}
	}
}
