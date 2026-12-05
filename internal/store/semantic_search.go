package store

import (
	"context"
	"fmt"
)

// M4 (S9): semantic results appended behind the product's.

// MatchSemantic marks a result found by meaning: it comes after every result of
// the query as written and of the M4.1 tiers, never in front of one.
const MatchSemantic = "semantic"

// appendSemantic appends, up to limit, the memories closest in meaning to the
// query that results does not hold yet, marked MatchSemantic. The results
// already there are never moved or removed. It never fails a search: an error
// other than the context's is logged and the results are returned as they were.
func appendSemantic[T any](ctx context.Context, s *Store, query string, opts SearchOptions, limit int, results []T,
	idOf func(T) int64, mark func(*T, string), fetch func(ids []int64, f semanticFilter) ([]T, error)) ([]T, error) {
	r := s.sem
	if r == nil || len(results) >= limit {
		return results, nil
	}
	// Enough candidates that every result already held may be among them.
	ids, err := r.neighbors(ctx, query, opts, limit+len(results)+5)
	if err != nil {
		return semanticFailed(ctx, s, results, err)
	}
	if len(ids) == 0 {
		return results, nil
	}
	seen := make(map[int64]bool, len(results))
	for _, x := range results {
		seen[idOf(x)] = true
	}
	var want []int64
	for _, id := range ids {
		if !seen[id] {
			want = append(want, id)
		}
	}
	rows, err := fetch(want, newSemanticFilter(opts))
	if err != nil {
		return semanticFailed(ctx, s, results, err)
	}
	for _, x := range rows {
		if len(results) >= limit {
			break
		}
		mark(&x, MatchSemantic)
		results = append(results, x)
	}
	return results, nil
}

func semanticFailed[T any](ctx context.Context, s *Store, results []T, err error) ([]T, error) {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	s.tierLog.record(fmt.Errorf("semantic search: %w", err))
	return results, nil
}

// fetchSemanticPreviews reads the previews of ids in the given order, applying
// the search filters again (a memory deleted or edited since the vector was
// read must not come back) and dropping what no longer matches.
func (s *Store) fetchSemanticPreviews(ctx context.Context, ids []int64, f semanticFilter) ([]SearchPreviewResult, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	in, args := inList(ids)
	where, wargs := f.sql()
	rows, err := s.queryItContextHook(ctx, `SELECT o.id, ifnull(o.sync_id, '') as sync_id, o.type, o.title,
	       substr(o.content, 1, 300) as preview, length(o.content) > 300 as truncated,
	       o.project, o.topic_key, o.scope, o.org, o.review_after, o.pinned, o.created_at
	FROM observations o WHERE o.deleted_at IS NULL AND o.id IN `+in+where, append(args, wargs...)...)
	if err != nil {
		return nil, err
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

// fetchSemanticObservations is fetchSemanticPreviews for SearchContext.
func (s *Store) fetchSemanticObservations(ctx context.Context, ids []int64, f semanticFilter) ([]SearchResult, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	in, args := inList(ids)
	where, wargs := f.sql()
	rows, err := s.queryItContextHook(ctx, `SELECT `+observationSelectColumns+` FROM observations o WHERE o.deleted_at IS NULL AND o.id IN `+in+where, append(args, wargs...)...)
	if err != nil {
		return nil, err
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
