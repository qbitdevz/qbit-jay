package store

import (
	"testing"
)

// M4 S6: QBIT_JAY_SEMANTIC=off|auto. Off is the default and the store behaves
// exactly as before: no embedding column is ever written.

func TestParseSemanticMode(t *testing.T) {
	for _, c := range []struct {
		in   string
		want SemanticMode
	}{
		{"", SemanticOff},
		{"off", SemanticOff},
		{"OFF", SemanticOff},
		{"0", SemanticOff},
		{"false", SemanticOff},
		{"no", SemanticOff},
		{"sometimes", SemanticOff}, // an unknown value never turns an opt-in on
		{"auto", SemanticAuto},
		{" Auto ", SemanticAuto},
	} {
		if got := ParseSemanticMode(c.in); got != c.want {
			t.Errorf("ParseSemanticMode(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// The library default is off: a store opened with the zero Config, and one with
// the mode off plus a model directory, store byte-identical rows and leave the
// reserved embedding columns NULL.
func TestSemanticOffStoresIdenticalRows(t *testing.T) {
	dump := func(cfg Config) []string {
		cfg.DataDir = t.TempDir()
		s, err := New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = s.Close() }()
		if err := s.CreateSession("s1", "proj", "/tmp"); err != nil {
			t.Fatal(err)
		}
		for _, p := range [][2]string{{"Cache invalidation", "Invalidate the session cache"}, {"Retry backoff", "Exponential backoff"}} {
			if _, err := s.AddObservation(AddObservationParams{SessionID: "s1", Type: "decision", Title: p[0], Content: p[1], Project: "proj", Scope: "project"}); err != nil {
				t.Fatal(err)
			}
		}
		rows, err := s.db.Query(`SELECT type, title, content, project, scope, normalized_hash, revision_count, duplicate_count,
			embedding IS NULL, embedding_model IS NULL, embedding_created_at IS NULL FROM observations ORDER BY id`)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		var out []string
		for rows.Next() {
			var typ, title, content, project, scope, hash string
			var rev, dup int
			var e1, e2, e3 bool
			if err := rows.Scan(&typ, &title, &content, &project, &scope, &hash, &rev, &dup, &e1, &e2, &e3); err != nil {
				t.Fatal(err)
			}
			if !e1 || !e2 || !e3 {
				t.Fatalf("embedding columns written with semantic off: %v %v %v", e1, e2, e3)
			}
			out = append(out, typ+"|"+title+"|"+content+"|"+project+"|"+scope+"|"+hash)
		}
		return out
	}
	base := dump(Config{MaxObservationLength: 50000, MaxSearchResults: 20, MaxContextResults: 20})
	off := dump(Config{MaxObservationLength: 50000, MaxSearchResults: 20, MaxContextResults: 20, Semantic: SemanticOff, SemanticDir: t.TempDir()})
	if len(base) != 2 || len(off) != len(base) {
		t.Fatalf("rows: base %d off %d", len(base), len(off))
	}
	for i := range base {
		if base[i] != off[i] {
			t.Fatalf("row %d differs:\n%s\n%s", i, base[i], off[i])
		}
	}
}
