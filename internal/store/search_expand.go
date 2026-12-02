package store

import (
	"context"
	"fmt"
	"strings"

	"github.com/qbitdevz/qbit-jay/internal/qbit/queryexpand"
)

// M4.1 (B): tiered query expansion for mem_search.
//
// The search answers the query as written first. When that leaves fewer
// results than the limit, the results of two more queries are appended, never
// in front of the first ones and never repeating them:
//
//	expanded     every word of the query, stemmed and with the English
//	             equivalents of the Spanish vocabulary, all required
//	             (match_mode all), or any of them (match_mode any)
//	approximate  with match_mode all only: any word of that expansion
//
// Each appended result carries its tier in Match; results of the query as
// written have Match == "".

// Match markers of results that the query as written did not return.
const (
	MatchExpanded    = "expanded"
	MatchApproximate = "approximate"
)

// SearchExpandMode selects whether mem_search expands the query.
type SearchExpandMode string

const (
	// SearchExpandOff (the zero value) never expands. The library default is
	// off so that a store opened in a test behaves as before; qbit-jay's
	// commands select auto (the default) or off through
	// QBIT_JAY_SEARCH_EXPAND.
	SearchExpandOff SearchExpandMode = ""
	// SearchExpandAuto appends the expanded and approximate tiers.
	SearchExpandAuto SearchExpandMode = "auto"
)

// ParseSearchExpandMode maps the value of QBIT_JAY_SEARCH_EXPAND: "off" (any
// case, also 0, false, no) disables the expansion; "", "auto" and anything
// else select the default, auto.
func ParseSearchExpandMode(v string) SearchExpandMode {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "off", "0", "false", "no":
		return SearchExpandOff
	}
	return SearchExpandAuto
}

type expansionTier struct {
	fts   string // FTS5 expression
	match string // MatchExpanded or MatchApproximate
}

// expansionTiers returns the tiers to run after the original query, in order.
// originalFTS is the FTS5 expression the original query ran with; it is empty
// when the original went through the LIKE fallback, which is not expanded.
func (s *Store) expansionTiers(query, originalFTS string, opts SearchOptions) []expansionTier {
	if s.cfg.SearchExpand != SearchExpandAuto || originalFTS == "" || strings.Contains(query, "/") {
		return nil
	}
	plan, ok := queryexpand.Expand(query)
	if !ok {
		return nil
	}
	var tiers []expansionTier
	last := originalFTS
	add := func(fts, match string) {
		if fts != "" && fts != last {
			tiers = append(tiers, expansionTier{fts: fts, match: match})
			last = fts
		}
	}
	if opts.MatchMode == "any" {
		add(plan.Any(), MatchExpanded)
	} else {
		add(plan.All(), MatchExpanded)
		add(plan.Any(), MatchApproximate)
	}
	return tiers
}

// runExpansionTiers appends the results of each tier to results until limit,
// skipping ids already present and marking each appended result with its tier.
// fetch runs one tier's SQL. A tier that fails is skipped (the original results
// are already a complete answer); a cancelled context is returned.
func runExpansionTiers[T any](ctx context.Context, tiers []expansionTier, results []T, limit int,
	idOf func(T) int64, mark func(*T, string), fetch func(expansionTier) ([]T, error)) ([]T, error) {
	seen := make(map[int64]bool, len(results))
	for _, r := range results {
		seen[idOf(r)] = true
	}
	for _, tier := range tiers {
		if len(results) >= limit {
			break
		}
		rows, err := fetch(tier)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, ctxErr
			}
			continue
		}
		for _, r := range rows {
			if len(results) >= limit {
				break
			}
			if id := idOf(r); !seen[id] {
				seen[id] = true
				mark(&r, tier.match)
				results = append(results, r)
			}
		}
	}
	return results, nil
}

// fetchPreviewTier runs one tier for SearchPreviewsContext.
func (s *Store) fetchPreviewTier(ctx context.Context, tier expansionTier, opts SearchOptions, limit int) ([]SearchPreviewResult, error) {
	sqlQ, args := buildSearchPreviewFTSQuery(tier.fts, opts, limit)
	rows, err := s.queryItContextHook(ctx, sqlQ, args...)
	if err != nil {
		return nil, fmt.Errorf("search expansion: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []SearchPreviewResult
	for rows.Next() {
		var r SearchPreviewResult
		if err := scanSearchPreviewRow(rows, &r, true); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// fetchObservationTier runs one tier for SearchContext.
func (s *Store) fetchObservationTier(ctx context.Context, tier expansionTier, opts SearchOptions, limit int) ([]SearchResult, error) {
	sqlQ, args := buildSearchFTSQuery(tier.fts, opts, limit)
	rows, err := s.queryItContextHook(ctx, sqlQ, args...)
	if err != nil {
		return nil, fmt.Errorf("search expansion: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []SearchResult
	for rows.Next() {
		var sr SearchResult
		if err := rows.Scan(
			&sr.ID, &sr.SyncID, &sr.SessionID, &sr.Type, &sr.Title, &sr.Content,
			&sr.ToolName, &sr.Project, &sr.Scope, &sr.Org, &sr.TopicKey, &sr.RevisionCount, &sr.DuplicateCount,
			&sr.LastSeenAt, &sr.ReviewAfter, &sr.Pinned, &sr.CreatedAt, &sr.UpdatedAt, &sr.DeletedAt, &sr.SupersededBySyncID,
			&sr.Rank,
		); err != nil {
			return nil, err
		}
		out = append(out, sr)
	}
	return out, rows.Err()
}
