package ctxrank

import (
	"strings"

	"github.com/qbitdevz/qbit-jay/internal/store"
)

// maxReportedFiles bounds the modified-file names echoed in a Report.
const maxReportedFiles = 10

// Report is the explanation of one context selection that the web page and
// `GET /context?reasons=true` share (the additive `report` object). It closes
// the gaps of the context-view brief: G1 bytes against the budget, G2 the
// fallback flag and its reason, G3 the active signals with their values and
// G4 "nothing to inject" versus "reasons not computed".
type Report struct {
	// Ranker is the ranker that selected the memories; ConfiguredRanker is
	// what QBIT_JAY_CONTEXT_RANKER selects. They differ for a preview.
	Ranker           string `json:"ranker"`
	ConfiguredRanker string `json:"configured_ranker"`
	// Computed is false when no ranker attached reasons (the default recency
	// path of GET /context): an empty item list then means "not computed",
	// not "nothing to inject".
	Computed bool `json:"computed"`
	// ItemCount is the number of injected observations listed in items.
	ItemCount int `json:"item_count"`
	// BytesUsed is the size of the injected observation bullets and
	// BudgetBytes the byte budget they were held to (the recency window's size
	// plus bytes freed by omitted empty sessions). ContextBytes is the whole text.
	BytesUsed    int `json:"bytes_used"`
	BudgetBytes  int `json:"budget_bytes"`
	ContextBytes int `json:"context_bytes"`
	// BudgetSource is "ranker" when the ranker held its selection to
	// BudgetBytes, or "used" when no ranker reported a budget (recency): then
	// BudgetBytes just equals BytesUsed and is not a limit to compare against.
	BudgetSource string `json:"budget_source"`
	// Fallback is true when git could not provide signals although the
	// relevance ranker asked for them; FallbackReason says why.
	Fallback       bool      `json:"fallback"`
	FallbackReason string    `json:"fallback_reason,omitempty"`
	Git            GitStatus `json:"git"`
	// Signals are the values the relevance ranker was given.
	Signals SignalValues `json:"signals"`
	// ReasonCounts counts the listed items per reason.
	ReasonCounts map[string]int `json:"reason_counts"`
}

// SignalValues are the signals in effect, with their values.
type SignalValues struct {
	Branch        string   `json:"branch,omitempty"`
	BranchTokens  []string `json:"branch_tokens,omitempty"`
	Subfolder     string   `json:"subfolder,omitempty"`
	ModifiedFiles int      `json:"modified_files"`
	FileNames     []string `json:"modified_file_names,omitempty"`
	Query         string   `json:"query,omitempty"`
}

// BuildReport assembles the Report for one finished selection. configured is
// RankerName() at the time of the request, opts the options the selection ran
// with (their Signals), rep what the store reported, git what Apply returned
// and contextBytes the length of the rendered text.
func BuildReport(configured string, opts store.ContextOptions, rep store.ContextReport, git GitStatus, contextBytes int) Report {
	r := Report{
		Ranker:           rep.Ranker,
		ConfiguredRanker: configured,
		Computed:         rep.Computed,
		ItemCount:        len(rep.Items),
		BytesUsed:        rep.ObservationBytes,
		BudgetBytes:      rep.BudgetBytes,
		BudgetSource:     rep.BudgetSource,
		ContextBytes:     contextBytes,
		Fallback:         git.Failed(),
		Git:              git,
		ReasonCounts:     map[string]int{},
	}
	if r.Fallback {
		r.FallbackReason = git.Detail
	}
	for _, it := range rep.Items {
		r.ReasonCounts[it.Reason]++
	}
	if opts.Ranker != nil && opts.Ranker.Name() == "relevance" {
		sig := opts.Signals
		r.Signals = SignalValues{
			Branch:        sig.Branch,
			Subfolder:     sig.SubfolderPath,
			ModifiedFiles: len(sig.ModifiedFiles),
			Query:         strings.TrimSpace(sig.Query),
		}
		if sig.Branch != "" {
			r.Signals.BranchTokens = sig.BranchTokens
		}
		n := len(sig.ModifiedFiles)
		if n > maxReportedFiles {
			n = maxReportedFiles
		}
		r.Signals.FileNames = append([]string(nil), sig.ModifiedFiles[:n]...)
	}
	return r
}
