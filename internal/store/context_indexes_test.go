package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

type recordedQuery struct {
	sql  string
	args []any
}

// recordQueriesWithArgs is recordQueries plus the arguments, so a statement
// the store really ran can be explained.
func recordQueriesWithArgs(s *Store) *[]recordedQuery {
	var seen []recordedQuery
	prevIt, prevCtx := s.hooks.queryIt, s.hooks.queryItContext
	s.hooks.queryIt = func(db queryer, q string, args ...any) (rowScanner, error) {
		seen = append(seen, recordedQuery{q, args})
		return prevIt(db, q, args...)
	}
	s.hooks.queryItContext = func(ctx context.Context, db *sql.DB, q string, args ...any) (rowScanner, error) {
		seen = append(seen, recordedQuery{q, args})
		return prevCtx(ctx, db, q, args...)
	}
	return &seen
}

func indexNames(t *testing.T, s *Store) map[string]string {
	t.Helper()
	rows, err := s.db.Query(`SELECT name, sql FROM sqlite_master WHERE type = 'index' AND sql IS NOT NULL ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var name, ddl string
		if err := rows.Scan(&name, &ddl); err != nil {
			t.Fatal(err)
		}
		out[name] = ddl
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func dropContextIndexes(t *testing.T, s *Store) {
	t.Helper()
	for _, idx := range contextIndexes {
		if _, err := s.db.Exec("DROP INDEX IF EXISTS " + idx.name); err != nil {
			t.Fatal(err)
		}
	}
}

func explain(t *testing.T, s *Store, q recordedQuery) string {
	t.Helper()
	rows, err := s.db.Query("EXPLAIN QUERY PLAN "+q.sql, q.args...)
	if err != nil {
		t.Fatalf("explain %q: %v", q.sql, err)
	}
	defer func() { _ = rows.Close() }()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	return strings.Join(plan, "\n")
}

// contextOutputs renders everything the context path returns for the fixture,
// through the paths the indexes serve, as one string.
func contextOutputs(t *testing.T, s *Store) string {
	t.Helper()
	var b strings.Builder
	add := func(label, out string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		fmt.Fprintf(&b, "=== %s\n%s\n", label, out)
	}
	for _, o := range []ContextOptions{
		{},
		{MaxBytes: 1200},
		{Ranker: RelevanceContextRanker{}},
		{Ranker: RelevanceContextRanker{}, MaxBytes: 1500, Signals: ContextSignals{
			BranchTokens: []string{"website"}, BranchSlug: "website-v2", Query: "obs 07 checkout"}},
	} {
		out, err := s.FormatContextWithOptions("alpha", "project", o)
		add(fmt.Sprintf("context %+v", o.MaxBytes), out, err)
	}
	out, err := s.FormatContextWithOptions("", "", ContextOptions{})
	add("context all projects", out, err)
	out, err = s.FormatCompactionContextWithOptions(context.Background(), "rk-main", ContextOptions{})
	add("compaction", out, err)
	for _, q := range []string{"obs", "pinned rule", "observation padding"} {
		res, err := s.Search(q, SearchOptions{Project: "alpha", Limit: 10})
		var lines []string
		for _, r := range res {
			lines = append(lines, fmt.Sprintf("%d %s %q %v %g", r.ID, r.Type, r.Title, r.Pinned, r.Rank))
		}
		add("search "+q, strings.Join(lines, "; "), err)
	}
	stats, total, err := s.ContextStats("alpha", 5)
	add("stats", fmt.Sprintf("%+v %d", stats, total), err)
	stats, total, err = s.ContextStats("", 5)
	add("stats all", fmt.Sprintf("%+v %d", stats, total), err)
	return b.String()
}

func TestContextIndexesCreatedOnFreshDatabase(t *testing.T) {
	s := newTestStore(t)
	got := indexNames(t, s)
	for _, idx := range contextIndexes {
		if got[idx.name] == "" {
			t.Errorf("fresh database lacks %s", idx.name)
		}
		if strings.HasPrefix(idx.name, "idx_obs_") && !strings.Contains(got[idx.name], "WHERE deleted_at IS NULL") {
			t.Errorf("%s is not partial: %s", idx.name, got[idx.name])
		}
	}
}

func TestContextIndexMigrationIsIdempotentAndUpgradesOlderDatabases(t *testing.T) {
	s := rankFixture(t)
	// Prompts that share a created_at: the order the context shows them in must
	// not depend on the index.
	for i := 0; i < 8; i++ {
		if _, err := s.db.Exec(`INSERT INTO user_prompts(session_id,content,project,created_at) VALUES('rk-main',?,'alpha','2026-02-01 09:30:00')`, fmt.Sprintf("tied prompt %d", i)); err != nil {
			t.Fatal(err)
		}
	}
	withIndexes := indexNames(t, s)
	before := contextOutputs(t, s)
	userVersion, err := s.readUserVersion()
	if err != nil {
		t.Fatal(err)
	}

	// Running the migration again changes nothing.
	for i := 0; i < 2; i++ {
		if err := s.migrate(); err != nil {
			t.Fatalf("migrate rerun %d: %v", i, err)
		}
	}
	if got := indexNames(t, s); fmt.Sprint(got) != fmt.Sprint(withIndexes) {
		t.Fatalf("a rerun changed the indexes:\n%v\n%v", got, withIndexes)
	}

	// A database from before M11: same data, none of the indexes.
	dropContextIndexes(t, s)
	for _, idx := range contextIndexes {
		if _, ok := indexNames(t, s)[idx.name]; ok {
			t.Fatalf("%s still present after drop", idx.name)
		}
	}
	without := contextOutputs(t, s)
	if without != before {
		t.Fatalf("outputs differ without the indexes:\n%s\n---\n%s", before, without)
	}
	if err := s.migrate(); err != nil {
		t.Fatalf("migrate on an older database: %v", err)
	}
	if got := indexNames(t, s); fmt.Sprint(got) != fmt.Sprint(withIndexes) {
		t.Fatalf("upgrade did not restore the indexes:\n%v\n%v", got, withIndexes)
	}
	if after := contextOutputs(t, s); after != before {
		t.Fatalf("outputs differ after the upgrade:\n%s\n---\n%s", before, after)
	}
	// No schema stamp, no data rewrite: user_version is unchanged and the
	// migration does not touch rows.
	if v, _ := s.readUserVersion(); v != userVersion {
		t.Fatalf("user_version %d, want %d", v, userVersion)
	}
}

func TestContextIndexMigrationOnReopen(t *testing.T) {
	cfg := mustDefaultConfig(t)
	cfg.DataDir = t.TempDir()
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	dropContextIndexes(t, s)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = New(cfg)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer func() { _ = s.Close() }()
	got := indexNames(t, s)
	for _, idx := range contextIndexes {
		if got[idx.name] == "" {
			t.Errorf("reopen did not create %s", idx.name)
		}
	}
}

func TestContextPathStatementsUseTheIndexes(t *testing.T) {
	s := rankFixture(t)
	// Recency first: upstream's own statements, which must stop sorting.
	recency := recordQueriesWithArgs(s)
	if _, err := s.FormatContextWithOptions("alpha", "project", ContextOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ContextStats("alpha", 5); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ContextStats("", 5); err != nil {
		t.Fatal(err)
	}
	recencySeen := append([]recordedQuery(nil), *recency...)
	// Then relevance with signals: the candidate window.
	relevance := recordQueriesWithArgs(s)
	*relevance = nil
	if _, err := s.FormatContextWithOptions("alpha", "project", ContextOptions{
		Ranker: RelevanceContextRanker{}, Signals: ContextSignals{BranchTokens: []string{"website"}, Query: "obs checkout"}}); err != nil {
		t.Fatal(err)
	}
	relevanceSeen := *relevance
	checks := []struct {
		name, marker, index string
		from                []recordedQuery
		noSort              bool
	}{
		{"unpinned window", "o.pinned = 0", "idx_obs_ctx_recent", recencySeen, true},
		{"pinned lookup", "o.pinned = 1", "idx_obs_ctx_recent", recencySeen, true},
		{"relevance recent window", "o.pinned = 0", "idx_obs_ctx_recent", relevanceSeen, false},
		{"candidate window", "WITH w AS MATERIALIZED", "idx_obs_ctx_cand", relevanceSeen, false},
		{"stats projects", "GROUP BY project", "idx_obs_ctx_stats", recencySeen, false},
		{"recent prompts", "FROM user_prompts", "idx_prompts_ctx_recent", recencySeen, true},
	}
	for _, c := range checks {
		found := false
		for _, q := range c.from {
			if !strings.Contains(q.sql, c.marker) {
				continue
			}
			found = true
			plan := explain(t, s, q)
			if !strings.Contains(plan, c.index) {
				t.Errorf("%s: plan does not use %s:\n%s", c.name, c.index, plan)
			}
			if c.noSort && strings.Contains(plan, "TEMP B-TREE FOR ORDER BY") {
				t.Errorf("%s: plan still sorts:\n%s", c.name, plan)
			}
			break
		}
		if !found {
			t.Errorf("%s: no recorded statement contains %q", c.name, c.marker)
		}
	}
}

// A copy of a database from before M11 has none of the indexes and must still
// be admitted by the catalog check; one carrying a different definition under
// our name must not.
func TestCopyCatalogTreatsContextIndexesAsOptionalButExact(t *testing.T) {
	s := newTestStore(t)
	if err := copyValidateDB(s.db, false); err != nil {
		t.Fatalf("current catalog: %v", err)
	}
	dropContextIndexes(t, s)
	if err := copyValidateDB(s.db, false); err != nil {
		t.Fatalf("pre-M11 catalog (no context indexes) must be admitted: %v", err)
	}
	if _, err := s.db.Exec(`CREATE INDEX idx_obs_ctx_recent ON observations(project)`); err != nil {
		t.Fatal(err)
	}
	if err := copyValidateDB(s.db, false); err == nil {
		t.Fatal("a different definition under an M11 index name was admitted")
	}
}

// captureIndexLog collects the lines of a deferred index creation.
func captureIndexLog(t *testing.T) *[]string {
	t.Helper()
	var lines []string
	prev := contextIndexLogf
	contextIndexLogf = func(f string, a ...any) { lines = append(lines, fmt.Sprintf(f, a...)) }
	t.Cleanup(func() { contextIndexLogf = prev })
	return &lines
}

func assertNoContextIndexes(t *testing.T, s *Store) {
	t.Helper()
	got := indexNames(t, s)
	for _, idx := range contextIndexes {
		if got[idx.name] != "" {
			t.Fatalf("%s exists but the creation was supposed to be skipped", idx.name)
		}
	}
}

func assertAllContextIndexes(t *testing.T, s *Store) {
	t.Helper()
	got := indexNames(t, s)
	for _, idx := range contextIndexes {
		if got[idx.name] == "" {
			t.Fatalf("%s is missing", idx.name)
		}
	}
}

// A busy database must not fail the open: the indexes are skipped (one log
// line) and built by the next uncontended run.
func TestContextIndexesSkippedWhenDatabaseIsBusy(t *testing.T) {
	s := newTestStore(t)
	dropContextIndexes(t, s)
	if _, err := s.db.Exec(`PRAGMA busy_timeout = 20`); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(s.cfg.DataDir, DatabaseFile)))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	raw.SetMaxOpenConns(1)
	conn, err := raw.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(context.Background(), `BEGIN IMMEDIATE`); err != nil {
		t.Fatal(err)
	}
	lines := captureIndexLog(t)
	if err := s.ensureContextIndexes(); err != nil {
		t.Fatalf("a busy database failed the index creation: %v", err)
	}
	if len(*lines) != 1 {
		t.Fatalf("log lines %q, want exactly one", *lines)
	}
	assertNoContextIndexes(t, s)
	if _, err := conn.ExecContext(context.Background(), `ROLLBACK`); err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
	// A later open (migrate runs on every open) builds them, silently.
	if err := s.migrate(); err != nil {
		t.Fatalf("migrate after the lock was released: %v", err)
	}
	assertAllContextIndexes(t, s)
	if len(*lines) != 1 {
		t.Fatalf("the successful retry logged: %q", *lines)
	}
}

func TestContextIndexesSkippedOnAReadOnlyDatabase(t *testing.T) {
	s := newTestStore(t)
	dropContextIndexes(t, s)
	if _, err := s.db.Exec(`PRAGMA query_only = ON`); err != nil {
		t.Fatal(err)
	}
	lines := captureIndexLog(t)
	if err := s.ensureContextIndexes(); err != nil {
		t.Fatalf("a read-only database failed the index creation: %v", err)
	}
	if len(*lines) != 1 {
		t.Fatalf("log lines %q, want exactly one", *lines)
	}
	assertNoContextIndexes(t, s)
	if _, err := s.db.Exec(`PRAGMA query_only = OFF`); err != nil {
		t.Fatal(err)
	}
	if err := s.ensureContextIndexes(); err != nil {
		t.Fatal(err)
	}
	assertAllContextIndexes(t, s)
}

// Only busy and read-only are skipped: any other failure still fails the open.
func TestContextIndexesOtherErrorsStillFail(t *testing.T) {
	s := newTestStore(t)
	boom := errors.New("disk on fire")
	s.hooks.exec = func(execer, string, ...any) (sql.Result, error) { return nil, boom }
	captureIndexLog(t)
	if err := s.ensureContextIndexes(); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the original error", err)
	}
}
