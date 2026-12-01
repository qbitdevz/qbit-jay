// Package localdash renders the read-only pages of the local `qbit-jay serve`
// dashboard. Unlike internal/cloud/dashboard it has no login, no session and no
// JavaScript: the server on the developer's machine renders each page from the
// same store and ranker code the HTTP API uses. Pages are templ components
// (checked-in generated code, see GenerateCommand) over one embedded stylesheet
// built from the design-system tokens (design/system.md); nothing is fetched
// at run time, fonts included.
package localdash

import (
	_ "embed"
	"net/url"
	"strconv"
	"strings"

	"github.com/qbitdevz/qbit-jay/internal/qbit/ctxrank"
	"github.com/qbitdevz/qbit-jay/internal/store"
)

// GenerateCommand regenerates the *_templ.go files after editing a .templ file.
const GenerateCommand = "go tool templ generate -path ./internal/localdash"

//go:embed context.css
var contextCSS string

// States of the context page.
const (
	StateIdle  = "idle"  // no project chosen yet
	StateOK    = "ok"    // memories to show
	StateEmpty = "empty" // the project has no memories to inject
	StateError = "error" // the context could not be built
)

// Input is what the form sends. Every field is optional text.
type Input struct {
	Project string
	Cwd     string
	Query   string
	// Ranker is "", "relevance" or "recency"; "" means the configured ranker.
	Ranker string
}

// ContextView is everything the context page needs.
type ContextView struct {
	State    string
	Input    Input
	Projects []string
	// Project is the resolved project name (may differ from Input.Project when
	// it was detected from the working directory).
	Project string
	// Ranker is the ranker that ran, Configured the one the environment selects.
	Ranker     string
	Configured string
	Items      []store.ContextItem
	Report     ctxrank.Report
	// ErrorTitle and ErrorDetail describe StateError.
	ErrorTitle  string
	ErrorDetail string
}

// Preview reports whether the ranker in use is not the configured one.
func (v ContextView) Preview() bool { return v.Ranker != "" && v.Ranker != v.Configured }

// Chip is one reason label with the number of memories it explains.
type Chip struct {
	Label  string
	Count  int
	Signal bool
}

// signalOrder is the display order of the signal reasons; "reciente" goes last.
var signalOrder = []string{store.ReasonBranch, store.ReasonFile, store.ReasonSubfolder, store.ReasonODD, store.ReasonQuery}

// Chips lists the reasons with at least one memory, signals first.
func (v ContextView) Chips() []Chip {
	var out []Chip
	for _, r := range signalOrder {
		if n := v.Report.ReasonCounts[r]; n > 0 {
			out = append(out, Chip{Label: r, Count: n, Signal: true})
		}
	}
	if n := v.Report.ReasonCounts[store.ReasonRecent]; n > 0 {
		out = append(out, Chip{Label: store.ReasonRecent, Count: n})
	}
	return out
}

// AnySignal reports whether some memory was picked for a reason other than recency.
func (v ContextView) AnySignal() bool {
	for _, c := range v.Chips() {
		if c.Signal {
			return true
		}
	}
	return false
}

// HasBudget reports whether the page may compare the bytes used with a budget:
// only a ranker that held its selection to one reports it (recency does not,
// and its "budget" would just echo the bytes used, a meter stuck at 100 %).
func (v ContextView) HasBudget() bool {
	return v.Report.BudgetSource == store.BudgetSourceRanker && v.Report.BudgetBytes > 0
}

// Percent is the share of the budget used, 0 to 100.
func (v ContextView) Percent() int {
	if !v.HasBudget() {
		return 0
	}
	p := v.Report.BytesUsed * 100 / v.Report.BudgetBytes
	if p > 100 {
		p = 100
	}
	return p
}

// Number formats n with thousands separators.
func Number(n int) string {
	s := strconv.Itoa(n)
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	if neg {
		s = "-" + s
	}
	return s
}

// Pos is the two-digit injection position.
func Pos(i int) string {
	if i < 9 {
		return "0" + strconv.Itoa(i+1)
	}
	return strconv.Itoa(i + 1)
}

// Meta is the small line under a title: type, numeric id, sync id.
func Meta(it store.ContextItem) string {
	parts := []string{it.Type, "#" + strconv.FormatInt(it.ID, 10)}
	if it.SyncID != "" {
		parts = append(parts, it.SyncID)
	}
	return strings.Join(parts, " · ")
}

// Href builds a link back to the page with the form values and a ranker.
func (v ContextView) Href(ranker string) string {
	q := url.Values{}
	project := v.Input.Project
	if project == "" {
		project = v.Project
	}
	if project != "" {
		q.Set("project", project)
	}
	if v.Input.Cwd != "" {
		q.Set("cwd", v.Input.Cwd)
	}
	if v.Input.Query != "" {
		q.Set("query", v.Input.Query)
	}
	if ranker != "" {
		q.Set("ranker", ranker)
	}
	if len(q) == 0 {
		return "/dashboard/context"
	}
	return "/dashboard/context?" + q.Encode()
}

// RankerOptionLabel names a form option for the ranker select: the empty
// value follows the configuration, the configured ranker says so, anything
// else is a preview.
func (v ContextView) RankerOptionLabel(value string) string {
	if value == "" {
		return "Configured (" + v.Configured + ")"
	}
	label := strings.ToUpper(value[:1]) + value[1:]
	if value == v.Configured {
		return label + " (configured)"
	}
	return label + " (preview)"
}

// ShownFiles are the modified-file names echoed on the page.
func (v ContextView) ShownFiles() string {
	names := v.Report.Signals.FileNames
	if len(names) > 3 {
		names = names[:3]
	}
	s := strings.Join(names, ", ")
	if extra := v.Report.Signals.ModifiedFiles - len(names); extra > 0 {
		s += " +" + strconv.Itoa(extra)
	}
	return s
}
