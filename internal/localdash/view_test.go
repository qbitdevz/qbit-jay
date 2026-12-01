package localdash

import (
	"strings"
	"testing"

	"github.com/qbitdevz/qbit-jay/internal/qbit/ctxrank"
	"github.com/qbitdevz/qbit-jay/internal/store"
)

func TestHelpers(t *testing.T) {
	for in, want := range map[int]string{0: "0", 999: "999", 1000: "1,000", 6812: "6,812", 1234567: "1,234,567"} {
		if got := Number(in); got != want {
			t.Fatalf("Number(%d) = %q, want %q", in, got, want)
		}
	}
	if Pos(0) != "01" || Pos(8) != "09" || Pos(9) != "10" || Pos(24) != "25" {
		t.Fatal("positions are two digits from 01")
	}
	if got := Meta(store.ContextItem{ID: 7, Type: "bugfix", SyncID: "obs-1"}); got != "bugfix · #7 · obs-1" {
		t.Fatalf("meta = %q", got)
	}
	if got := Meta(store.ContextItem{ID: 7, Type: "bugfix"}); got != "bugfix · #7" {
		t.Fatalf("meta = %q", got)
	}
}

func TestChipsPercentAndPreview(t *testing.T) {
	v := ContextView{Ranker: "relevance", Configured: "recency", Report: ctxrank.Report{
		BytesUsed: 850, BudgetBytes: 1000, BudgetSource: store.BudgetSourceRanker,
		ReasonCounts: map[string]int{store.ReasonRecent: 3, store.ReasonQuery: 1, store.ReasonBranch: 2},
	}}
	chips := v.Chips()
	if len(chips) != 3 || chips[0].Label != store.ReasonBranch || chips[1].Label != store.ReasonQuery || chips[2].Label != store.ReasonRecent || chips[2].Signal {
		t.Fatalf("chips = %+v (signals first, in order, recency last)", chips)
	}
	if !v.AnySignal() || v.Percent() != 85 || !v.Preview() {
		t.Fatalf("any=%v pct=%d preview=%v", v.AnySignal(), v.Percent(), v.Preview())
	}
	v.Report.BytesUsed = 2000
	if v.Percent() != 100 {
		t.Fatal("the meter never overflows")
	}
	v.Report.BudgetBytes = 0
	if v.Percent() != 0 {
		t.Fatal("no budget, no percentage")
	}
	// Without a ranker-reported budget there is nothing to measure against.
	v.Report.BudgetBytes, v.Report.BudgetSource = 1000, "used"
	if v.HasBudget() {
		t.Fatal("a budget that is only the bytes used is not a budget")
	}
	v.Report.BudgetSource = "ranker"
	if !v.HasBudget() {
		t.Fatal("a ranker-reported budget is shown")
	}
	v.Report.BudgetBytes = 0
	if v.HasBudget() {
		t.Fatal("a zero budget is not shown")
	}
	if (ContextView{Ranker: "recency", Configured: "recency"}).Preview() {
		t.Fatal("the configured ranker is not a preview")
	}
}

func TestHrefAndRankerLabels(t *testing.T) {
	v := ContextView{Input: Input{Project: "a b", Cwd: "C:/x", Query: "q&r"}, Ranker: "recency", Configured: "recency"}
	got := v.Href("relevance")
	for _, want := range []string{"/dashboard/context?", "project=a+b", "cwd=C%3A%2Fx", "query=q%26r", "ranker=relevance"} {
		if !strings.Contains(got, want) {
			t.Fatalf("href %q lacks %q", got, want)
		}
	}
	if (ContextView{}).Href("") != "/dashboard/context" {
		t.Fatal("bare href")
	}
	if v.RankerOptionLabel("recency") != "Recency (configured)" || v.RankerOptionLabel("relevance") != "Relevance (preview)" {
		t.Fatal("option labels")
	}
	// The label does not depend on which option is asked first, nor on an
	// empty configured name.
	if got := (ContextView{Configured: "relevance"}).RankerOptionLabel("recency"); got != "Recency (preview)" {
		t.Fatalf("label = %q", got)
	}
	if got := (ContextView{}).RankerOptionLabel("recency"); got != "Recency (preview)" {
		t.Fatalf("label with no configured ranker = %q", got)
	}
	if got := v.RankerOptionLabel(""); got != "Configured (recency)" {
		t.Fatalf("label = %q", got)
	}
}
