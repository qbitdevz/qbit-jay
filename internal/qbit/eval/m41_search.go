//go:build eval

package eval

import (
	"context"
	"fmt"
	"strings"

	"github.com/qbitdevz/qbit-jay/internal/store"
)

// The ranking SQL of Store.SearchPreviewsContext (store.go,
// buildSearchFTSQueryWithColumns) with the MATCH expression as a parameter, so
// the experiment can hand the store's own ranking an expanded expression
// without touching the store. TestM41RawEquivalence checks that, for the
// expression the store builds itself, the ids and their order are identical on
// all 450 queries in both match modes; if the store's constants change that
// test fails.
const (
	m41TitleW    = 5.0
	m41ContentW  = 1.0
	m41TopicW    = 3.0
	m41Pinned    = 0.10
	m41Recency   = 0.06
	m41HalfScore = 30.0
	m41Stability = 0.04
	m41StabScale = 4.0
)

func m41SQL() string {
	raw := fmt.Sprintf("bm25(observations_fts, %.1f, %.1f, 0.0, 0.0, 0.0, %.1f)", m41TitleW, m41ContentW, m41TopicW)
	composite := fmt.Sprintf(`
		%s * (
			1.0 +
			CASE WHEN o.pinned THEN %.2f ELSE 0.0 END +
			%.2f * (1.0 / (1.0 + MAX(0.0, julianday('now') - COALESCE(julianday(o.last_seen_at), julianday(o.updated_at), julianday(o.created_at), julianday('now'))) / %.1f)) +
			%.2f * ((MAX(0, COALESCE(o.revision_count, 0)) + MAX(0, COALESCE(o.duplicate_count, 0))) / (MAX(0, COALESCE(o.revision_count, 0)) + MAX(0, COALESCE(o.duplicate_count, 0)) + %.1f))
		)`, raw, m41Pinned, m41Recency, m41HalfScore, m41Stability, m41StabScale)
	return `SELECT o.id FROM observations_fts fts
		CROSS JOIN observations o ON o.id = fts.rowid
		WHERE observations_fts MATCH ? AND o.deleted_at IS NULL AND LOWER(o.project) = ?
		ORDER BY ` + composite + ` ASC, COALESCE(NULLIF(o.sync_id, ''), printf('%020d', o.id)) ASC, o.id ASC LIMIT ?`
}

// rawIDs runs one MATCH expression through the ranking above.
func rawIDs(ctx context.Context, l *Loaded, match, project string, limit int) ([]int64, error) {
	proj, _ := store.NormalizeProject(project)
	rows, err := l.RawDB().QueryContext(ctx, m41SQL(), match, proj, limit)
	if err != nil {
		return nil, fmt.Errorf("match %q: %w", match, err)
	}
	defer func() { _ = rows.Close() }()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// Searcher answers one query for one project with at most 10 ids, best first.
type Searcher func(ctx context.Context, l *Loaded, query, project, mode string) ([]int64, error)

// StoreSearch is the product today: Store.SearchPreviewsContext.
func StoreSearch(ctx context.Context, l *Loaded, query, project, mode string) ([]int64, error) {
	res, err := l.Store.SearchPreviewsContext(ctx, query, store.SearchOptions{Project: project, Limit: 10, MatchMode: mode})
	if err != nil {
		return nil, err
	}
	ids := make([]int64, len(res))
	for i, r := range res {
		ids[i] = r.ID
	}
	return ids, nil
}

// RawPlainSearch is the store's expression through the experiment's SQL.
func RawPlainSearch(ctx context.Context, l *Loaded, query, project, mode string) ([]int64, error) {
	if HasShortTerm(query) || strings.Contains(query, "/") {
		return StoreSearch(ctx, l, query, project, mode)
	}
	match := PlainAll(query)
	if mode == "any" {
		match = PlainAny(query)
	}
	return rawIDs(ctx, l, match, project, 10)
}

// Policy is how the expanded results meet the original ones.
type Policy int

const (
	// Blend ranks the expanded query alone: original words and their
	// alternatives compete in one bm25 ranking.
	Blend Policy = iota
	// Append keeps the original results exactly as the store returns them and
	// fills the remaining slots, up to 10, with expansion-only matches. The
	// original words keep the higher weight by construction: nothing the
	// original query found can be displaced.
	Append
	// Tiered is Append with a third tier: when the original and the expanded
	// AND queries together still leave slots, the expanded query in "any" form
	// fills them. Each tier only adds behind the previous one.
	Tiered
	// Lean is Append that skips the second query when the plan changes
	// nothing that matters: no stopword was dropped and no table entry
	// applied (stemming alone does not justify a second round trip).
	Lean
	// Sparse is Append that only runs when the original query returned fewer
	// than five results: with five or more, an appended result could never
	// reach the top 5, so recall@5 is the same as Append and the second query
	// is saved.
	Sparse
)

// ExpandSearch is the local expansion in front of the store.
func ExpandSearch(o ExpandOpts, p Policy) Searcher {
	return func(ctx context.Context, l *Loaded, query, project, mode string) ([]int64, error) {
		cs, ok := o.Plan(query)
		if !ok || strings.Contains(query, "/") {
			return StoreSearch(ctx, l, query, project, mode)
		}
		match := RenderAll(cs)
		if mode == "any" {
			match = RenderAny(cs)
		}
		if p == Blend {
			return rawIDs(ctx, l, match, project, 10)
		}
		if p == Tiered && mode == "any" {
			p = Append // the expanded query is already the "any" form
		}
		orig, err := StoreSearch(ctx, l, query, project, mode)
		if err != nil {
			return nil, err
		}
		if len(orig) >= 10 {
			return orig, nil
		}
		if p == Lean && !worthExpanding(cs, query) {
			return orig, nil
		}
		if p == Sparse && len(orig) >= 5 {
			return orig, nil
		}
		more, err := rawIDs(ctx, l, match, project, 10)
		if err != nil {
			return nil, err
		}
		seen := map[int64]bool{}
		for _, id := range orig {
			seen[id] = true
		}
		fill := func(more []int64) {
			for _, id := range more {
				if len(orig) >= 10 {
					break
				}
				if !seen[id] {
					seen[id] = true
					orig = append(orig, id)
				}
			}
		}
		fill(more)
		if p == Tiered && len(orig) < 10 {
			any, err := rawIDs(ctx, l, RenderAny(cs), project, 10)
			if err != nil {
				return nil, err
			}
			fill(any)
		}
		return orig, nil
	}
}

// worthExpanding reports whether the plan differs from the original query in
// a way that can change the result set: a table alternative, or a function
// word that the original query required.
func worthExpanding(cs []concept, query string) bool {
	for _, c := range cs {
		if len(c.alts) > 1 {
			return true
		}
	}
	for _, t := range tokenize(query) {
		if stopwords()[t] {
			return true
		}
	}
	return false
}
