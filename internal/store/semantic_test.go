package store

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qbitdevz/qbit-jay/internal/qbit/semantic"
)

// M4 S8: the background embedder, the vectors in the reserved columns and the
// in-memory index. Every test uses the tiny fake model; none downloads.

type semEnv struct {
	dir   string // model directory
	data  string // data directory
	model string // model id
}

func newSemEnv(t *testing.T) semEnv {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "model")
	rec := fakeModel(t, dir)
	return semEnv{dir: dir, data: t.TempDir(), model: rec.ModelID()}
}

func (e semEnv) config(mode SemanticMode, background bool) Config {
	return Config{DataDir: e.data, MaxObservationLength: 50000, MaxSearchResults: 20, MaxContextResults: 20,
		Semantic: mode, SemanticDir: e.dir, SemanticBackground: background,
		// The fake model's vectors are arbitrary: no relevance floor in these tests
		// (the floor has its own).
		SemanticMinCosine: -1}
}

func (e semEnv) open(t *testing.T, mode SemanticMode, background bool) *Store {
	t.Helper()
	s, err := New(e.config(mode, background))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func addMem(t *testing.T, s *Store, project, title, content string) int64 {
	t.Helper()
	if err := s.CreateSession("sem-s", project, "/tmp"); err != nil {
		t.Fatal(err)
	}
	id, err := s.AddObservation(AddObservationParams{SessionID: "sem-s", Type: "decision", Title: title, Content: content, Project: project, Scope: "project"})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// waitFresh waits until every live memory holds a fresh vector.
func waitFresh(t *testing.T, s *Store, model string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		fresh, live, err := s.SemanticCounts(context.Background(), model)
		if err != nil {
			t.Fatal(err)
		}
		if fresh == live {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("embedded %d of %d memories after 10s", fresh, live)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

type embRow struct {
	blob           []byte
	model, created sql.NullString
	updated        string
}

func readEmb(t *testing.T, s *Store, id int64) embRow {
	t.Helper()
	var r embRow
	query := `SELECT NULL, NULL, NULL, updated_at FROM observations WHERE id = ?`
	if hasVectorTable(t, s) {
		query = `SELECT v.vector, v.model, v.source_updated_at, o.updated_at FROM observations o
			LEFT JOIN semantic_vectors v ON v.observation_id = o.id WHERE o.id = ?`
	}
	if err := s.db.QueryRow(query, id).Scan(&r.blob, &r.model, &r.created, &r.updated); err != nil {
		t.Fatal(err)
	}
	return r
}

func hasVectorTable(t *testing.T, s *Store) bool {
	t.Helper()
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'semantic_vectors'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n > 0
}

// vectorCount is the number of rows of the side table (0 when there is none).
func vectorCount(t *testing.T, s *Store) int {
	t.Helper()
	if !hasVectorTable(t, s) {
		return 0
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM semantic_vectors`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	var mu sync.Mutex
	old := semanticLogf
	semanticLogf = func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		fmt.Fprintf(&buf, format+"\n", args...)
	}
	t.Cleanup(func() { semanticLogf = old })
	return &buf
}

func TestSemanticBackfillAndNewMemoriesGetVectors(t *testing.T) {
	e := newSemEnv(t)
	// Memories that exist before the feature is on, one of them deleted.
	pre := e.open(t, SemanticOff, false)
	a := addMem(t, pre, "proj", "Cache invalidation", "invalidar la caché tras el despliegue")
	b := addMem(t, pre, "proj", "Retry backoff", "reintento con espera")
	gone := addMem(t, pre, "proj", "Old database note", "tabla sqlite")
	if err := pre.DeleteObservation(gone, false); err != nil {
		t.Fatal(err)
	}
	if err := pre.Close(); err != nil {
		t.Fatal(err)
	}

	s := e.open(t, SemanticAuto, true)
	waitFresh(t, s, e.model)
	for _, id := range []int64{a, b} {
		r := readEmb(t, s, id)
		if r.model.String != e.model || r.created.String != r.updated {
			t.Fatalf("#%d: model %q created %q updated %q", id, r.model.String, r.created.String, r.updated)
		}
		v, err := semantic.DecodeVector(r.blob, fakeDim)
		if err != nil {
			t.Fatalf("#%d: %v", id, err)
		}
		if n := semantic.Dot(v, v); n < 0.999 || n > 1.001 {
			t.Fatalf("#%d: norm^2 %v", id, n)
		}
	}
	if r := readEmb(t, s, gone); r.blob != nil || r.model.Valid {
		t.Fatal("a deleted memory was embedded")
	}

	// A memory saved while the worker runs.
	c := addMem(t, s, "proj", "Deploy release", "publicar el despliegue")
	waitFresh(t, s, e.model)
	if r := readEmb(t, s, c); r.model.String != e.model {
		t.Fatalf("new memory not embedded: %+v", r)
	}
}

// The save returns without waiting for the embedding: the worker may be stuck
// in the model and the save is not.
func TestSemanticSaveDoesNotWaitForTheEmbedding(t *testing.T) {
	e := newSemEnv(t)
	release := make(chan struct{})
	entered := make(chan struct{}, 1)
	old := semanticOpen
	semanticOpen = func(dir string) (Embedder, error) {
		m, err := semantic.Open(dir)
		if err != nil {
			return nil, err
		}
		return &slowEmbedder{Model: m, release: release, entered: entered}, nil
	}
	t.Cleanup(func() { semanticOpen = old })

	s := e.open(t, SemanticAuto, true)
	start := time.Now()
	id := addMem(t, s, "proj", "Cache", "cache invalidation")
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("save took %v", d)
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the worker never reached the model")
	}
	if r := readEmb(t, s, id); r.blob != nil {
		t.Fatal("vector written while the model was still working")
	}
	close(release)
	waitFresh(t, s, e.model)
}

type slowEmbedder struct {
	*semantic.Model
	release chan struct{}
	entered chan struct{}
}

func (e *slowEmbedder) Encode(text string) []float32 {
	select {
	case e.entered <- struct{}{}:
	default:
	}
	<-e.release
	return e.Model.Encode(text)
}

func TestSemanticVectorIsRefreshedWhenContentChanges(t *testing.T) {
	e := newSemEnv(t)
	s := e.open(t, SemanticAuto, true)
	id := addMem(t, s, "proj", "Note", "cache invalidation")
	waitFresh(t, s, e.model)
	before := readEmb(t, s, id)

	content := "deploy release despliegue"
	if _, err := s.UpdateObservation(id, UpdateObservationParams{Content: &content}); err != nil {
		t.Fatal(err)
	}
	// Stale right away (updated_at moved), fresh again once re-embedded.
	waitFresh(t, s, e.model)
	after := readEmb(t, s, id)
	if after.updated == before.updated || after.created.String != after.updated {
		t.Fatalf("version stamp not refreshed: before %+v after %+v", before, after)
	}
	if bytes.Equal(before.blob, after.blob) {
		t.Fatal("the vector did not change with the content")
	}
	m, err := semantic.Open(e.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Close() }()
	want := semantic.EncodeVector(m.Encode(semanticText("Note", content)))
	if !bytes.Equal(after.blob, want) {
		t.Fatal("the vector is not the embedding of title and new content")
	}
}

// Whatever another tool left in the reserved columns is not ours to read or
// write; a damaged value in our own table is replaced.
func TestSemanticForeignColumnsStayAndDamagedVectorsAreReplaced(t *testing.T) {
	e := newSemEnv(t)
	pre := e.open(t, SemanticOff, false)
	foreign := addMem(t, pre, "proj", "Cache", "cache")
	damaged := addMem(t, pre, "proj", "Retry", "retry")
	foreignBlob := []byte(`{"version":1,"vector":[0.1,0.2]}`)
	if _, err := pre.db.Exec(`UPDATE observations SET embedding = ?, embedding_model = 'ollama:bge-m3', embedding_created_at = updated_at WHERE id = ?`, foreignBlob, foreign); err != nil {
		t.Fatal(err)
	}
	if _, err := pre.db.Exec(semanticVectorsDDL); err != nil {
		t.Fatal(err)
	}
	if _, err := pre.db.Exec(`INSERT INTO semantic_vectors(observation_id, model, source_updated_at, vector) SELECT id, ?, updated_at, ? FROM observations WHERE id = ?`,
		e.model, []byte("QJV1 truncated"), damaged); err != nil {
		t.Fatal(err)
	}
	if err := pre.Close(); err != nil {
		t.Fatal(err)
	}
	s := e.open(t, SemanticAuto, true)
	deadline := time.Now().Add(10 * time.Second)
	for _, id := range []int64{foreign, damaged} {
		for {
			r := readEmb(t, s, id)
			_, err := semantic.DecodeVector(r.blob, fakeDim)
			if err == nil && r.model.String == e.model {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("#%d not embedded: %v %+v", id, err, r.model)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	waitFresh(t, s, e.model)
	var model sql.NullString
	var blob []byte
	if err := s.db.QueryRow(`SELECT embedding_model, embedding FROM observations WHERE id = ?`, foreign).Scan(&model, &blob); err != nil {
		t.Fatal(err)
	}
	if model.String != "ollama:bge-m3" || !bytes.Equal(blob, foreignBlob) {
		t.Fatalf("the reserved columns of another tool were touched: %q %q", model.String, blob)
	}
}

func TestSemanticAutoWithoutModelBehavesAsOffAndSaysSoOnce(t *testing.T) {
	logs := captureLog(t)
	e := newSemEnv(t)
	cfg := e.config(SemanticAuto, true)
	cfg.SemanticDir = filepath.Join(t.TempDir(), "no-model")
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if s.sem != nil {
		t.Fatal("a runtime exists without a model")
	}
	addMem(t, s, "proj", "Cache", "cache")
	time.Sleep(50 * time.Millisecond)
	if r := readEmb(t, s, 1); r.blob != nil || r.model.Valid {
		t.Fatal("an embedding was written without a model")
	}
	if got := strings.Count(logs.String(), "no model is installed"); got != 1 {
		t.Fatalf("log says it %d times:\n%s", got, logs.String())
	}
}

func TestSemanticModeOffNeverReadsTheModel(t *testing.T) {
	e := newSemEnv(t)
	opened := false
	old := semanticOpen
	semanticOpen = func(dir string) (Embedder, error) { opened = true; return old(dir) }
	t.Cleanup(func() { semanticOpen = old })
	s := e.open(t, SemanticOff, true) // even with the background flag
	addMem(t, s, "proj", "Cache", "cache")
	if s.sem != nil || opened {
		t.Fatal("mode off read the model")
	}
	if r := readEmb(t, s, 1); r.blob != nil {
		t.Fatal("mode off wrote an embedding")
	}
}

func TestSemanticCloseStopsTheWorkerAndIsRepeatable(t *testing.T) {
	e := newSemEnv(t)
	s, err := New(e.config(SemanticAuto, true))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		addMem(t, s, "proj", fmt.Sprintf("Cache %d", i), "cache invalidation")
	}
	done := make(chan error, 1)
	go func() { done <- s.Close() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Close did not return")
	}
	s.stopSemantic() // again: harmless
	select {
	case <-s.sem.ctx.Done():
	default:
		t.Fatal("the worker context is still live after Close")
	}
}

func TestSemanticIndexIsBoundedAndFiltered(t *testing.T) {
	logs := captureLog(t)
	old := semanticMaxVectors
	semanticMaxVectors = 3
	t.Cleanup(func() { semanticMaxVectors = old })
	e := newSemEnv(t)
	s := e.open(t, SemanticAuto, true)
	var ids []int64
	for i := 0; i < 5; i++ {
		ids = append(ids, addMem(t, s, "proj", fmt.Sprintf("Cache %d", i), "cache invalidation"))
	}
	waitFresh(t, s, e.model)
	r := s.sem
	deadline := time.Now().Add(5 * time.Second)
	for r.index.Load() == nil || len(r.index.Load().entries) != 3 {
		if time.Now().After(deadline) {
			t.Fatal("index never reached its bound")
		}
		time.Sleep(10 * time.Millisecond)
	}
	got, err := r.neighbors(context.Background(), "caché", SearchOptions{}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0] < ids[2] {
		t.Fatalf("neighbors %v: the index must hold the newest three of %v", got, ids)
	}
	if !strings.Contains(logs.String(), "only the newest 3") {
		t.Fatalf("the cap was not announced:\n%s", logs.String())
	}
}

// Scoping works as in the lexical search: project, scope, org and type.
func TestSemanticNeighborsRespectFiltersAndIgnoreDeleted(t *testing.T) {
	e := newSemEnv(t)
	s := e.open(t, SemanticAuto, true)
	mine := addMem(t, s, "Proj-A", "Cache", "cache invalidation")
	other := addMem(t, s, "proj-b", "Cache", "cache invalidation")
	dead := addMem(t, s, "proj-a", "Cache old", "cache")
	deploy := addMem(t, s, "proj-a", "Deploy", "despliegue release")
	if err := s.DeleteObservation(dead, false); err != nil {
		t.Fatal(err)
	}
	waitFresh(t, s, e.model)
	r := s.sem
	var ids []int64
	deadline := time.Now().Add(5 * time.Second)
	for {
		var err error
		ids, err = r.neighbors(context.Background(), "caché", SearchOptions{Project: "proj-a"}, 10)
		if err != nil {
			t.Fatal(err)
		}
		if len(ids) == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("neighbors %v", ids)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if ids[0] != mine || ids[1] != deploy {
		t.Fatalf("project filter: got %v, want [%d %d] (not %d, not the deleted %d)", ids, mine, deploy, other, dead)
	}
	all, _ := r.neighbors(context.Background(), "caché", SearchOptions{}, 10)
	if len(all) != 3 {
		t.Fatalf("unscoped: %v", all)
	}
	if got, _ := r.neighbors(context.Background(), "caché", SearchOptions{Project: "proj-a", Type: "bugfix"}, 10); len(got) != 0 {
		t.Fatalf("type filter: %v", got)
	}
	if got, _ := r.neighbors(context.Background(), "日本語", SearchOptions{}, 10); got != nil {
		t.Fatalf("a query with no known word must find nothing: %v", got)
	}
}

// Saves, edits, deletes and searches from many goroutines while the worker
// embeds and refreshes the index: run with -race.
func TestSemanticConcurrentWritersSearchersAndWorker(t *testing.T) {
	old := semanticDebounce
	semanticDebounce = time.Millisecond
	t.Cleanup(func() { semanticDebounce = old })
	e := newSemEnv(t)
	s := e.open(t, SemanticAuto, true)
	if err := s.CreateSession("sem-s", "proj", "/tmp"); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	words := []string{"cache", "retry", "database", "deploy", "caché", "despliegue"}
	for w := 0; w < 4; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < 15; i++ {
				id, err := s.AddObservation(AddObservationParams{SessionID: "sem-s", Type: "decision", Title: fmt.Sprintf("n%d-%d %s", w, i, words[i%len(words)]),
					Content: words[(i+w)%len(words)] + " body", Project: "proj", Scope: "project"})
				if err != nil {
					t.Error(err)
					return
				}
				switch i % 5 {
				case 2:
					c := words[(i+1)%len(words)] + " edited"
					if _, err := s.UpdateObservation(id, UpdateObservationParams{Content: &c}); err != nil {
						t.Error(err)
					}
				case 4:
					if err := s.DeleteObservation(id, false); err != nil {
						t.Error(err)
					}
				}
			}
		}(w)
	}
	for q := 0; q < 3; q++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 40; i++ {
				if _, err := s.sem.neighbors(context.Background(), words[i%len(words)], SearchOptions{Project: "proj"}, 5); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()
	waitFresh(t, s, e.model)
}

// fakeModel copies the committed fake model (internal/qbit/semantic/testdata)
// into dir and returns its install record.
func fakeModel(t testing.TB, dir string) semantic.Record {
	t.Helper()
	src := filepath.Join("..", "qbit", "semantic", "testdata", "fake-model")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{semantic.ConfigFile, semantic.TokenizerFile, semantic.WeightsFile, semantic.RecordName} {
		b, err := os.ReadFile(filepath.Join(src, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	rec, err := semantic.ReadRecord(dir)
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

// fakeDim is the dimension of the fake model.
const fakeDim = 8
