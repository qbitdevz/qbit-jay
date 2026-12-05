package store

import (
	"bytes"
	"context"
	"database/sql"
	"testing"
)

// Findings of the review of PR #50 (L11): the project filter and the T5 migration.

// R3-003: a project given in any case selects the same memories.
func TestSemanticNeighborsNormalizeTheProject(t *testing.T) {
	e := newSemEnv(t)
	s := e.open(t, SemanticAuto, true)
	id := addMem(t, s, "Proj-A", "Cache", "cache invalidation")
	waitFresh(t, s, e.model)
	waitIndexSize(t, s, 1)
	for _, p := range []string{"proj-a", "PROJ-A", "Proj-A"} {
		got, err := s.sem.neighbors(context.Background(), "invalidar", SearchOptions{Project: p}, 5)
		if err != nil || len(got) != 1 || got[0] != id {
			t.Fatalf("project %q: %v %v", p, got, err)
		}
	}
	rs, err := s.SearchContext(context.Background(), "invalidar", SearchOptions{Project: "PROJ-A", Limit: 5})
	if err != nil || len(rs) != 1 || rs[0].ID != id || rs[0].Match != MatchSemantic {
		t.Fatalf("SearchContext with a mixed-case project: %v %v", ids(rs), err)
	}
}

// D1: only a value that starts with exactly "qbit:" is ours to move.
func TestSemanticMigrationIsCaseSensitive(t *testing.T) {
	e := newSemEnv(t)
	pre := e.open(t, SemanticOff, false)
	foreign := addMem(t, pre, "proj", "Foreign", "cache")
	blob := []byte("another tool's cache")
	if _, err := pre.db.Exec(`UPDATE observations SET embedding = ?, embedding_model = 'Qbit:upstream', embedding_created_at = 'x' WHERE id = ?`, blob, foreign); err != nil {
		t.Fatal(err)
	}
	if err := pre.Close(); err != nil {
		t.Fatal(err)
	}
	s := e.open(t, SemanticAuto, true)
	waitFresh(t, s, e.model)
	var model, created sql.NullString
	var got []byte
	if err := s.db.QueryRow(`SELECT embedding_model, embedding_created_at, embedding FROM observations WHERE id = ?`, foreign).Scan(&model, &created, &got); err != nil {
		t.Fatal(err)
	}
	if model.String != "Qbit:upstream" || created.String != "x" || !bytes.Equal(got, blob) {
		t.Fatalf("a foreign Qbit: value was wiped: %q %q %q", model.String, created.String, got)
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM semantic_vectors WHERE model = 'Qbit:upstream'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("a foreign value was copied to the side table: %d %v", n, err)
	}
}
