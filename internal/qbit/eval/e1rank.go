//go:build eval

package eval

import (
	"fmt"
	"hash/fnv"
	"regexp"
	"strings"
	"time"

	"github.com/qbitdevz/qbit-jay/internal/qbit/ctxrank"
	"github.com/qbitdevz/qbit-jay/internal/store"
)

// E1 with signals (spec M3, S8). The same synthetic corpus and audit as RunE1,
// but at every audited session start the real FormatContextWithOptions runs
// with several rankers, so the strategies are compared on the same states:
//
//   - recency: upstream (nil ranker, no signals);
//   - relevance with the signals removed (the fallback; must equal recency);
//   - relevance with the signals the session would have, with and without a
//     `query`, and with each git-style signal alone (ablation).
//
// Signals are injected through ContextOptions.Signals, the ranker's own input,
// not through git. They are derived from the generator's ground truth the way a
// person's working state would follow from what they work on, never from the
// ids or titles of the needed memories; see SignalsFor.

// SignalWorld sets how often and how faithfully the working state shows what a
// session is about. Like recencyBias in the corpus, these are parameters of the
// synthetic world, not measurements of real behaviour.
type SignalWorld struct {
	Name string
	// Share is the probability that each of branch, modified files and working
	// subfolder carries a signal at all (otherwise: `main`, a clean tree, the
	// repository root).
	Share float64
	// Noise is the probability that a present signal is stale and names another,
	// random component instead of the one the session works on.
	Noise float64
}

// SignalWorlds are the worlds E1-with-signals runs. "realistic" is the
// headline; "ideal" is the upper bound (every signal present and correct).
var SignalWorlds = []SignalWorld{
	{Name: "realistic", Share: 0.7, Noise: 0.25},
	{Name: "ideal", Share: 1, Noise: 0},
}

// SessionSignals is the working state replayed at one session start, in the
// shape git would report it, plus the caller's query.
type SessionSignals struct {
	Branch string   // "" = generic branch
	Rel    string   // working directory relative to the repository root
	Files  []string // repo-relative modified files
	Query  string   // first prompt of the session
}

func hashID(s string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(s))
	return h.Sum64()
}

func featureSlug(name string) string { return slug(name) }

// SignalsFor derives the working state of a session from the corpus ground
// truth. A session works on one feature: the component of the first memory it
// revises (or of the first it creates, for sessions that revise nothing). A
// person on that feature would have
//
//   - a branch named after the feature (feat/<component>), in the language the
//     session is in;
//   - the feature's source files modified (src/<component>/handler.ts and its
//     test, plus package.json), in English, as code is;
//   - their terminal in src/<component>.
//
// The ids and titles of the needed memories never appear; the memories carry
// the component name in their title and topic key, as real memories carry the
// feature they are about. Each of the three signals is independently absent
// (1-Share) or stale (Noise, naming a random other component). The query is the
// first prompt of the session, written by the generator's own prompt logic.
// Draws use the same random numbers in every world, so a world with a higher
// Share and a lower Noise is a strict superset of another.
func SignalsFor(c *Corpus, p SessionPlan, w SignalWorld) SessionSignals {
	r := newRand(c.Seed, 8101, hashID(p.ID))
	// Fixed draw order, whatever the world.
	var present, stale [3]float64
	var other [3]int
	for k := range 3 {
		present[k], stale[k], other[k] = r.Float64(), r.Float64(), r.IntN(len(components))
	}
	focus := -1
	switch {
	case len(p.Revises) > 0:
		focus = c.Memories[p.Revises[0].Mem].Comp
	case len(p.Saves) > 0:
		focus = c.Memories[p.Saves[0].Mem].Comp
	}
	var ss SessionSignals
	if len(p.Prompts) > 0 {
		ss.Query = p.Prompts[0].Text
	}
	if focus < 0 {
		return ss
	}
	comp := func(k int) int {
		if stale[k] < w.Noise {
			return other[k]
		}
		return focus
	}
	if present[0] < w.Share {
		name := components[comp(0)].en
		if p.Lang == "es" {
			name = components[comp(0)].es
		}
		ss.Branch = "feat/" + featureSlug(name)
	}
	if present[1] < w.Share {
		dir := "src/" + featureSlug(components[comp(1)].en)
		ss.Files = []string{dir + "/handler.ts", dir + "/handler.test.ts", "package.json"}
	}
	if present[2] < w.Share {
		ss.Rel = "src/" + featureSlug(components[comp(2)].en)
	}
	return ss
}

// Signal parts used by the ablation strategies.
const (
	partBranch = 1 << iota
	partFiles
	partSub
	partQuery
	partGit = partBranch | partFiles | partSub
)

// Signals builds the ranker input from the chosen parts, through the same
// derivation production uses for live git output.
func (ss SessionSignals) Signals(parts int) store.ContextSignals {
	var branch, rel string
	var files []string
	if parts&partBranch != 0 {
		branch = ss.Branch
	}
	if parts&partFiles != 0 {
		files = ss.Files
	}
	if parts&partSub != 0 {
		rel = ss.Rel
	}
	sig := ctxrank.SignalsFromStatus(rel, branch, files)
	if parts&partQuery != 0 {
		sig.Query = ss.Query
	}
	return sig
}

// rankStrategy is one way of building the context.
type rankStrategy struct {
	Name    string
	Budgets []int
	World   string // "" = no world signals
	Parts   int
	Ranker  bool // false = upstream recency
}

const (
	stratRecency = "recency"
	stratNone    = "relevance, signals removed"
)

func rankStrategies() []rankStrategy {
	all := E1Budgets
	head := []int{4096, 16384}
	one := []int{16384}
	out := []rankStrategy{
		{Name: stratRecency, Budgets: all},
		{Name: stratNone, Budgets: all, Ranker: true},
	}
	for _, w := range SignalWorlds {
		out = append(out,
			rankStrategy{Name: "relevance, " + w.Name + ", query only", Budgets: head, World: w.Name, Parts: partQuery, Ranker: true},
			rankStrategy{Name: "relevance, " + w.Name + ", git signals", Budgets: all, World: w.Name, Parts: partGit, Ranker: true},
			rankStrategy{Name: "relevance, " + w.Name + ", git signals + query", Budgets: all, World: w.Name, Parts: partGit | partQuery, Ranker: true},
			rankStrategy{Name: "relevance, " + w.Name + ", branch only", Budgets: one, World: w.Name, Parts: partBranch, Ranker: true},
			rankStrategy{Name: "relevance, " + w.Name + ", files only", Budgets: one, World: w.Name, Parts: partFiles, Ranker: true},
			rankStrategy{Name: "relevance, " + w.Name + ", subfolder only", Budgets: one, World: w.Name, Parts: partSub, Ranker: true},
		)
	}
	return out
}

// options builds the store options of a strategy at one session start. The
// ranker's clock is the replayed instant, so the "active ODD mirror" window is
// judged on the corpus' own dates, not on today's.
func (s rankStrategy) options(budget int, sigs map[string]SessionSignals, now time.Time) store.ContextOptions {
	o := store.ContextOptions{MaxBytes: budget, Pinned: 20}
	if s.Ranker {
		o.Ranker = store.RelevanceContextRanker{Now: func() time.Time { return now }}
		if s.World != "" {
			o.Signals = sigs[s.World].Signals(s.Parts)
		}
	}
	return o
}

// ctxSummary is what the audit needs from one rendered context.
type ctxSummary struct {
	bytes  int
	titles map[string]bool
	obs    uint64 // hash of the "Recent Observations" section
	obsLen int
}

var boldRE = regexp.MustCompile(`\*\*([^*\n]+)\*\*`)

func summarize(text string) ctxSummary {
	s := ctxSummary{bytes: len(text), titles: map[string]bool{}}
	for _, m := range boldRE.FindAllStringSubmatch(text, -1) {
		s.titles[m[1]] = true
	}
	if i := strings.Index(text, "### Recent Observations\n"); i >= 0 {
		sec := text[i:]
		if j := strings.Index(sec[4:], "\n### "); j >= 0 {
			sec = sec[:j+4]
		}
		s.obs, s.obsLen = hashID(sec), len(sec)
	}
	return s
}

// RankRow is the outcome of one strategy at one budget.
type RankRow struct {
	Strategy  string  `json:"strategy"`
	Budget    int     `json:"budget_bytes"`
	Hit       float64 `json:"hit_rate"`
	Recall    float64 `json:"recall_within_budget"`
	MeanBytes float64 `json:"mean_bytes"`
	// BytesOver counts sessions whose context is larger than recency's.
	BytesOver int `json:"sessions_bytes_over_recency"`
	// ObsDiffer counts sessions whose observations section differs from
	// recency's.
	ObsDiffer int `json:"sessions_observations_differ_from_recency"`
}

// RankResult is E1 with signals on one corpus.
type RankResult struct {
	Size       int           `json:"size"`
	Sessions   int           `json:"sessions"`
	MeanNeeded float64       `json:"mean_needed_per_session"`
	Worlds     []SignalWorld `json:"worlds"`
	Rows       []RankRow     `json:"rows"`
	// SignalCoverage is, per world, the share of audited sessions with a
	// non-empty branch / files / subfolder signal.
	SignalCoverage map[string][3]float64 `json:"signal_coverage_branch_files_subfolder"`
}

// Row returns the row of a strategy at a budget.
func (r RankResult) Row(strategy string, budget int) (RankRow, bool) {
	for _, x := range r.Rows {
		if x.Strategy == strategy && x.Budget == budget {
			return x, true
		}
	}
	return RankRow{}, false
}

// RunE1Rank replays c into a fresh store under dir and measures every strategy
// at the start of every audited session.
func RunE1Rank(c *Corpus, dir string) (RankResult, error) {
	plans := Plan(c)
	l, err := Open(dir)
	if err != nil {
		return RankResult{}, err
	}
	defer func() { _ = l.Close() }()

	strategies := rankStrategies()
	type key struct {
		strat  string
		budget int
	}
	taken := map[string]map[key]ctxSummary{}
	signalsOf := map[string]map[string]SessionSignals{}
	probe := func(p SessionPlan) error {
		if !p.Ended || len(p.Prompts) == 0 || len(p.Revises) == 0 {
			return nil
		}
		sigs := map[string]SessionSignals{}
		for _, w := range SignalWorlds {
			sigs[w.Name] = SignalsFor(c, p, w)
		}
		signalsOf[p.ID] = sigs
		got := map[key]ctxSummary{}
		for _, s := range strategies {
			for _, b := range s.Budgets {
				text, err := l.Store.FormatContextWithOptions(p.Project, "", s.options(b, sigs, p.Start))
				if err != nil {
					return fmt.Errorf("%s: %w", s.Name, err)
				}
				got[key{s.Name, b}] = summarize(text)
			}
		}
		taken[p.ID] = got
		return nil
	}
	if err := l.Replay(c, plans, probe); err != nil {
		return RankResult{}, err
	}
	audited, err := AuditSessions(l.RawDB())
	if err != nil {
		return RankResult{}, err
	}

	res := RankResult{Size: len(c.Memories), Sessions: len(audited), Worlds: SignalWorlds, SignalCoverage: map[string][3]float64{}}
	accs := map[key]*acc{}
	over := map[key]int{}
	differ := map[key]int{}
	needed := 0
	var cover = map[string]*[3]int{}
	for _, w := range SignalWorlds {
		cover[w.Name] = &[3]int{}
	}
	for _, a := range audited {
		got, ok := taken[a.ID]
		if !ok {
			return res, fmt.Errorf("audit selected session %s but the replay took no context for it", a.ID)
		}
		needed += len(a.Needed)
		for _, w := range SignalWorlds {
			ss := signalsOf[a.ID][w.Name]
			if ss.Branch != "" {
				cover[w.Name][0]++
			}
			if len(ss.Files) > 0 {
				cover[w.Name][1]++
			}
			if ss.Rel != "" {
				cover[w.Name][2]++
			}
		}
		for _, s := range strategies {
			for _, b := range s.Budgets {
				k := key{s.Name, b}
				sum := got[k]
				found := 0
				for _, n := range a.Needed {
					if sum.titles[n.Title] {
						found++
					}
				}
				if accs[k] == nil {
					accs[k] = &acc{}
				}
				accs[k].add(found, len(a.Needed), sum.bytes)
				base := got[key{stratRecency, b}]
				if sum.bytes > base.bytes {
					over[k]++
				}
				if sum.obs != base.obs {
					differ[k]++
				}
			}
		}
	}
	if len(audited) > 0 {
		res.MeanNeeded = float64(needed) / float64(len(audited))
		for _, w := range SignalWorlds {
			cv := cover[w.Name]
			res.SignalCoverage[w.Name] = [3]float64{
				float64(cv[0]) / float64(len(audited)), float64(cv[1]) / float64(len(audited)), float64(cv[2]) / float64(len(audited))}
		}
	}
	for _, s := range strategies {
		for _, b := range s.Budgets {
			k := key{s.Name, b}
			if accs[k] == nil {
				accs[k] = &acc{}
			}
			r := accs[k].row(b)
			res.Rows = append(res.Rows, RankRow{Strategy: s.Name, Budget: b, Hit: r.Hit, Recall: r.Recall,
				MeanBytes: r.MeanBytes, BytesOver: over[k], ObsDiffer: differ[k]})
		}
	}
	return res, nil
}
