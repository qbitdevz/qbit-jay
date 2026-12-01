package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"
)

// recordQueries wraps the store's row-query hooks and returns the SQL seen.
func recordQueries(s *Store) *[]string {
	var seen []string
	prevIt, prevCtx := s.hooks.queryIt, s.hooks.queryItContext
	s.hooks.queryIt = func(db queryer, q string, args ...any) (rowScanner, error) {
		seen = append(seen, q)
		return prevIt(db, q, args...)
	}
	s.hooks.queryItContext = func(ctx context.Context, db *sql.DB, q string, args ...any) (rowScanner, error) {
		seen = append(seen, q)
		return prevCtx(ctx, db, q, args...)
	}
	return &seen
}

func TestRelevanceRankerRunsOnlyNeededQueries(t *testing.T) {
	s := rankFixture(t)
	count := func(o ContextOptions) (int, []string) {
		seen := recordQueries(s)
		if _, err := s.FormatContextWithOptions("alpha", "project", o); err != nil {
			t.Fatal(err)
		}
		return len(*seen), *seen
	}
	recency, _ := count(ContextOptions{})
	none, noneSQL := count(ContextOptions{Ranker: RelevanceContextRanker{}})
	// No signal at all: exactly recency's queries; the active-mirror lookup
	// shares the statement of the recent window.
	if none != recency {
		t.Fatalf("no signals: %d queries, want recency's %d:\n%s", none, recency, strings.Join(noneSQL, "\n--\n"))
	}
	odd := 0
	for _, q := range noneSQL {
		if strings.Contains(q, "'odd/'") {
			odd++
		}
	}
	if odd != 1 {
		t.Fatalf("expected exactly one ODD mirror lookup, saw %d:\n%s", odd, strings.Join(noneSQL, "\n--\n"))
	}
	git, _ := count(ContextOptions{Ranker: RelevanceContextRanker{}, Signals: ContextSignals{
		BranchTokens: []string{"website"}, BranchSlug: "website-v2", Subfolder: []string{"web"}, ModifiedFiles: []string{"a/b.go", "c/d.go"}}})
	if git != recency+1 {
		t.Fatalf("git signals: %d queries, want recency's %d + one candidate query", git, recency)
	}
	both, _ := count(ContextOptions{Ranker: RelevanceContextRanker{}, Signals: ContextSignals{
		BranchTokens: []string{"website"}, Query: "website checkout flow"}})
	if both != recency+1 {
		t.Fatalf("git signals and query: %d queries, want recency's %d + one candidate query (the query and the git signals share it)", both, recency)
	}
	// A query with no usable token has nothing to look up.
	stop, _ := count(ContextOptions{Ranker: RelevanceContextRanker{}, Signals: ContextSignals{Query: "the of to"}})
	if stop != recency {
		t.Fatalf("query without tokens: %d queries, want %d", stop, recency)
	}
}

func TestRelevanceRankerCompactionWithoutSignalsRunsNoExtraQuery(t *testing.T) {
	s := rankFixture(t)
	count := func(o ContextOptions) int {
		seen := recordQueries(s)
		if _, err := s.FormatCompactionContextWithOptions(context.Background(), "rk-main", o); err != nil {
			t.Fatal(err)
		}
		return len(*seen)
	}
	base := count(ContextOptions{})
	if got := count(ContextOptions{Ranker: RelevanceContextRanker{}}); got != base {
		t.Fatalf("compaction without signals ran %d queries, recency %d", got, base)
	}
	if got := count(ContextOptions{Ranker: RelevanceContextRanker{}, Signals: ContextSignals{Query: "obs"}}); got <= base {
		t.Fatalf("compaction with a query ran %d queries, expected more than %d", got, base)
	}
}

func TestOddMirrorLookupUsesTheTopicIndex(t *testing.T) {
	s := rankFixture(t)
	var query string
	var qargs []any
	prev := s.hooks.queryIt
	s.hooks.queryIt = func(db queryer, q string, args ...any) (rowScanner, error) {
		if strings.Contains(q, "'odd/'") {
			query, qargs = q, append([]any(nil), args...)
		}
		return prev(db, q, args...)
	}
	if _, err := s.FormatContextWithOptions("alpha", "project", ContextOptions{Ranker: RelevanceContextRanker{}}); err != nil {
		t.Fatal(err)
	}
	if query == "" {
		t.Fatal("no statement carried the ODD mirror lookup")
	}
	rows, err := s.db.Query("EXPLAIN QUERY PLAN "+query, qargs...)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	if !strings.Contains(strings.Join(plan, " | "), "idx_obs_topic") {
		t.Fatalf("mirror lookup does not use idx_obs_topic: %s", strings.Join(plan, " | "))
	}
}

func TestRelevanceRankerOddMirrorWindowFollowsTheClock(t *testing.T) {
	at := func(s string) func() time.Time {
		tm, err := time.Parse("2006-01-02 15:04:05", s)
		if err != nil {
			t.Fatal(err)
		}
		return func() time.Time { return tm }
	}
	cases := []struct {
		name string
		now  string
		want bool
	}{
		{"same day", "2026-03-01 12:00:00", true},
		{"13 days later", "2026-03-14 09:00:00", true},
		{"15 days later", "2026-03-16 11:00:00", false},
		{"months later", "2026-12-01 00:00:00", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := rankFixture(t)
			addOldObs(t, s, "ODD checkout mirror", "checklist", "odd/checkout/tasks", "2026-01-10 10:00:00", "2026-03-01 10:00:00")
			var rep ContextReport
			out, err := s.FormatContextWithOptions("alpha", "project", ContextOptions{
				Sessions: -1, Ranker: RelevanceContextRanker{Now: at(tc.now)}, Report: &rep})
			if err != nil {
				t.Fatal(err)
			}
			it, ok := itemFor(rep, "ODD checkout mirror")
			if tc.want && (!ok || it.Reason != ReasonODD) {
				t.Fatalf("mirror should be active at %s: item=%+v ok=%v\n%s", tc.now, it, ok, out)
			}
			if !tc.want && ok {
				t.Fatalf("mirror must not be active at %s: %+v", tc.now, it)
			}
		})
	}
}

func TestQueryEvidenceRules(t *testing.T) {
	score := func(query, title, topic, content string) float64 {
		m := newSignalMatcher(ContextSignals{Query: query}, time.Now())
		return m.queryScore(strings.ToLower(title), strings.ToLower(topic), strings.ToLower(content))
	}
	// A single token found only in the body is not evidence.
	if got := score("stripe checkout", "unrelated", "", "we mention stripe once"); got != 0 {
		t.Errorf("one body-only token scored %v, want 0", got)
	}
	// Two distinct tokens in the body are.
	body := score("stripe checkout", "unrelated", "", "stripe checkout notes")
	if body <= 0 {
		t.Errorf("two body tokens scored %v, want > 0", body)
	}
	// The same token repeated is still one distinct token.
	if got := score("stripe checkout", "unrelated", "", "stripe stripe stripe"); got != 0 {
		t.Errorf("one token repeated scored %v, want 0", got)
	}
	// Title and topic-key hits weigh more than the body.
	title := score("stripe checkout", "Stripe setup", "", "nothing")
	topic := score("stripe checkout", "unrelated", "billing/stripe-setup", "nothing")
	if !(topic > title && title > 0) || title <= signalHitContent*signalQueryScale {
		t.Errorf("weights: topic %v, title %v; want topic > title > one body hit", topic, title)
	}
	// The whole query verbatim counts as strong evidence even in the body.
	if got := score("stripe webhook retries", "unrelated", "", "notes on stripe webhook retries"); got <= body {
		t.Errorf("verbatim phrase scored %v, want more than %v", got, body)
	}
	if got := score("", "x", "", "y"); got != 0 {
		t.Errorf("empty query scored %v", got)
	}
}

func TestQueryOnlyEvidenceHasALowerReplacementCap(t *testing.T) {
	build := func() *Store {
		s := rankFixture(t)
		for i := 0; i < 12; i++ {
			ts := fmt.Sprintf("2025-01-01 10:%02d:00", i)
			addOldObs(t, s, fmt.Sprintf("stripe note %02d", i), "body", "", ts, ts)
		}
		return s
	}
	promoted := func(sig ContextSignals) int {
		out, err := build().FormatContextWithOptions("alpha", "project", ContextOptions{Sessions: -1, Ranker: RelevanceContextRanker{}, Signals: sig})
		if err != nil {
			t.Fatal(err)
		}
		return strings.Count(out, "stripe note")
	}
	q := promoted(ContextSignals{Query: "stripe"})
	both := promoted(ContextSignals{Query: "stripe", BranchTokens: []string{"stripe"}})
	if q == 0 || q > 5 {
		t.Errorf("query-only promoted %d memories, want 1..5 (a quarter of the window)", q)
	}
	if both <= q || both > 10 {
		t.Errorf("query corroborated by the branch promoted %d, want more than %d and at most 10 (half of the window)", both, q)
	}
}

func TestCandidatesComeFromTitleAndTopicKeyOnly(t *testing.T) {
	s := rankFixture(t)
	addOldObs(t, s, "Unrelated", "long discussion about stripe and checkout flows", "", "2025-01-01 10:00:00", "2025-01-01 10:00:00")
	addOldObs(t, s, "Stripe checkout decision", "short", "", "2025-01-01 10:01:00", "2025-01-01 10:01:00")
	out, err := s.FormatContextWithOptions("alpha", "project", ContextOptions{Sessions: -1, Ranker: RelevanceContextRanker{}, Signals: ContextSignals{Query: "stripe checkout"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Stripe checkout decision") {
		t.Errorf("title match missing:\n%s", out)
	}
	if strings.Contains(out, "Unrelated") {
		t.Errorf("a body-only match must not be promoted:\n%s", out)
	}
}

func TestSignalLookupTermsAreBoundedAndSpecificFirst(t *testing.T) {
	if got := signalLookupTerms(nil, ""); len(got) != 0 {
		t.Errorf("no terms: %v", got)
	}
	got := signalLookupTerms([]string{"payment", "webhook"}, "Payment-Webhook")
	if want := []string{"payment-webhook", "payment", "webhook"}; strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("got %v, want %v", got, want)
	}
	// At most maxCandidateTerms, the longest first, ties keep their order.
	many := []string{"aaa", "bbbbbbbb", "ccc", "dddd", "eeeee", "ffffff", "ggggggg", "hhh"}
	got = signalLookupTerms(many, "")
	if want := "bbbbbbbb,ggggggg,ffffff,eeeee,dddd,aaa"; strings.Join(got, ",") != want {
		t.Errorf("term cap: got %v, want %s", got, want)
	}
}

func TestCandidateLookupTreatsTermsAsTextNotPatterns(t *testing.T) {
	s := rankFixture(t)
	addOldObs(t, s, "100% done", "x", "", "2025-01-01 10:00:00", "2025-01-01 10:00:00")
	addOldObs(t, s, "Other thing", "x", "", "2025-01-01 10:01:00", "2025-01-01 10:02:00")
	obs, err := s.recentTitleMatches(context.Background(), ContextRankRequest{Project: "alpha", Scope: "project"}, [][]string{{"100%", "o_h"}}, 30)
	if err != nil {
		t.Fatal(err)
	}
	if len(obs) != 1 || obs[0].Title != "100% done" {
		t.Fatalf("got %+v, want only the memory whose title contains the literal text 100%%", obs)
	}
}

func TestCandidateLookupIsBoundedToTheNewestRows(t *testing.T) {
	s := rankFixture(t)
	addOldObs(t, s, "Old needle", "x", "", "2025-01-01 10:00:00", "2025-01-01 10:00:00")
	// Push the needle out of the window with newer rows.
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < candidateWindowRows; i++ {
		if _, err := tx.Exec(`INSERT INTO observations(session_id,type,title,content,project,scope,created_at,updated_at)
			VALUES('rk-main','decision','filler','x','alpha','project','2026-02-02 10:00:00','2026-02-02 10:00:00')`); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	obs, err := s.recentTitleMatches(context.Background(), ContextRankRequest{Project: "alpha", Scope: "project"}, [][]string{{"needle"}}, 30)
	if err != nil {
		t.Fatal(err)
	}
	if len(obs) != 0 {
		t.Fatalf("a memory outside the newest %d rows was examined: %+v", candidateWindowRows, obs)
	}
}

func TestBranchNamesItsOddMirrorWhateverItsAge(t *testing.T) {
	s := rankFixture(t)
	// Neither the title nor the body says anything; only the topic key does,
	// and the mirror was last touched years before the 14-day window.
	addOldObs(t, s, "Plan", "x", "odd/website-v2/tasks", "2020-01-01 10:00:00", "2020-01-01 10:00:00")
	var rep ContextReport
	_, err := s.FormatContextWithOptions("alpha", "project", ContextOptions{Sessions: -1, Ranker: RelevanceContextRanker{}, Signals: ContextSignals{BranchSlug: "website-v2"}, Report: &rep})
	if err != nil {
		t.Fatal(err)
	}
	if it, ok := itemFor(rep, "Plan"); !ok || it.Reason != ReasonBranch {
		t.Fatalf("branch mirror item=%+v ok=%v, want reason %q", it, ok, ReasonBranch)
	}
}

func TestRecentAndMirrorStatementReturnsUpstreamsRecentWindow(t *testing.T) {
	s := rankFixture(t)
	addOldObs(t, s, "ODD mirror", "x", "odd/feature/tasks", "2026-01-10 10:00:00", "2026-03-01 10:00:00")
	now := time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC)
	for _, scope := range []string{"", "project"} {
		for _, limit := range []int{0, 5, 20} {
			want, err := s.recentUnpinnedObservations(context.Background(), "alpha", scope, limit, false)
			if err != nil {
				t.Fatal(err)
			}
			got, mirrors, err := s.recentAndMirrorObservations(context.Background(), ContextRankRequest{Project: "alpha", Scope: scope, Limit: limit}, now)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(want) {
				t.Fatalf("scope %q limit %d: %d rows, upstream %d", scope, limit, len(got), len(want))
			}
			for i := range want {
				if got[i].ID != want[i].ID || got[i].Title != want[i].Title || got[i].Content != want[i].Content {
					t.Fatalf("scope %q limit %d row %d: %d/%q, upstream %d/%q", scope, limit, i, got[i].ID, got[i].Title, want[i].ID, want[i].Title)
				}
			}
			if len(mirrors) != 1 || mirrors[0].Title != "ODD mirror" {
				t.Fatalf("mirrors = %+v, want the one active mirror", mirrors)
			}
		}
	}
}

func TestCandidateGroupsAreCappedSeparately(t *testing.T) {
	s := rankFixture(t)
	addOldObs(t, s, "needle for the branch", "x", "", "2025-01-01 10:00:00", "2025-01-01 10:00:00")
	for i := 0; i < 40; i++ {
		ts := fmt.Sprintf("2025-02-01 10:%02d:00", i)
		addOldObs(t, s, fmt.Sprintf("common word %02d", i), "x", "", ts, ts)
	}
	obs, err := s.recentTitleMatches(context.Background(), ContextRankRequest{Project: "alpha", Scope: "project"},
		[][]string{{"common"}, {"needle"}}, 30)
	if err != nil {
		t.Fatal(err)
	}
	common, needle := 0, 0
	for _, o := range obs {
		switch {
		case strings.HasPrefix(o.Title, "common"):
			common++
		case strings.HasPrefix(o.Title, "needle"):
			needle++
		}
	}
	if common != 30 || needle != 1 {
		t.Fatalf("common=%d needle=%d, want 30 and 1: the first group must not use the second group's slots", common, needle)
	}
}
