package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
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
