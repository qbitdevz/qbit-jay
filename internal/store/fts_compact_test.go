package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// ftsTestTunables shrinks the compaction tunables for one test and restores
// them afterwards.
func ftsTestTunables(t *testing.T, apply func()) {
	t.Helper()
	w, sd, rd, sl, sp, mr, mp, bt := ftsWritesTrigger, ftsStartupDelay, ftsRetryDelay, ftsSegmentLimit, ftsStepPages, ftsMaxRun, ftsMinPause, ftsBusyTimeout
	sh, rh := ftsStepHook, ftsRunHook
	t.Cleanup(func() {
		ftsWritesTrigger, ftsStartupDelay, ftsRetryDelay, ftsSegmentLimit, ftsStepPages, ftsMaxRun, ftsMinPause, ftsBusyTimeout = w, sd, rd, sl, sp, mr, mp, bt
		ftsStepHook, ftsRunHook = sh, rh
	})
	// Defaults for tests: nothing starts by itself unless the test says so.
	ftsStartupDelay = time.Hour
	ftsRetryDelay = time.Hour
	ftsWritesTrigger = 1 << 40
	ftsSegmentLimit = 3
	ftsMinPause = time.Millisecond
	apply()
}

func newCompactStore(t *testing.T, mode FTSCompactMode) *Store {
	t.Helper()
	cfg := mustDefaultConfig(t)
	cfg.DataDir = t.TempDir()
	cfg.DedupeWindow = time.Hour
	cfg.FTSCompact = mode
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.CreateSession("s1", "alpha", "/tmp/alpha"); err != nil {
		t.Fatal(err)
	}
	return s
}

func saveN(t testing.TB, s *Store, from, n int) {
	t.Helper()
	for i := from; i < from+n; i++ {
		if _, err := s.AddObservation(AddObservationParams{
			SessionID: "s1", Type: "note", Project: "alpha", Scope: "project",
			Title:   fmt.Sprintf("memory %05d about topic%d", i, i%17),
			Content: fmt.Sprintf("body %05d mentions widget%d and gadget%d and common words", i, i%23, i%29),
		}); err != nil {
			t.Fatalf("save %d: %v", i, err)
		}
	}
}

func searchSignature(t *testing.T, s *Store) string {
	t.Helper()
	var b strings.Builder
	for _, q := range []string{"widget3", "topic5 common", "gadget7 words", "memory"} {
		for _, mode := range []string{"all", "any"} {
			res, err := s.Search(q, SearchOptions{Project: "alpha", Limit: 15, MatchMode: mode})
			if err != nil {
				t.Fatalf("search %q: %v", q, err)
			}
			fmt.Fprintf(&b, "%s/%s:", q, mode)
			for _, r := range res {
				fmt.Fprintf(&b, " %d@%g", r.ID, r.Rank)
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}

func integrityCheck(t *testing.T, s *Store) {
	t.Helper()
	if _, err := s.db.Exec(`INSERT INTO observations_fts(observations_fts, rank) VALUES('integrity-check', 1)`); err != nil {
		t.Fatalf("fts integrity-check: %v", err)
	}
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestCompactFTSMergesSegmentsAndKeepsResults(t *testing.T) {
	ftsTestTunables(t, func() { ftsStepPages = 8 })
	s := newCompactStore(t, FTSCompactOff)
	saveN(t, s, 0, 400)
	before, err := s.FTSSegments(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if before <= ftsSegmentLimit {
		t.Fatalf("fixture has %d segments, need more than %d", before, ftsSegmentLimit)
	}
	want := searchSignature(t, s)
	res, err := s.CompactFTS(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Skipped != "" || res.Steps == 0 || res.SegmentsBefore != before || res.SegmentsAfter >= before {
		t.Fatalf("unexpected result %+v (segments before %d)", res, before)
	}
	if got := searchSignature(t, s); got != want {
		t.Fatalf("search results changed by compaction:\n%s\n---\n%s", want, got)
	}
	integrityCheck(t, s)
	// A second run finds little or nothing to do and keeps the results.
	if _, err := s.CompactFTS(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := searchSignature(t, s); got != want {
		t.Fatal("search results changed by the second compaction")
	}
}

func TestCompactFTSIsNotNeededOnACompactIndex(t *testing.T) {
	ftsTestTunables(t, func() {})
	s := newCompactStore(t, FTSCompactOff)
	saveN(t, s, 0, 2)
	res, err := s.CompactFTS(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Skipped != "not needed" || res.Steps != 0 {
		t.Fatalf("result %+v", res)
	}
	var cfg int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM observations_fts_config WHERE k = 'usermerge'`).Scan(&cfg); err != nil {
		t.Fatal(err)
	}
	if cfg != 0 {
		t.Fatal("a run that had nothing to do still wrote the usermerge option")
	}
}

func TestCompactFTSNeverRunsTwiceAtOnce(t *testing.T) {
	var running, peak, runs atomic.Int32
	release := make(chan struct{})
	var releaseOnce sync.Once
	open := func() { releaseOnce.Do(func() { close(release) }) }
	ftsTestTunables(t, func() {
		ftsWritesTrigger = 1
		ftsStepPages = 4
		ftsRunHook = func(started bool) {
			if !started {
				running.Add(-1)
				return
			}
			n := running.Add(1)
			for {
				p := peak.Load()
				if n <= p || peak.CompareAndSwap(p, n) {
					break
				}
			}
			if runs.Add(1) == 1 {
				<-release // hold the first run open before it does anything
			}
		}
	})
	s := newCompactStore(t, FTSCompactAuto)
	t.Cleanup(open)    // runs before the store's Close, which waits for the run
	saveN(t, s, 0, 20) // the first save starts the run; every later save is a trigger that must not start another
	eventually(t, "a run to start", func() bool { return runs.Load() >= 1 })
	// The explicit call refuses while the automatic run is in flight.
	if _, err := s.CompactFTS(context.Background()); !errors.Is(err, ErrFTSCompactionRunning) {
		t.Fatalf("CompactFTS during a run: %v, want ErrFTSCompactionRunning", err)
	}
	saveN(t, s, 20, 50)
	if runs.Load() != 1 || peak.Load() != 1 {
		t.Fatalf("runs %d, peak concurrency %d while one run is held, want 1 and 1", runs.Load(), peak.Load())
	}
	open()
	saveN(t, s, 70, 100) // more triggers while runs come and go
	eventually(t, "the runs to end", func() bool { return running.Load() == 0 })
	if peak.Load() != 1 {
		t.Fatalf("peak concurrency %d", peak.Load())
	}
	integrityCheck(t, s)
}

func TestSavesAndSearchesProceedDuringCompaction(t *testing.T) {
	var steps atomic.Int32
	ftsTestTunables(t, func() {
		ftsStepPages = 2
		ftsMinPause = 2 * time.Millisecond
		ftsBusyTimeout = 2 * time.Second // this test is about progress, not about skipping
		ftsStepHook = func(int) { steps.Add(1) }
	})
	s := newCompactStore(t, FTSCompactOff)
	saveN(t, s, 0, 400)
	var wg sync.WaitGroup
	var saved, searched atomic.Int32
	errs := make(chan error, 8)
	var compaction FTSCompactResult
	done := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(done)
		var err error
		compaction, err = s.CompactFTS(context.Background())
		if err != nil {
			errs <- fmt.Errorf("compaction: %w", err)
		}
	}()
	for w := 0; w < 3; w++ {
		w := w
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; ; i++ {
				select {
				case <-done:
					return
				default:
				}
				if w == 0 {
					if _, err := s.AddObservation(AddObservationParams{SessionID: "s1", Type: "note", Project: "alpha", Scope: "project",
						Title: fmt.Sprintf("during compaction %d", i), Content: fmt.Sprintf("written while merging number %d marker-during", i)}); err != nil {
						errs <- fmt.Errorf("save: %w", err)
						return
					}
					saved.Add(1)
				} else {
					if _, err := s.Search("widget3", SearchOptions{Project: "alpha", Limit: 10}); err != nil {
						errs <- fmt.Errorf("search: %w", err)
						return
					}
					searched.Add(1)
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	// The run merged (steps) but its own segment counts say nothing under load:
	// the concurrent writer flushes a new segment on every commit, so the count
	// at the end of the run can equal the count at its start (a merged level
	// is replaced by a fresh one). That segments shrink without concurrent
	// writes is asserted by TestCompactFTSMergesSegmentsAndKeepsResults.
	if compaction.Steps < 3 {
		t.Fatalf("compaction %+v", compaction)
	}
	if saved.Load() == 0 || searched.Load() == 0 {
		t.Fatalf("no progress while compacting: %d saves, %d searches (%d steps)", saved.Load(), searched.Load(), steps.Load())
	}
	// Everything written during the merge is findable and the index is sound.
	var found int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM observations_fts WHERE observations_fts MATCH 'marker'`).Scan(&found); err != nil {
		t.Fatal(err)
	}
	if found != int(saved.Load()) {
		t.Fatalf("found %d of %d memories saved during compaction", found, saved.Load())
	}
	integrityCheck(t, s)
}

func TestCompactFTSSkipsUnderContention(t *testing.T) {
	ftsTestTunables(t, func() { ftsBusyTimeout = 10 * time.Millisecond })
	s := newCompactStore(t, FTSCompactOff)
	saveN(t, s, 0, 200)
	// Another connection holds the write lock.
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
	start := time.Now()
	res, err := s.CompactFTS(context.Background())
	if err != nil {
		t.Fatalf("contention is not an error: %v", err)
	}
	if res.Skipped != "contention" {
		t.Fatalf("result %+v, want skipped for contention", res)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("the run waited %s for the writer", time.Since(start))
	}
	if _, err := conn.ExecContext(context.Background(), `ROLLBACK`); err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
	// Once the lock is gone the next run proceeds.
	if res, err := s.CompactFTS(context.Background()); err != nil || res.Skipped != "" {
		t.Fatalf("run after the lock was released: %+v, %v", res, err)
	}
}

func TestCloseDuringCompactionCancelsAndWaits(t *testing.T) {
	inStep := make(chan struct{})
	var once sync.Once
	var runs atomic.Int32
	var logMu sync.Mutex
	var logged []string
	prevLog := ftsLogf
	ftsLogf = func(f string, a ...any) {
		logMu.Lock()
		defer logMu.Unlock()
		logged = append(logged, fmt.Sprintf(f, a...))
	}
	t.Cleanup(func() { ftsLogf = prevLog })
	ftsTestTunables(t, func() {
		ftsWritesTrigger = 1
		ftsStepPages = 2
		ftsMinPause = 30 * time.Second // the run sleeps between steps; without cancellation Close would wait this long
		ftsRunHook = func(started bool) {
			if started {
				runs.Add(1)
			}
		}
		ftsStepHook = func(step int) {
			if step >= 0 {
				once.Do(func() { close(inStep) })
			}
		}
	})
	cfg := mustDefaultConfig(t)
	cfg.DataDir = t.TempDir()
	cfg.DedupeWindow = time.Hour
	cfg.FTSCompact = FTSCompactAuto
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreateSession("s1", "alpha", "/tmp/alpha"); err != nil {
		t.Fatal(err)
	}
	ftsWritesTrigger = 1 << 40
	saveN(t, s, 0, 400)
	ftsWritesTrigger = 1
	saveN(t, s, 400, 1) // starts the run
	select {
	case <-inStep:
	case <-time.After(10 * time.Second):
		t.Fatal("the run never reached its second step")
	}
	time.Sleep(300 * time.Millisecond) // the first step is done and the run is in its pause
	start := time.Now()
	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("Close took %s with the run in its 30 s pause: it did not cancel the run", d)
	}
	if s.fts.running.Load() {
		t.Fatal("a run is still flagged as running after Close")
	}
	logMu.Lock()
	canceledLine := false
	for _, l := range logged {
		if strings.Contains(l, "canceled") {
			canceledLine = true
		}
	}
	logMu.Unlock()
	if !canceledLine {
		t.Fatalf("the run did not end as canceled; log: %q", logged)
	}
	// No run starts after Close, whatever the triggers do.
	s.noteObservationWrites(1)
	s.fts.kick()
	time.Sleep(20 * time.Millisecond)
	if s.fts.running.Load() || runs.Load() != 1 {
		t.Fatalf("a run started after Close (runs=%d)", runs.Load())
	}
	// The interrupted index is sound and searchable.
	s2, err := New(cfg)
	if err != nil {
		t.Fatalf("reopen after an interrupted compaction: %v", err)
	}
	defer func() { _ = s2.Close() }()
	integrityCheck(t, s2)
	res, err := s2.Search("widget3", SearchOptions{Project: "alpha", Limit: 5})
	if err != nil || len(res) == 0 {
		t.Fatalf("search after reopen: %d results, %v", len(res), err)
	}
}

func TestAutoCompactionStartsOnWritesAndOnStartup(t *testing.T) {
	var runs atomic.Int32
	ftsTestTunables(t, func() {
		ftsWritesTrigger = 10
		ftsRunHook = func(started bool) {
			if started {
				runs.Add(1)
			}
		}
	})
	s := newCompactStore(t, FTSCompactAuto)
	saveN(t, s, 0, 9)
	time.Sleep(50 * time.Millisecond)
	if runs.Load() != 0 {
		t.Fatalf("a run started after 9 writes (trigger 10)")
	}
	saveN(t, s, 9, 1)
	eventually(t, "the 10th write to start a run", func() bool { return runs.Load() == 1 })
	// A replayed save is not a write.
	before := s.fts.writes.Load()
	if _, err := s.AddObservationWithResult(AddObservationParams{SessionID: "s1", Type: "note", Project: "alpha", Scope: "project",
		Title: "op", Content: "operation one", OperationID: "op-1"}); err != nil {
		t.Fatal(err)
	}
	afterFirst := s.fts.writes.Load()
	if _, err := s.AddObservationWithResult(AddObservationParams{SessionID: "s1", Type: "note", Project: "alpha", Scope: "project",
		Title: "op", Content: "operation one", OperationID: "op-1"}); err != nil {
		t.Fatal(err)
	}
	if afterFirst != before+1 || s.fts.writes.Load() != afterFirst {
		t.Fatalf("writes counter: %d, %d, %d (a replay must not count)", before, afterFirst, s.fts.writes.Load())
	}

	// Startup check: a store opened with a short delay runs once with no writes.
	// The first store's goroutines read the package-level tunables and hooks, so
	// it is closed (its runs waited for) before they are replaced.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	var startupRuns atomic.Int32
	ftsStartupDelay = 20 * time.Millisecond
	ftsRunHook = func(started bool) {
		if started {
			startupRuns.Add(1)
		}
	}
	newCompactStore(t, FTSCompactAuto)
	eventually(t, "the startup check", func() bool { return startupRuns.Load() == 1 })
}

func TestFTSCompactOffNeverStartsAndModeParsing(t *testing.T) {
	var runs atomic.Int32
	ftsTestTunables(t, func() {
		ftsWritesTrigger = 1
		ftsStartupDelay = time.Millisecond
		ftsRunHook = func(started bool) {
			if started {
				runs.Add(1)
			}
		}
	})
	s := newCompactStore(t, FTSCompactOff)
	if s.fts == nil || s.fts.auto || s.fts.timer != nil {
		t.Fatal("off mode must have an inert compactor: no scheduling and no timer")
	}
	saveN(t, s, 0, 50)
	time.Sleep(30 * time.Millisecond)
	if runs.Load() != 0 {
		t.Fatalf("off mode ran %d times", runs.Load())
	}
	for in, want := range map[string]FTSCompactMode{"": FTSCompactAuto, "auto": FTSCompactAuto, "AUTO": FTSCompactAuto, "bogus": FTSCompactAuto,
		"off": FTSCompactOff, "OFF": FTSCompactOff, "0": FTSCompactOff, "false": FTSCompactOff} {
		if got := ParseFTSCompactMode(in); got != want {
			t.Errorf("ParseFTSCompactMode(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAFailingRunIsLoggedOnceAndNotRearmed(t *testing.T) {
	var runs, logs atomic.Int32
	ftsTestTunables(t, func() {
		ftsWritesTrigger = 1 << 40
		ftsRetryDelay = 5 * time.Millisecond
		ftsRunHook = func(started bool) {
			if started {
				runs.Add(1)
			}
		}
	})
	prevLog := ftsLogf
	ftsLogf = func(string, ...any) { logs.Add(1) }
	t.Cleanup(func() { ftsLogf = prevLog })
	s := newCompactStore(t, FTSCompactAuto)
	orig := openDB
	openDB = func(string, *databaseGeneration) (*sql.DB, error) { return nil, errors.New("disk on fire") }
	t.Cleanup(func() { openDB = orig })
	s.fts.kick()
	eventually(t, "the failing run", func() bool { return logs.Load() == 1 })
	time.Sleep(100 * time.Millisecond) // many retry delays
	if runs.Load() != 1 || logs.Load() != 1 {
		t.Fatalf("a failed run was retried by itself: %d runs, %d log lines", runs.Load(), logs.Load())
	}
}
