package store

import (
	"bytes"
	"log"
	"strings"
	"testing"
	"time"
)

// D2: the worker's first statement is a CREATE TABLE; another connection that
// holds the write lock at that moment must delay it, not break it or fill the
// log with a mislabelled error and "no such table" follow-ups.
func TestSemanticStartupWaitsOutALockedDatabase(t *testing.T) {
	var buf bytes.Buffer
	oldOut := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(oldOut) })
	captureLog(t)
	oldBusy, oldRetry := semanticBusy, semanticRetry
	semanticBusy, semanticRetry = 50*time.Millisecond, 3*time.Second
	t.Cleanup(func() { semanticBusy, semanticRetry = oldBusy, oldRetry })

	e := newSemEnv(t)
	release := make(chan struct{})
	oldOpen := semanticOpen
	semanticOpen = func(dir string) (Embedder, error) {
		<-release
		return oldOpen(dir)
	}
	t.Cleanup(func() { semanticOpen = oldOpen })
	s := e.open(t, SemanticAuto, true)
	addMem(t, s, "proj", "Cache", "cache invalidation")
	tx, err := s.db.Begin() // BEGIN IMMEDIATE: the write lock
	if err != nil {
		t.Fatal(err)
	}
	close(release) // the worker now runs into the lock
	time.Sleep(600 * time.Millisecond)
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	released := time.Now()
	deadline := released.Add(1500 * time.Millisecond)
	for {
		fresh, live, err := s.SemanticCounts(t.Context(), e.model)
		if err != nil {
			t.Fatal(err)
		}
		if fresh == live && live == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("not embedded %v after the lock was released: the startup does not retry on its own", time.Since(released))
		}
		time.Sleep(10 * time.Millisecond)
	}
	out := buf.String()
	if strings.Contains(out, "search expansion tier") {
		t.Fatalf("the semantic worker's failure is logged as a search expansion tier:\n%s", out)
	}
	if strings.Contains(out, "no such table") {
		t.Fatalf("follow-up noise after the failed CREATE TABLE:\n%s", out)
	}
}
