package store

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func obsBullets(text string) []string {
	var out []string
	in := false
	for _, line := range strings.Split(text, "\n") {
		switch {
		case strings.HasPrefix(line, "### "):
			in = line == "### Recent Observations"
		case in && strings.HasPrefix(line, "- ["):
			out = append(out, line)
		}
	}
	return out
}

func addOldObs(t *testing.T, s *Store, title, content, topic, created, updated string) {
	t.Helper()
	var tk any
	if topic != "" {
		tk = topic
	}
	if _, err := s.db.Exec(`INSERT INTO observations(session_id,type,title,content,project,scope,topic_key,created_at,updated_at)
		VALUES('rk-main','decision',?,?,'alpha','project',?,?,?)`, title, content, tk, created, updated); err != nil {
		t.Fatal(err)
	}
}

func relevanceOpts(sig ContextSignals, rep *ContextReport) ContextOptions {
	return ContextOptions{Ranker: RelevanceContextRanker{}, Signals: sig, Report: rep}
}

func itemFor(rep ContextReport, title string) (ContextItem, bool) {
	for _, it := range rep.Items {
		if it.Title == title {
			return it, true
		}
	}
	return ContextItem{}, false
}

func TestRelevanceRankerBranchSignalReplacesLeastRelevantRecent(t *testing.T) {
	s := rankFixture(t)
	addOldObs(t, s, "ODD website-v2 tasks", "plan for the website rewrite", "odd/website-v2/tasks", "2025-01-01 10:00:00", "2025-01-01 10:00:00")
	// Sessions off: nothing is freed, so the window must keep its size.
	base, err := s.FormatContextWithOptions("alpha", "project", ContextOptions{Sessions: -1})
	if err != nil {
		t.Fatal(err)
	}
	var rep ContextReport
	sig := ContextSignals{BranchTokens: []string{"website"}, BranchSlug: "website-v2"}
	ro := relevanceOpts(sig, &rep)
	ro.Sessions = -1
	got, err := s.FormatContextWithOptions("alpha", "project", ro)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "ODD website-v2 tasks") {
		t.Fatalf("branch-matching memory missing:\n%s", got)
	}
	if n, want := len(obsBullets(got)), len(obsBullets(base)); n != want {
		t.Fatalf("observation count %d, want the same %d as recency (replace, never add)", n, want)
	}
	if strings.Contains(got, "obs-11") || !strings.Contains(got, "obs-12") {
		t.Fatalf("the oldest recent (obs-11) should be replaced, obs-12 kept:\n%s", got)
	}
	if len(got) > len(base) {
		t.Fatalf("relevance output %d bytes > recency %d bytes", len(got), len(base))
	}
	it, ok := itemFor(rep, "ODD website-v2 tasks")
	if !ok || it.Reason != ReasonBranch {
		t.Fatalf("reason for branch item = %+v ok=%v, want %q", it, ok, ReasonBranch)
	}
	if it2, ok := itemFor(rep, "obs-30"); !ok || it2.Reason != ReasonRecent {
		t.Fatalf("recent item reason = %+v, want %q", it2, ReasonRecent)
	}
	for _, r := range []string{ReasonBranch, ReasonRecent} {
		if strings.Contains(got, "("+r+")") || strings.Contains(got, "["+r+"]") {
			t.Fatalf("reason %q must not appear in agent text (it would add bytes)", r)
		}
	}
}

func TestRelevanceRankerReasons(t *testing.T) {
	cases := []struct {
		name   string
		topic  string
		title  string
		body   string
		signal ContextSignals
		reason string
		mirror bool
	}{
		{"modified file", "", "Store ranking notes", "touches internal/store/store.go heavily", ContextSignals{ModifiedFiles: []string{"internal/store/store.go"}}, ReasonFile, false},
		{"query", "", "Cobros con stripe", "integracion de pagos stripe y webhooks", ContextSignals{Query: "pagos stripe"}, ReasonQuery, false},
		{"subfolder", "", "Dashboard layout", "grid of the dashboard widgets", ContextSignals{Subfolder: []string{"dashboard"}}, ReasonSubfolder, false},
		{"odd mirror", "odd/other-feature/tasks", "ODD other-feature", "checklist", ContextSignals{}, ReasonODD, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := rankFixture(t)
			if tc.mirror {
				// A fresh mirror: updated_at is now, inside the ODD window.
				if _, err := s.db.Exec(`INSERT INTO observations(session_id,type,title,content,project,scope,topic_key,created_at,updated_at)
					VALUES('rk-main','decision',?,?,'alpha','project',?,'2025-01-01 10:00:00',datetime('now'))`, tc.title, tc.body, tc.topic); err != nil {
					t.Fatal(err)
				}
			} else {
				addOldObs(t, s, tc.title, tc.body, tc.topic, "2025-01-01 10:00:00", "2025-01-01 10:00:00")
			}
			var rep ContextReport
			out, err := s.FormatContextWithOptions("alpha", "project", relevanceOpts(tc.signal, &rep))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out, tc.title) {
				t.Fatalf("%s: memory missing:\n%s", tc.name, out)
			}
			it, ok := itemFor(rep, tc.title)
			if !ok || it.Reason != tc.reason {
				t.Fatalf("%s: item=%+v ok=%v want reason %q", tc.name, it, ok, tc.reason)
			}
		})
	}
}

func TestRelevanceRankerNeverExceedsRecencyBytes(t *testing.T) {
	s := rankFixture(t)
	long := strings.Repeat("x", 280)
	for i := 0; i < 8; i++ {
		addOldObs(t, s, fmt.Sprintf("webhook handler %d %s", i, long), strings.Repeat("webhook ", 200), "", "2025-01-01 10:00:00", "2025-01-01 10:00:00")
	}
	for _, opts := range []ContextOptions{{}, {Compact: true}, {MaxBytes: 2500}} {
		base, err := s.FormatContextWithOptions("alpha", "project", opts)
		if err != nil {
			t.Fatal(err)
		}
		r := opts
		r.Ranker = RelevanceContextRanker{}
		r.Signals = ContextSignals{Query: "webhook"}
		got, err := s.FormatContextWithOptions("alpha", "project", r)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) > len(base) {
			t.Fatalf("opts %+v: relevance %d bytes > recency %d bytes", opts, len(got), len(base))
		}
		if !strings.Contains(got, "webhook handler") {
			t.Fatalf("opts %+v: relevant memory not injected:\n%s", opts, got)
		}
	}
}

func TestRelevanceRankerWithoutSignalsKeepsRecentOrder(t *testing.T) {
	s := rankFixture(t)
	base, _ := s.FormatContextWithOptions("alpha", "project", ContextOptions{})
	var rep ContextReport
	got, err := s.FormatContextWithOptions("alpha", "project", relevanceOpts(ContextSignals{}, &rep))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(obsBullets(got), "\n") != strings.Join(obsBullets(base), "\n") {
		t.Fatalf("with no signals the observations must equal recency:\n%s\n--- vs\n%s", got, base)
	}
	for _, it := range rep.Items {
		if it.Reason != ReasonRecent {
			t.Fatalf("no-signal item %+v must be %q", it, ReasonRecent)
		}
	}
}

func TestRecencyContextRankerCarriesNoReasons(t *testing.T) {
	s := rankFixture(t)
	var rep ContextReport
	if _, err := s.FormatContextWithOptions("alpha", "project", ContextOptions{Ranker: RecencyContextRanker{}, Report: &rep}); err != nil {
		t.Fatal(err)
	}
	if len(rep.Items) != 0 {
		t.Fatalf("upstream default ranker must not report reasons: %+v", rep.Items)
	}
}

func TestRelevanceRankerOmitsEmptySessions(t *testing.T) {
	s := rankFixture(t)
	up, _ := s.FormatContextWithOptions("alpha", "project", ContextOptions{})
	if !strings.Contains(up, "[0 observations]\n- **alpha** (2026-01-03") && strings.Count(up, "[0 observations]") != 3 {
		t.Fatalf("fixture should have empty sessions in upstream output:\n%s", up)
	}
	got, err := s.FormatContextWithOptions("alpha", "project", relevanceOpts(ContextSignals{}, nil))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "2026-01-04") || strings.Contains(got, "2026-01-03") {
		t.Fatalf("sessions without observations or summary must be omitted:\n%s", got)
	}
	if !strings.Contains(got, "shipped the thing") || !strings.Contains(got, "[31 observations]") {
		t.Fatalf("session with a summary and session with observations must stay:\n%s", got)
	}
	if strings.Count(up, "[0 observations]") != 3 {
		t.Fatalf("upstream keeps empty sessions: %s", up)
	}
}

func TestRelevanceRankerFreedSessionBytesGoToMemories(t *testing.T) {
	s := rankFixture(t)
	// A budget that cuts into the observation list under recency.
	opts := ContextOptions{MaxBytes: 1100}
	up, _ := s.FormatContextWithOptions("alpha", "project", opts)
	r := opts
	r.Ranker = RelevanceContextRanker{}
	got, err := s.FormatContextWithOptions("alpha", "project", r)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) > opts.MaxBytes {
		t.Fatalf("over budget: %d > %d", len(got), opts.MaxBytes)
	}
	if len(obsBullets(got)) <= len(obsBullets(up)) {
		t.Fatalf("freed session bytes should fit more memories: relevance %d, recency %d\n%s", len(obsBullets(got)), len(obsBullets(up)), got)
	}
}

func TestRelevanceRankerFreedBytesAdmitExtraRelevantMemoryWithinBaselineBytes(t *testing.T) {
	s := rankFixture(t)
	addOldObs(t, s, "ODD website-v2 tasks", "plan", "odd/website-v2/tasks", "2025-01-01 10:00:00", "2025-01-01 10:00:00")
	base, _ := s.FormatContextWithOptions("alpha", "project", ContextOptions{})
	got, err := s.FormatContextWithOptions("alpha", "project", relevanceOpts(ContextSignals{BranchTokens: []string{"website"}, BranchSlug: "website-v2"}, nil))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) > len(base) {
		t.Fatalf("relevance %d > recency %d", len(got), len(base))
	}
	// Two empty sessions were freed: the recent window keeps its 20 and the
	// relevant memory is added into the freed space instead of replacing one.
	if !strings.Contains(got, "obs-11") || !strings.Contains(got, "ODD website-v2 tasks") {
		t.Fatalf("freed space should hold the relevant memory without evicting a recent one:\n%s", got)
	}
}

func TestRelevanceRankerReportOnlyListsRenderedItems(t *testing.T) {
	s := rankFixture(t)
	var rep ContextReport
	out, err := s.FormatContextWithOptions("alpha", "project", ContextOptions{
		Ranker: RelevanceContextRanker{}, Report: &rep, MaxBytes: 900,
	})
	if err != nil {
		t.Fatal(err)
	}
	complete := 0
	for _, b := range obsBullets(out) {
		if strings.HasSuffix(b, "padding text") { // a cut bullet lacks its tail
			complete++
		}
	}
	if complete == len(obsBullets(out)) || len(rep.Items) != complete {
		t.Fatalf("report lists %d items but %d complete bullets were rendered (budget must cut one):\n%s", len(rep.Items), complete, out)
	}
}

func TestRelevanceRankerCompactionContext(t *testing.T) {
	s := newTestStore(t)
	if err := s.CreateSession("c1", "alpha", ""); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 25; i++ {
		if _, err := s.db.Exec(`INSERT INTO observations(session_id,type,title,content,project,scope,created_at,updated_at)
			VALUES('c1','decision',?,?,'alpha','project',?,?)`, fmt.Sprintf("note-%02d", i), "generic body",
			fmt.Sprintf("2026-02-01 10:%02d:00", i), fmt.Sprintf("2026-02-01 10:%02d:00", i)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec(`INSERT INTO observations(session_id,type,title,content,project,scope,created_at,updated_at)
		VALUES('c1','decision','stripe webhook secret rotation','rotate it','alpha','project','2026-01-01 00:00:00','2026-01-01 00:00:00')`); err != nil {
		t.Fatal(err)
	}
	plain, err := s.FormatCompactionContext(context.Background(), "c1")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(plain, "stripe webhook") {
		t.Fatalf("upstream compaction context should not include the old memory:\n%s", plain)
	}
	var rep ContextReport
	got, err := s.FormatCompactionContextWithOptions(context.Background(), "c1", ContextOptions{
		Ranker: RelevanceContextRanker{}, Signals: ContextSignals{Query: "stripe webhook"}, Report: &rep,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "stripe webhook secret rotation") || len(got) > len(plain) {
		t.Fatalf("compaction context should carry the relevant memory within the baseline bytes (%d vs %d):\n%s", len(got), len(plain), got)
	}
	if it, ok := itemFor(rep, "stripe webhook secret rotation"); !ok || it.Reason != ReasonQuery {
		t.Fatalf("compaction reason = %+v ok=%v", it, ok)
	}
	same, err := s.FormatCompactionContextWithOptions(context.Background(), "c1", ContextOptions{})
	if err != nil || same != plain {
		t.Fatalf("zero options must equal FormatCompactionContext: err=%v", err)
	}
}

func TestContextRankerNameAndSelection(t *testing.T) {
	if (RecencyContextRanker{}).Name() != "recency" || (RelevanceContextRanker{}).Name() != "relevance" {
		t.Fatal("ranker names must be recency and relevance")
	}
	for in, want := range map[string]string{"": "recency", "relevance": "relevance", " RELEVANCE ": "relevance", "RECENCY": "recency", " recency ": "recency", "bogus": "recency"} {
		if got := ContextRankerByName(in).Name(); got != want {
			t.Fatalf("ContextRankerByName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRelevanceRankerStaysInsideProjectAndSkipsPinned(t *testing.T) {
	s := rankFixture(t)
	if _, err := s.db.Exec(`INSERT INTO sessions(id,project,directory,started_at) VALUES('other','beta','','2026-01-01 08:00:00')`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO observations(session_id,type,title,content,project,scope,topic_key,created_at,updated_at)
		VALUES('other','decision','beta website-v2 secret','website-v2','beta','project','odd/website-v2/tasks','2025-01-01 10:00:00',datetime('now'))`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE observations SET content='pinned website-v2 note' WHERE title='pinned-rule'`); err != nil {
		t.Fatal(err)
	}
	var rep ContextReport
	out, err := s.FormatContextWithOptions("alpha", "project", relevanceOpts(ContextSignals{BranchTokens: []string{"website"}, BranchSlug: "website-v2"}, &rep))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "beta website-v2 secret") {
		t.Fatalf("another project's memory leaked:\n%s", out)
	}
	if strings.Count(out, "pinned-rule") != 1 {
		t.Fatalf("pinned memory must appear once (in Pinned only):\n%s", out)
	}
}

func TestContextReportCarriesRankerBytesAndBudget(t *testing.T) {
	s := rankFixture(t)
	var up ContextReport
	if _, err := s.FormatContextWithOptions("alpha", "project", ContextOptions{Report: &up}); err != nil {
		t.Fatal(err)
	}
	if up.Ranker != "recency" || up.Computed || len(up.Items) != 0 || up.ObservationBytes <= 0 || up.BudgetBytes != up.ObservationBytes {
		t.Fatalf("upstream path: %+v", up)
	}
	if up.BudgetSource != BudgetSourceUsed {
		t.Fatalf("recency has no budget of its own, so the report must say the budget is only what was used: %+v", up)
	}

	var lab ContextReport
	text, err := s.FormatContextWithOptions("alpha", "project", ContextOptions{Ranker: RecencyContextRanker{Label: true}, Report: &lab})
	if err != nil {
		t.Fatal(err)
	}
	same, _ := s.FormatContextWithOptions("alpha", "project", ContextOptions{})
	if text != same {
		t.Fatal("a labelled recency ranker must render upstream's text")
	}
	if lab.BudgetSource != BudgetSourceUsed {
		t.Fatalf("labelled recency reports no budget either: %+v", lab)
	}
	if lab.Ranker != "recency" || !lab.Computed || len(lab.Items) == 0 || lab.ObservationBytes != up.ObservationBytes {
		t.Fatalf("labelled recency: %+v", lab)
	}
	for _, it := range lab.Items {
		if it.Reason != ReasonRecent {
			t.Fatalf("item %+v", it)
		}
	}

	var rel ContextReport
	if _, err := s.FormatContextWithOptions("alpha", "project", relevanceOpts(ContextSignals{Query: "alpha"}, &rel)); err != nil {
		t.Fatal(err)
	}
	if rel.Ranker != "relevance" || !rel.Computed || rel.ObservationBytes <= 0 || rel.ObservationBytes > rel.BudgetBytes {
		t.Fatalf("relevance must stay inside its budget: %+v", rel)
	}
	if rel.BudgetSource != BudgetSourceRanker {
		t.Fatalf("a ranker that reports its budget is marked as such: %+v", rel)
	}

	// A byte cap that cuts the list counts only the bullets that survive.
	var capped ContextReport
	if _, err := s.FormatContextWithOptions("alpha", "project", ContextOptions{Ranker: RecencyContextRanker{Label: true}, Report: &capped, MaxBytes: 300}); err != nil {
		t.Fatal(err)
	}
	if capped.ObservationBytes >= lab.ObservationBytes || capped.ObservationBytes != sumBulletBytes(t, capped.Items, s) {
		t.Fatalf("capped = %+v (uncapped %d)", capped, lab.ObservationBytes)
	}
}

func sumBulletBytes(t *testing.T, items []ContextItem, s *Store) int {
	t.Helper()
	total := 0
	for _, it := range items {
		o, err := s.GetObservation(it.ID)
		if err != nil {
			t.Fatal(err)
		}
		total += bulletSize(*o, false)
	}
	return total
}
