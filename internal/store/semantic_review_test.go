package store

import (
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Findings of the review of PR #50 (L11).

// R3-001: a persistent failure to delete a damaged vector must not make the
// worker spin: it backs off like any other failed pass.
func TestSemanticPersistentClearFailureBacksOff(t *testing.T) {
	logs := captureLog(t)
	oldRetry, oldTick := semanticRetry, semanticScanEvery
	semanticRetry, semanticScanEvery = 100*time.Millisecond, time.Hour
	t.Cleanup(func() { semanticRetry, semanticScanEvery = oldRetry, oldTick })
	e := newSemEnv(t)
	pre := e.open(t, SemanticOff, false)
	addMem(t, pre, "proj", "Cache", "cache")
	if _, err := pre.db.Exec(semanticVectorsDDL); err != nil {
		t.Fatal(err)
	}
	// A vector that claims this model and decodes to nothing, and a table that
	// refuses to delete it.
	if _, err := pre.db.Exec(`INSERT INTO semantic_vectors(observation_id, model, source_updated_at, vector)
		SELECT id, ?, updated_at, ? FROM observations`, e.model, []byte("QJV1 damaged")); err != nil {
		t.Fatal(err)
	}
	if _, err := pre.db.Exec(`CREATE TRIGGER no_delete BEFORE DELETE ON semantic_vectors BEGIN SELECT RAISE(ABORT, 'blocked'); END`); err != nil {
		t.Fatal(err)
	}
	if err := pre.Close(); err != nil {
		t.Fatal(err)
	}
	count := hookCounts(t)
	s := e.open(t, SemanticAuto, true)
	time.Sleep(700 * time.Millisecond)
	if n := count("sync"); n > 12 {
		t.Fatalf("%d index refreshes in 700 ms with a retry delay of 100 ms: the worker spins", n)
	}
	if n := count("sync"); n < 2 {
		t.Fatalf("%d index refreshes: the worker did not retry at all", n)
	}
	if n := strings.Count(logs.String(), "clearing damaged"); n > 3 {
		t.Fatalf("the failure was logged %d times", n)
	}
	_ = s
}

// A refresh of the index that fails must not lose the vectors the worker has
// written since: the next pass redoes the refresh.
func TestSemanticFailedIndexRefreshKeepsTheFreshVectors(t *testing.T) {
	captureLog(t)
	oldRetry, oldTick, oldDebounce := semanticRetry, semanticScanEvery, semanticDebounce
	semanticRetry, semanticScanEvery, semanticDebounce = 50*time.Millisecond, time.Hour, time.Millisecond
	t.Cleanup(func() { semanticRetry, semanticScanEvery, semanticDebounce = oldRetry, oldTick, oldDebounce })
	e := newSemEnv(t)
	s := e.open(t, SemanticAuto, true)
	a := addMem(t, s, "proj", "Cache note", "cache invalidation")
	addMem(t, s, "proj", "Retry note", "retry backoff")
	waitFresh(t, s, e.model)
	waitIndexSize(t, s, 2)

	var armed atomic.Bool
	oldFault := semanticSyncFault
	semanticSyncFault = func() error {
		if armed.CompareAndSwap(true, false) {
			return errors.New("injected refresh failure")
		}
		return nil
	}
	t.Cleanup(func() { semanticSyncFault = oldFault })
	armed.Store(true)
	// The edit replaces a vector the index holds: the worker must refresh the
	// index, and its first attempt fails.
	c := "deploy release despliegue"
	if _, err := s.UpdateObservation(a, UpdateObservationParams{Content: &c}); err != nil {
		t.Fatal(err)
	}
	waitFresh(t, s, e.model)
	deadline := time.Now().Add(5 * time.Second)
	for {
		var version string
		if err := s.db.QueryRow(`SELECT updated_at FROM observations WHERE id = ?`, a).Scan(&version); err != nil {
			t.Fatal(err)
		}
		idx := s.sem.index.Load()
		for i, en := range idx.entries {
			if en.id == a && en.version == version {
				_ = i
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("the index still holds the vector from before the edit: the fresh vectors were dropped by the failed refresh")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
