package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/qbitdevz/qbit-jay/internal/qbit/semantic"
)

// M4 L9: the vectors live in a table of their own, not in the memory's row.

// ftsDigest hashes every block of the full-text index: any write that touches
// the indexed columns of an observation changes it.
func ftsDigest(t *testing.T, s *Store) string {
	t.Helper()
	rows, err := s.db.Query(`SELECT id, block FROM observations_fts_data ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	h := sha256.New()
	for rows.Next() {
		var id int64
		var b []byte
		if err := rows.Scan(&id, &b); err != nil {
			t.Fatal(err)
		}
		_, _ = fmt.Fprintf(h, "%d:", id)
		h.Write(b)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func rowsDump(t *testing.T, s *Store) string {
	t.Helper()
	var out sql.NullString
	if err := s.db.QueryRow(`SELECT group_concat(id || '|' || title || '|' || content || '|' || updated_at, ';') FROM (SELECT * FROM observations ORDER BY id)`).Scan(&out); err != nil {
		t.Fatal(err)
	}
	return out.String
}

func TestSemanticVectorWritesNeverTouchTheMemoryRowOrTheTextIndex(t *testing.T) {
	e := newSemEnv(t)
	pre := e.open(t, SemanticOff, false)
	for i := 0; i < 12; i++ {
		addMem(t, pre, "proj", fmt.Sprintf("Cache %d", i), "cache invalidation despliegue")
	}
	rowsBefore, before := rowsDump(t, pre), ftsDigest(t, pre)
	if err := pre.Close(); err != nil {
		t.Fatal(err)
	}

	s := e.open(t, SemanticAuto, true)
	waitFresh(t, s, e.model)
	if n := vectorCount(t, s); n != 12 {
		t.Fatalf("%d vectors", n)
	}
	var reserved int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM observations WHERE embedding IS NOT NULL OR embedding_model IS NOT NULL OR embedding_created_at IS NOT NULL`).Scan(&reserved); err != nil {
		t.Fatal(err)
	}
	if reserved != 0 {
		t.Fatalf("%d memories had their reserved embedding columns written", reserved)
	}
	if rowsDump(t, s) != rowsBefore {
		t.Fatal("embedding changed a memory row")
	}
	if ftsDigest(t, s) != before {
		t.Fatal("embedding wrote to the full-text index")
	}
}

func TestSemanticModeOffAndNoModelCreateNoTable(t *testing.T) {
	captureLog(t)
	e := newSemEnv(t)
	noModel := e.config(SemanticAuto, true)
	noModel.SemanticDir = t.TempDir()
	for name, cfg := range map[string]Config{"off": e.config(SemanticOff, true), "no model": noModel} {
		s, err := New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		addMem(t, s, "proj", "Cache "+name, "cache "+name)
		time.Sleep(50 * time.Millisecond)
		if hasVectorTable(t, s) {
			t.Fatalf("%s: the side table exists", name)
		}
		_ = s.Close()
	}
	// A one-shot search never creates it either.
	s := e.open(t, SemanticAuto, false)
	if _, err := s.SearchContext(context.Background(), "invalidar", SearchOptions{Project: "proj", Limit: 10}); err != nil {
		t.Fatal(err)
	}
	if hasVectorTable(t, s) {
		t.Fatal("a one-shot search created the side table")
	}
	if fresh, live, err := s.SemanticCounts(context.Background(), e.model); err != nil || fresh != 0 || live != 2 {
		t.Fatalf("counts without a table: %d %d %v", fresh, live, err)
	}
}

// What T5 wrote into the reserved columns moves to the side table and the
// columns are emptied; another tool's values stay where they are.
func TestSemanticMigratesTheColumnsT5Wrote(t *testing.T) {
	e := newSemEnv(t)
	pre := e.open(t, SemanticOff, false)
	t5 := addMem(t, pre, "proj", "Cache", "cache")
	other := addMem(t, pre, "proj", "Retry", "retry")
	gone := addMem(t, pre, "proj", "Old", "tabla")
	// A unit vector the real embedding is not, so that keeping it (fresh) can
	// be told from computing it again.
	marker := make([]float32, fakeDim)
	marker[7] = 1
	blob := semantic.EncodeVector(marker)
	for _, id := range []int64{t5, gone} {
		if _, err := pre.db.Exec(`UPDATE observations SET embedding = ?, embedding_model = ?, embedding_created_at = updated_at WHERE id = ?`, blob, e.model, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pre.db.Exec(`UPDATE observations SET embedding = ?, embedding_model = 'ollama:x', embedding_created_at = 'x' WHERE id = ?`, []byte("other tool"), other); err != nil {
		t.Fatal(err)
	}
	if err := pre.DeleteObservation(gone, false); err != nil {
		t.Fatal(err)
	}
	if err := pre.Close(); err != nil {
		t.Fatal(err)
	}

	s := e.open(t, SemanticAuto, true)
	waitFresh(t, s, e.model)
	r := readEmb(t, s, t5)
	if !bytes.Equal(r.blob, blob) || r.created.String != r.updated {
		t.Fatalf("the T5 vector was not moved as it was: %v %+v", r.blob, r)
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM observations WHERE embedding_model LIKE 'qbit:%' OR (id = ? AND embedding IS NOT NULL)`, t5).Scan(&n); err != nil || n != 0 {
		t.Fatalf("the columns were not emptied: %d %v", n, err)
	}
	var model sql.NullString
	var other2 []byte
	if err := s.db.QueryRow(`SELECT embedding_model, embedding FROM observations WHERE id = ?`, other).Scan(&model, &other2); err != nil {
		t.Fatal(err)
	}
	if model.String != "ollama:x" || string(other2) != "other tool" {
		t.Fatalf("another tool's columns were touched: %q %q", model.String, other2)
	}
	if g := readEmb(t, s, gone); g.blob != nil {
		t.Fatal("a deleted memory kept its vector")
	}
}

func TestSemanticDropsTheVectorsOfDeletedMemories(t *testing.T) {
	old := semanticScanEvery
	semanticScanEvery = 30 * time.Millisecond // the rescan that tidies the table
	t.Cleanup(func() { semanticScanEvery = old })
	e := newSemEnv(t)
	s := e.open(t, SemanticAuto, true)
	soft := addMem(t, s, "proj", "Soft", "cache")
	hard := addMem(t, s, "proj", "Hard", "retry")
	keep := addMem(t, s, "proj", "Keep", "deploy")
	waitFresh(t, s, e.model)
	if err := s.DeleteObservation(soft, false); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteObservation(hard, true); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for vectorCount(t, s) != 1 {
		if time.Now().After(deadline) {
			t.Fatalf("%d vectors left", vectorCount(t, s))
		}
		s.semanticKick()
		time.Sleep(20 * time.Millisecond)
	}
	if readEmb(t, s, keep).blob == nil {
		t.Fatal("the live memory lost its vector")
	}
}

// With the mode off, a database that holds vectors answers exactly like the same
// database without them: search, context and what a save stores. (Their speed
// is the 8-round diagnostic of docs/qbit/BASELINE.md, "side table".)
func TestSemanticOffOnADatabaseWithVectorsBehavesAsWithout(t *testing.T) {
	e := newSemEnv(t)
	seed := e.open(t, SemanticOff, false)
	for i, title := range []string{"Invalidar entradas", "Cache invalidation", "Guardar en caché", "Retry backoff", "Database note", "Deploy release"} {
		addMem(t, seed, "proj", title, fmt.Sprintf("content %d cache retry deploy", i))
	}
	observe := func(s *Store) string {
		var out string
		for _, q := range []string{"invalidar", "cache", "retry", "nothing at all", "deploy release"} {
			rs, err := s.SearchContext(context.Background(), q, SearchOptions{Project: "proj", Limit: 10})
			if err != nil {
				t.Fatal(err)
			}
			out += fmt.Sprintf("%s:%v;", q, ids(rs))
			ps, err := s.SearchPreviewsContext(context.Background(), q, SearchOptions{Project: "proj", Limit: 10})
			if err != nil {
				t.Fatal(err)
			}
			out += fmt.Sprintf("%v;", previewIDs(ps))
		}
		ctx, err := s.FormatContext("proj", "project")
		if err != nil {
			t.Fatal(err)
		}
		return out + rowsDump(t, s) + ctx
	}
	without := observe(seed)
	if err := seed.Close(); err != nil {
		t.Fatal(err)
	}
	bg := e.open(t, SemanticAuto, true)
	waitFresh(t, bg, e.model)
	if err := bg.Close(); err != nil {
		t.Fatal(err)
	}
	off := e.open(t, SemanticOff, true)
	if vectorCount(t, off) != 6 {
		t.Fatalf("%d vectors in the database", vectorCount(t, off))
	}
	if got := observe(off); got != without {
		t.Fatalf("a database with vectors answers differently with the mode off:\n%s\nvs\n%s", got, without)
	}
	// A save with the mode off stores a row and no vector.
	id := addMem(t, off, "proj", "Fresh note", "written with the mode off")
	if readEmb(t, off, id).blob != nil || vectorCount(t, off) != 6 {
		t.Fatal("a save with the mode off wrote a vector")
	}
}

// hookCounts counts the worker's heavy steps by name.
func hookCounts(t *testing.T) func(string) int {
	t.Helper()
	var mu sync.Mutex
	counts := map[string]int{}
	old := semanticHook
	semanticHook = func(event string) {
		mu.Lock()
		counts[event]++
		mu.Unlock()
	}
	t.Cleanup(func() { semanticHook = old })
	return func(event string) int {
		mu.Lock()
		defer mu.Unlock()
		return counts[event]
	}
}

// What a save triggers must stay light (T6: the worker's passes competed with
// saves for the writer): the housekeeping that scans the tables and the full
// refresh of the index run at start and on the periodic rescan, not after every
// save; a save names the memory to embed (no scan for what is missing), and its
// vector is appended to the index as it is written.
func TestSemanticSteadyStatePassesDoNotRescanTheTables(t *testing.T) {
	old := semanticScanEvery
	semanticScanEvery = time.Hour
	t.Cleanup(func() { semanticScanEvery = old })
	oldDebounce := semanticDebounce
	semanticDebounce = time.Millisecond
	t.Cleanup(func() { semanticDebounce = oldDebounce })
	count := hookCounts(t)
	e := newSemEnv(t)
	s := e.open(t, SemanticAuto, true)
	first := addMem(t, s, "proj", "Invalidar entradas", "invalidar entradas viejas")
	waitFresh(t, s, e.model)
	waitIndexSize(t, s, 1)
	housekeeping, syncs, scans := count("housekeeping"), count("sync"), count("scan")
	if housekeeping != 1 {
		t.Fatalf("%d housekeeping passes at start", housekeeping)
	}
	for i := 0; i < 6; i++ {
		id := addMem(t, s, "proj", fmt.Sprintf("Cache %d", i), "cache invalidation")
		waitFresh(t, s, e.model)
		waitIndexSize(t, s, 2+i)
		got, err := s.sem.neighbors(context.Background(), "invalidar", SearchOptions{Project: "proj"}, 20)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, g := range got {
			found = found || g == id
		}
		if !found {
			t.Fatalf("the new memory #%d is not in the index: %v", id, got)
		}
	}
	if count("housekeeping") != housekeeping || count("sync") != syncs || count("scan") != scans {
		t.Fatalf("saves caused %d housekeeping passes, %d full index refreshes and %d scans of the memories",
			count("housekeeping")-housekeeping, count("sync")-syncs, count("scan")-scans)
	}
	// An edit replaces a vector the index holds: that is a full refresh.
	c := "deploy release despliegue"
	if _, err := s.UpdateObservation(first, UpdateObservationParams{Content: &c}); err != nil {
		t.Fatal(err)
	}
	waitFresh(t, s, e.model)
	deadline := time.Now().Add(5 * time.Second)
	for count("sync") == syncs {
		if time.Now().After(deadline) {
			t.Fatal("an edit did not refresh the index")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func waitIndexSize(t *testing.T, s *Store, n int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if idx := s.sem.index.Load(); idx != nil && len(idx.entries) == n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the index never held %d vectors", n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
