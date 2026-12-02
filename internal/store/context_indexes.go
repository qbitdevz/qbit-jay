package store

// contextIndexes are the additive indexes of the context path (qbit-jay M11).
// They exist only to make existing statements cheaper: no statement, ordering
// or returned value changes, nothing is rewritten and nothing is synced. They
// are built by migrate() with CREATE INDEX IF NOT EXISTS, like every other
// index, so a database that lacks them gets them on the next open and a
// database that has them is untouched.
//
// The observation indexes are partial (`deleted_at IS NULL`, as every hot
// statement is) and their expressions must match the statements' text exactly (LOWER(project),
// datetime(created_at)); change a statement and the index together, and the
// plan test in context_indexes_test.go will say if they drifted.
var contextIndexes = []struct{ name, ddl string }{
	{
		// mem_context: recent unpinned window and pinned lookup, both
		// `WHERE LOWER(project) = ? AND pinned = ? ORDER BY datetime(created_at)
		// DESC, id DESC LIMIT n`. Without it every row of the project is read
		// and sorted.
		name: "idx_obs_ctx_recent",
		ddl: `CREATE INDEX IF NOT EXISTS idx_obs_ctx_recent
			ON observations(LOWER(project), pinned, datetime(created_at) DESC, id DESC)
			WHERE deleted_at IS NULL`,
	},
	{
		// mem_context footer: the project list `GROUP BY project ORDER BY
		// MAX(created_at) DESC` and the observation COUNT(*), read from the
		// index alone.
		name: "idx_obs_ctx_stats",
		ddl: `CREATE INDEX IF NOT EXISTS idx_obs_ctx_stats
			ON observations(LOWER(project), project, created_at)
			WHERE deleted_at IS NULL`,
	},
	{
		// M3 relevance candidates: the newest 500 unpinned memories of a
		// project, reading id, title and topic key only, covered by the index.
		name: "idx_obs_ctx_cand",
		ddl: `CREATE INDEX IF NOT EXISTS idx_obs_ctx_cand
			ON observations(LOWER(project), pinned, id, title, topic_key)
			WHERE deleted_at IS NULL`,
	},
	{
		// mem_context "Recent User Prompts": `WHERE project = ? ORDER BY
		// created_at DESC LIMIT n`. Rows with the same created_at come out in
		// rowid order, as they do from the sort the statement used before (the
		// tie test in context_indexes_test.go pins it).
		name: "idx_prompts_ctx_recent",
		ddl: `CREATE INDEX IF NOT EXISTS idx_prompts_ctx_recent
			ON user_prompts(project, created_at DESC)`,
	},
}

// ensureContextIndexes creates the context-path indexes that are missing.
func (s *Store) ensureContextIndexes() error {
	for _, idx := range contextIndexes {
		if _, err := s.execHook(s.db, idx.ddl); err != nil {
			return err
		}
	}
	return nil
}
