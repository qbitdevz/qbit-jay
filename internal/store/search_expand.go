package store

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"

	"github.com/qbitdevz/qbit-jay/internal/qbit/queryexpand"
)

// M4.1 (B): tiered query expansion for mem_search.
//
// The search answers the query as written first. When that returns fewer than
// searchExpandBelow results (none or one, or fewer than the limit if lower),
// the results of two more queries are appended up to the limit, never
// in front of the first ones and never repeating them:
//
//	expanded     when the vocabulary translates at least one word: every word
//	             of the query, stemmed and with the English equivalents of the
//	             Spanish vocabulary, all required (match_mode all), or any of
//	             them (match_mode any)
//	approximate  with match_mode all only: any word of that expansion
//
// Each appended result carries its tier in Match; results of the query as
// written have Match == "".

// searchTextFor is the text the FTS5 or LIKE query is built from (M4.1 A). In
// match_mode all, function words and the punctuation around words are dropped
// (queryexpand.Clean): a word fewer results can satisfy is only a loss when it
// was a requirement, and every query measured kept its top-5 results.
//
// In match_mode any the query is used as written. An OR query returns the limit
// nearly always, so dropping a word cannot add a result, only re-rank the ones
// it had: a short word sent the query to the recency-ordered LIKE scan, whose
// newest-first order the bm25 ranking does not reproduce, and a function word
// such as "para" was a term that ranked the memories containing it. Two queries
// of the second held-out set lost their top-5 result that way. Keeping the
// query as written makes the any-mode results identical to those before M4.1,
// which gives up the any-mode gain the cleaning had (BASELINE, M4.1).
func searchTextFor(query, matchMode string) string {
	if matchMode == "any" {
		return query
	}
	return queryexpand.Clean(query)
}

// searchExpandBelow is how few original results trigger the expansion: fewer
// than this many (or than the limit, when that is lower), that is none or one.
// Every tier costs about as much as the query itself and the loose approximate
// tier more, so expanding every search that returns fewer results than its
// limit made the p95 of the M11 workload 45 % lower than Engram's instead of
// the 50 % the gate asks for (floor 5: -44 %, 3: -48 %, 2: -61 %, 1: -66 %;
// docs/qbit/BASELINE.md, M4.1). Searches that return several results, however
// few, are already answered. Once triggered, the tiers fill up to the limit.
const searchExpandBelow = 2

// expandBelow is the trigger of this store: Config.SearchExpandBelow, or
// searchExpandBelow when that is zero.
func (s *Store) expandBelow() int {
	if s.cfg.SearchExpandBelow > 0 {
		return s.cfg.SearchExpandBelow
	}
	return searchExpandBelow
}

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
	// One OR phrase per word and per alternative: a query over the term cap
	// (the one the LIKE fallback has always had) is answered as written only.
	if len(searchTerms(query)) > maxFTSShortTermQueryTerms {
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
	// The expanded tier exists to find what the vocabulary translates. A plan
	// that only stems the words would run a second query, as costly as the
	// first, for little: its rows still come in through the approximate fill.
	switch opts.MatchMode {
	case "any":
		if plan.Translated() {
			add(plan.Any(), MatchExpanded)
		}
	default:
		if plan.Translated() {
			add(plan.All(), MatchExpanded)
		}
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
			logTierFailure(err)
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

// tierFailures remembers which kinds of tier failure were already logged.
var tierFailures sync.Map

// logTierFailure logs a failing expansion tier once per error kind (its
// message), not once per query: the search goes on with the original results,
// so the failure is invisible to the caller, but a broken tier (a malformed
// expression, a locked database) must not stay silent forever, and a loop of
// searches must not flood the log.
func logTierFailure(err error) {
	if _, seen := tierFailures.LoadOrStore(err.Error(), true); !seen {
		log.Printf("[store] search expansion tier failed (logged once per error kind): %v", err)
	}
}

// tierRanking runs one tier's FTS5 ranking selecting only the id. Selecting the
// preview or the content here would make SQLite carry them through the sort
// for every row that matches, which for the loose "approximate" tier is most of
// the project, and selecting the bm25 rank would compute it twice per row; the
// rows are read afterwards for the few ids that survive the limit. The ids come
// in the order of the same composite ranking the original query uses. Results
// found by a tier therefore carry Rank 0: their position is their rank.
func (s *Store) tierRanking(ctx context.Context, tier expansionTier, opts SearchOptions, limit int) ([]int64, error) {
	sqlQ, args := buildSearchFTSQuery2("o.id", tier.fts, opts, limit, false)
	rows, err := s.queryItContextHook(ctx, sqlQ, args...)
	if err != nil {
		return nil, fmt.Errorf("search expansion: %w", err)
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

func inList(ids []int64) (string, []any) {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	return "(" + strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + ")", args
}

// fetchPreviewTier runs one tier for SearchPreviewsContext.
func (s *Store) fetchPreviewTier(ctx context.Context, tier expansionTier, opts SearchOptions, limit int) ([]SearchPreviewResult, error) {
	ids, err := s.tierRanking(ctx, tier, opts, limit)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	in, args := inList(ids)
	rows, err := s.queryItContextHook(ctx, `SELECT o.id, ifnull(o.sync_id, '') as sync_id, o.type, o.title,
	       substr(o.content, 1, 300) as preview, length(o.content) > 300 as truncated,
	       o.project, o.topic_key, o.scope, o.org, o.review_after, o.pinned, o.created_at
	FROM observations o WHERE o.id IN `+in, args...)
	if err != nil {
		return nil, fmt.Errorf("search expansion: %w", err)
	}
	defer func() { _ = rows.Close() }()
	byID := make(map[int64]SearchPreviewResult, len(ids))
	for rows.Next() {
		var r SearchPreviewResult
		if err := scanSearchPreviewRow(rows, &r, false); err != nil {
			return nil, err
		}
		byID[r.ID] = r
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]SearchPreviewResult, 0, len(ids))
	for _, id := range ids {
		if r, ok := byID[id]; ok {
			out = append(out, r)
		}
	}
	return out, nil
}

// fetchObservationTier runs one tier for SearchContext.
func (s *Store) fetchObservationTier(ctx context.Context, tier expansionTier, opts SearchOptions, limit int) ([]SearchResult, error) {
	ids, err := s.tierRanking(ctx, tier, opts, limit)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	in, args := inList(ids)
	rows, err := s.queryItContextHook(ctx, `SELECT `+observationSelectColumns+` FROM observations WHERE id IN `+in, args...)
	if err != nil {
		return nil, fmt.Errorf("search expansion: %w", err)
	}
	defer func() { _ = rows.Close() }()
	byID := make(map[int64]SearchResult, len(ids))
	for rows.Next() {
		var sr SearchResult
		if err := rows.Scan(
			&sr.ID, &sr.SyncID, &sr.SessionID, &sr.Type, &sr.Title, &sr.Content,
			&sr.ToolName, &sr.Project, &sr.Scope, &sr.Org, &sr.TopicKey, &sr.RevisionCount, &sr.DuplicateCount,
			&sr.LastSeenAt, &sr.ReviewAfter, &sr.Pinned, &sr.CreatedAt, &sr.UpdatedAt, &sr.DeletedAt, &sr.SupersededBySyncID,
		); err != nil {
			return nil, err
		}
		byID[sr.ID] = sr
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]SearchResult, 0, len(ids))
	for _, id := range ids {
		if r, ok := byID[id]; ok {
			out = append(out, r)
		}
	}
	return out, nil
}
