package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Close must cancel a manual CompactFTS run too, in either mode, and the
// manual call returns as canceled instead of holding Close for up to ftsMaxRun.
func TestCloseCancelsAManualCompaction(t *testing.T) {
	for _, mode := range []FTSCompactMode{FTSCompactOff, FTSCompactAuto} {
		t.Run(fmt.Sprintf("mode=%q", mode), func(t *testing.T) {
			inPause := make(chan struct{})
			var once sync.Once
			ftsTestTunables(t, func() {
				ftsStepPages = 2
				ftsMinPause = 30 * time.Second // the run sleeps between steps
				ftsMaxRun = 60 * time.Second
				ftsStepHook = func(step int) {
					if step >= 0 { // called before the first step; the run then pauses 30 s after it
						once.Do(func() { close(inPause) })
					}
				}
			})
			s := newCompactStore(t, mode)
			saveN(t, s, 0, 400)
			type out struct {
				res FTSCompactResult
				err error
			}
			done := make(chan out, 1)
			go func() {
				// A context that never ends: only Close can stop this run.
				res, err := s.CompactFTS(context.Background())
				done <- out{res, err}
			}()
			select {
			case <-inPause:
			case <-time.After(10 * time.Second):
				t.Fatal("the manual run never reached its second step")
			}
			time.Sleep(300 * time.Millisecond) // the first step is done and the run is in its pause
			start := time.Now()
			if err := s.Close(); err != nil {
				t.Fatalf("close: %v", err)
			}
			if d := time.Since(start); d > 5*time.Second {
				t.Fatalf("Close took %s while a manual run was in its pause", d)
			}
			select {
			case o := <-done:
				if o.err != nil || o.res.Skipped != "canceled" {
					t.Fatalf("manual run ended with %+v, %v; want skipped canceled", o.res, o.err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the manual run did not return after Close")
			}
			// After Close no new manual run starts.
			if _, err := s.CompactFTS(context.Background()); !errors.Is(err, ErrFTSCompactionRunning) {
				t.Fatalf("CompactFTS after Close: %v", err)
			}
		})
	}
}

// The compaction connection opens the exact file the store opened, not a path
// rebuilt from the config.
func TestCompactionOpensTheStoresOwnDatabaseFile(t *testing.T) {
	ftsTestTunables(t, func() { ftsStepPages = 8 })
	s := newCompactStore(t, FTSCompactOff)
	saveN(t, s, 0, 400)
	want := s.dbPath
	if want == "" {
		t.Fatal("the store did not record the path it opened")
	}
	// A config that no longer describes the open database.
	other := t.TempDir()
	s.cfg.DataDir = other
	var opened []string
	orig := openDB
	openDB = func(p string, g *databaseGeneration) (*sql.DB, error) {
		opened = append(opened, p)
		return orig(p, g)
	}
	t.Cleanup(func() { openDB = orig })
	res, err := s.CompactFTS(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Skipped != "" || res.Steps == 0 || res.SegmentsAfter >= res.SegmentsBefore {
		t.Fatalf("compaction did not work on the store's own database: %+v", res)
	}
	if len(opened) != 1 || opened[0] != want {
		t.Fatalf("compaction opened %q, want exactly %q", opened, want)
	}
	if entries, _ := os.ReadDir(other); len(entries) != 0 {
		t.Fatalf("compaction created files in the configured directory: %v", entries)
	}
}

// Observations that arrive by import or sync pull grow the FTS index like
// saves do, so they count toward the write trigger.
func TestImportedAndPulledObservationsCountTowardTheTrigger(t *testing.T) {
	var runs atomic.Int32
	ftsTestTunables(t, func() {
		ftsWritesTrigger = 5
		ftsRunHook = func(started bool) {
			if started {
				runs.Add(1)
			}
		}
	})
	s := newCompactStore(t, FTSCompactAuto)
	p := "alpha"
	var imported []Observation
	for i := 0; i < 4; i++ {
		imported = append(imported, Observation{SyncID: fmt.Sprintf("obs-imp-%d", i), SessionID: "s1", Project: &p, Type: "note",
			Title: fmt.Sprintf("imported %d", i), Content: fmt.Sprintf("imported body %d", i), Scope: "project",
			CreatedAt: "2026-01-01 00:00:00", UpdatedAt: "2026-01-01 00:00:00"})
	}
	if _, err := s.Import(&ExportData{Observations: imported}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)
	if runs.Load() != 0 || s.fts.writes.Load() != 4 {
		t.Fatalf("after importing 4: runs %d, writes %d (want 0 and 4)", runs.Load(), s.fts.writes.Load())
	}
	mut := func(tag string) SyncMutation {
		raw := fmt.Sprintf(`{"sync_id":"obs-pull-%s","session_id":"s1","project":"alpha","type":"note","title":"pulled %s","content":"pulled body %s","scope":"project"}`, tag, tag, tag)
		return SyncMutation{Entity: SyncEntityObservation, EntityKey: "obs-pull-" + tag, Op: SyncOpUpsert, Payload: raw}
	}
	if err := s.ApplyPulledChunk(DefaultSyncTargetKey, "chunk-1", []SyncMutation{mut("a")}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the fifth write (a pulled chunk) to start a run", func() bool { return runs.Load() == 1 })
	// A chunk that was already imported is not counted again.
	before := s.fts.writes.Load()
	if err := s.ApplyPulledChunk(DefaultSyncTargetKey, "chunk-1", []SyncMutation{mut("a")}); err != nil {
		t.Fatal(err)
	}
	if got := s.fts.writes.Load(); got != before {
		t.Fatalf("an already imported chunk counted: %d -> %d", before, got)
	}
	// A single pulled mutation counts as one.
	m := mut("b")
	m.Seq = 1000
	if err := s.ApplyPulledMutation(DefaultSyncTargetKey, m); err != nil {
		t.Fatal(err)
	}
	if got := s.fts.writes.Load(); got != before+1 {
		t.Fatalf("a pulled mutation counted %d, want 1", got-before)
	}
}
