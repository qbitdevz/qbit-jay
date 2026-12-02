//go:build eval

package eval

import (
	"context"
	"fmt"
	"strings"
)

// Variant is one way of answering the E2 queries: how the agent step rewrites
// the query (and picks the match mode), and what search runs.
type Variant struct {
	Name string
	// Prep is the agent step; it returns the query and the match mode the
	// tool call would carry. nil means the query is sent as written, in the
	// default mode of the run.
	Prep   func(q FixtureQuery, mode string) (string, string)
	Search Searcher
}

// M41Result is the E2 outcome of one variant, by direction (query language
// against memory language), by direction and kind, and overall.
type M41Result struct {
	Name        string               `json:"name"`
	Size        int                  `json:"size"`
	Overall     E2Metrics            `json:"overall"`
	ByDirection map[string]E2Metrics `json:"by_direction"`
	ByDirKind   map[string]E2Metrics `json:"by_direction_kind"`
	// Ranks keeps, per fixture query index, the rank of the target (0 = not in
	// the first 10), so two variants can be compared query by query.
	Ranks []int `json:"-"`
}

// RunM41 is RunE2 with a Variant in place of the store call.
func RunM41(l *Loaded, c *Corpus, f *Fixture, v Variant, mode string) (M41Result, error) {
	byKey := map[string]Memory{}
	for _, m := range c.Memories[:f.Memories] {
		byKey[m.Key] = m
	}
	overall := &e2acc{}
	byDir := map[string]*e2acc{}
	byDK := map[string]*e2acc{}
	get := func(m map[string]*e2acc, k string) *e2acc {
		if m[k] == nil {
			m[k] = &e2acc{}
		}
		return m[k]
	}
	res := M41Result{Name: v.Name, Size: len(c.Memories)}
	for _, q := range f.Queries {
		target, ok := byKey[q.Mem]
		if !ok {
			return res, fmt.Errorf("fixture names unknown memory %s", q.Mem)
		}
		query, m := q.Query, mode
		if v.Prep != nil {
			query, m = v.Prep(q, mode)
		}
		ids, err := v.Search(context.Background(), l, query, target.Project, m)
		if err != nil {
			return res, fmt.Errorf("%s: search %q: %w", v.Name, query, err)
		}
		rank := 0
		for i, id := range ids {
			if id == l.IDs[target.Index] {
				rank = i + 1
				break
			}
		}
		res.Ranks = append(res.Ranks, rank)
		dir := q.Lang + "_query_vs_" + target.Lang + "_memory"
		overall.add(rank, len(ids))
		get(byDir, dir).add(rank, len(ids))
		get(byDK, dir+"/"+q.Kind).add(rank, len(ids))
	}
	res.Overall = overall.metrics()
	res.ByDirection, res.ByDirKind = map[string]E2Metrics{}, map[string]E2Metrics{}
	for k, a := range byDir {
		res.ByDirection[k] = a.metrics()
	}
	for k, a := range byDK {
		res.ByDirKind[k] = a.metrics()
	}
	return res, nil
}

// AgentPrep builds the agent step for one of the three protocols.
//
//	"expand-any": Spanish query + English terms + synonyms, match_mode any
//	"expand-all": the same text, the default match mode (the agent ignored the hint)
//	"expand-any-kw", "expand-all-kw": the same with the Spanish function words left out
//	"translate":  English terms only, default mode
//
// English queries are left alone: the description only concerns other languages.
func AgentPrep(a *AgentFixture, protocol string) func(FixtureQuery, string) (string, string) {
	return func(q FixtureQuery, mode string) (string, string) {
		e, ok := a.Lookup(q)
		if !ok {
			return q.Query, mode
		}
		switch protocol {
		case "expand-any":
			return strings.TrimSpace(q.Query + " " + e.English + " " + e.Synonyms), "any"
		case "expand-all":
			return strings.TrimSpace(q.Query + " " + e.English + " " + e.Synonyms), mode
		case "expand-any-kw", "expand-all-kw":
			// An agent that writes a keyword query: the content words of the
			// Spanish text (function words dropped), then the English terms.
			var kept []string
			for _, w := range tokenize(q.Query) {
				if !stopwords()[w] {
					kept = append(kept, w)
				}
			}
			text := strings.TrimSpace(strings.Join(kept, " ") + " " + e.English + " " + e.Synonyms)
			if protocol == "expand-any-kw" {
				return text, "any"
			}
			return text, mode
		case "translate":
			return e.English, mode
		}
		panic("unknown protocol " + protocol)
	}
}
