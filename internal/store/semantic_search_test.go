package store

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/qbitdevz/qbit-jay/internal/qbit/semantic"
)

// M4 S9: semantic results are appended behind the product's, marked
// match=semantic, scoped like the lexical search.

// waitIndex waits until the in-memory index holds n vectors.
func waitIndex(t *testing.T, s *Store, n int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if idx := s.sem.index.Load(); idx != nil && len(idx.entries) == n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("index never held %d vectors", n)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

type found struct {
	id    int64
	match string
}

func ids(rs []SearchResult) []found {
	var out []found
	for _, r := range rs {
		out = append(out, found{r.ID, r.Match})
	}
	return out
}

func previewIDs(rs []SearchPreviewResult) []found {
	var out []found
	for _, r := range rs {
		out = append(out, found{r.ID, r.Match})
	}
	return out
}

// seedSemantic saves a small corpus and waits for its vectors. The lexical
// search for "invalidar" finds only the first memory; by meaning the cache
// memories are next, then the others.
func seedSemantic(t *testing.T, e semEnv) (*Store, map[string]int64) {
	t.Helper()
	s := e.open(t, SemanticAuto, true)
	m := map[string]int64{}
	m["literal"] = addMem(t, s, "proj", "Invalidar entradas", "invalidar entradas viejas")
	m["english"] = addMem(t, s, "proj", "Cache invalidation", "invalidation of the shared store after release")
	m["spanish2"] = addMem(t, s, "proj", "Guardar en caché", "usar la caché de sesión")
	m["retry"] = addMem(t, s, "proj", "Retry backoff", "reintento con espera")
	m["db"] = addMem(t, s, "proj", "Database note", "sqlite tabla datos")
	m["other"] = addMem(t, s, "proj-b", "Cache elsewhere", "cache invalidation")
	waitFresh(t, s, e.model)
	waitIndex(t, s, 6)
	return s, m
}

func TestSemanticAppendsBehindTheProductResults(t *testing.T) {
	e := newSemEnv(t)
	s, m := seedSemantic(t, e)

	got, err := s.SearchContext(context.Background(), "invalidar", SearchOptions{Project: "proj", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	// The lexical result first and unmarked, then the cache-topic memories by
	// closeness, marked; the filler continues up to the limit with the rest of
	// the project, never another project's memory.
	want := []found{{m["literal"], ""}}
	if len(got) < 4 || !reflect.DeepEqual(ids(got)[:1], want) {
		t.Fatalf("results %v, want %v first", ids(got), want)
	}
	for _, f := range ids(got)[1:] {
		if f.match != MatchSemantic {
			t.Fatalf("appended result %v is not marked semantic: %v", f, ids(got))
		}
		if f.id == m["other"] {
			t.Fatal("another project's memory was returned")
		}
	}
	top := map[int64]bool{got[1].ID: true, got[2].ID: true}
	if !top[m["english"]] || !top[m["spanish2"]] {
		t.Fatalf("the two cache-topic memories must follow the literal one, got %v", ids(got))
	}
	if len(got) != 5 {
		t.Fatalf("the project has five memories and limit 10: got %d: %v", len(got), ids(got))
	}

	// The limit is a limit.
	three, err := s.SearchContext(context.Background(), "invalidar", SearchOptions{Project: "proj", Limit: 3})
	if err != nil || len(three) != 3 || three[0].ID != m["literal"] {
		t.Fatalf("limit 3: %v %v", ids(three), err)
	}

	// The preview form (MCP and HTTP) behaves the same.
	pv, err := s.SearchPreviewsContext(context.Background(), "invalidar", SearchOptions{Project: "proj", Limit: 10})
	if err != nil || !reflect.DeepEqual(previewIDs(pv), ids(got)) {
		t.Fatalf("previews %v, full %v (%v)", previewIDs(pv), ids(got), err)
	}
}

// With the lexical search already at the limit nothing is appended: the
// results are the product's, byte for byte.
func TestSemanticDoesNotTouchAFullResultList(t *testing.T) {
	e := newSemEnv(t)
	s, m := seedSemantic(t, e)
	off := e.open(t, SemanticOff, false)
	_ = m
	for _, q := range []string{"cache", "invalidar"} {
		got, _ := s.SearchContext(context.Background(), q, SearchOptions{Project: "proj", Limit: 1})
		want, _ := off.SearchContext(context.Background(), q, SearchOptions{Project: "proj", Limit: 1})
		if len(got) != 1 || len(want) != 1 || got[0].ID != want[0].ID || got[0].Match != want[0].Match {
			t.Fatalf("%q at limit 1: %v vs off %v", q, ids(got), ids(want))
		}
	}
}

func TestSemanticRespectsScopeOrgTypeAndIgnoresDeleted(t *testing.T) {
	e := newSemEnv(t)
	s := e.open(t, SemanticAuto, true)
	if err := s.CreateSession("sem-s", "proj", "/tmp"); err != nil {
		t.Fatal(err)
	}
	add := func(title, typ, scope, org string) int64 {
		id, err := s.AddObservation(AddObservationParams{SessionID: "sem-s", Type: typ, Title: title, Content: "cache invalidation", Project: "proj", Scope: scope})
		if err != nil {
			t.Fatal(err)
		}
		if org != "" {
			if _, err := s.db.Exec(`UPDATE observations SET org = ? WHERE id = ?`, org, id); err != nil {
				t.Fatal(err)
			}
		}
		return id
	}
	proj := add("A project memory", "decision", "project", "acme")
	personal := add("A personal memory", "decision", "personal", "")
	bug := add("A bugfix memory", "bugfix", "project", "")
	dead := add("A deleted memory", "decision", "project", "")
	waitFresh(t, s, e.model)
	waitIndex(t, s, 4)
	// Deleted after it was indexed: still in the index, never returned.
	if err := s.DeleteObservation(dead, false); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		opts SearchOptions
		want []int64
	}{
		{"project scope", SearchOptions{Project: "proj", Scope: "project"}, []int64{proj, bug}},
		{"personal scope", SearchOptions{Project: "proj", Scope: "personal"}, []int64{personal}},
		{"org", SearchOptions{Project: "proj", Org: "acme"}, []int64{proj}},
		{"type", SearchOptions{Project: "proj", Type: "bugfix"}, []int64{bug}},
		{"unscoped", SearchOptions{}, []int64{proj, personal, bug}},
	} {
		c.opts.Limit = 10
		got, err := s.SearchContext(context.Background(), "invalidar", c.opts)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		have := map[int64]bool{}
		for _, r := range got {
			have[r.ID] = true
			if r.ID == dead {
				t.Fatalf("%s: the deleted memory came back", c.name)
			}
			if r.Match != MatchSemantic {
				t.Fatalf("%s: #%d match %q", c.name, r.ID, r.Match)
			}
		}
		if len(got) != len(c.want) {
			t.Fatalf("%s: got %v, want %v", c.name, ids(got), c.want)
		}
		for _, id := range c.want {
			if !have[id] {
				t.Fatalf("%s: missing #%d in %v", c.name, id, ids(got))
			}
		}
	}
}

// Auto with no model, mode off and a server whose model has not loaded yet
// answer exactly like the lexical search.
func TestSemanticOffNoModelAndNotReadyAnswerLikeTheProduct(t *testing.T) {
	e := newSemEnv(t)
	captureLog(t)
	pre := e.open(t, SemanticOff, false)
	addMem(t, pre, "proj", "Invalidar entradas", "invalidar entradas viejas")
	addMem(t, pre, "proj", "Cache invalidation", "invalidation of the shared store")
	want, _ := pre.SearchContext(context.Background(), "invalidar", SearchOptions{Project: "proj", Limit: 10})
	if len(want) != 1 {
		t.Fatalf("lexical baseline: %v", ids(want))
	}
	_ = pre.Close()

	noModel := e.config(SemanticAuto, true)
	noModel.SemanticDir = t.TempDir()
	s1, err := New(noModel)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s1.Close() }()
	got, _ := s1.SearchContext(context.Background(), "invalidar", SearchOptions{Project: "proj", Limit: 10})
	if !reflect.DeepEqual(ids(got), ids(want)) {
		t.Fatalf("auto without a model: %v, want %v", ids(got), ids(want))
	}

	// A model that is still loading: the search does not wait for it.
	release := make(chan struct{})
	old := semanticOpen
	semanticOpen = func(dir string) (Embedder, error) {
		<-release
		m, err := semantic.Open(dir)
		if err != nil {
			return nil, err
		}
		return m, nil
	}
	t.Cleanup(func() { semanticOpen = old })
	s2 := e.open(t, SemanticAuto, true)
	start := time.Now()
	got, _ = s2.SearchContext(context.Background(), "invalidar", SearchOptions{Project: "proj", Limit: 10})
	if time.Since(start) > 2*time.Second || !reflect.DeepEqual(ids(got), ids(want)) {
		t.Fatalf("not-ready search: %v after %v, want %v", ids(got), time.Since(start), ids(want))
	}
	close(release)
}

// A one-shot command has no worker and no index: it scans the vectors the
// servers wrote, and writes nothing.
func TestSemanticOneShotSearchScansTheDatabase(t *testing.T) {
	e := newSemEnv(t)
	server, m := seedSemantic(t, e)
	if err := server.Close(); err != nil {
		t.Fatal(err)
	}
	var before int
	pre := e.open(t, SemanticOff, false)
	if err := pre.db.QueryRow(`SELECT COUNT(*) FROM observations WHERE embedding IS NOT NULL`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	_ = pre.Close()

	s := e.open(t, SemanticAuto, false)
	if s.sem == nil || s.sem.background {
		t.Fatal("expected a one-shot runtime")
	}
	got, err := s.SearchContext(context.Background(), "invalidar", SearchOptions{Project: "proj", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 5 || got[0].ID != m["literal"] || got[0].Match != "" || got[1].Match != MatchSemantic {
		t.Fatalf("one-shot results %v", ids(got))
	}
	var after int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM observations WHERE embedding IS NOT NULL`).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Fatalf("a one-shot search wrote embeddings: %d -> %d", before, after)
	}
	// Memories that have no vector yet are simply not found by meaning.
	late := addMem(t, s, "proj", "Cache late", "cache")
	got, _ = s.SearchContext(context.Background(), "invalidar", SearchOptions{Project: "proj", Limit: 10})
	for _, r := range got {
		if r.ID == late {
			t.Fatal("a memory with no vector was found by meaning")
		}
	}
}

func TestSemanticTopicKeyLookupStaysFirst(t *testing.T) {
	e := newSemEnv(t)
	s := e.open(t, SemanticAuto, true)
	if err := s.CreateSession("sem-s", "proj", "/tmp"); err != nil {
		t.Fatal(err)
	}
	direct, err := s.AddObservation(AddObservationParams{SessionID: "sem-s", Type: "decision", Title: "Direct", Content: "deploy", Project: "proj", Scope: "project", TopicKey: "arch/cache"})
	if err != nil {
		t.Fatal(err)
	}
	other := addMem(t, s, "proj", "Cache", "cache invalidation")
	waitFresh(t, s, e.model)
	waitIndex(t, s, 2)
	got, err := s.SearchContext(context.Background(), "arch/cache", SearchOptions{Project: "proj", Limit: 10})
	if err != nil || len(got) == 0 || got[0].ID != direct || got[0].Match != "" {
		t.Fatalf("results %v (%v)", ids(got), err)
	}
	_ = other
}
