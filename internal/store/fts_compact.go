package store

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	sqlite "modernc.org/sqlite"
)

// FTS5 compaction (qbit-jay M11).
//
// A database written one save at a time carries many small FTS5 segments, and
// every mem_search (and the candidate search inside every mem_save) merges all
// of them at query time. Merging them is the single largest speed-up measured
// (docs/qbit/BASELINE.md, "M11 FTS compaction"), but FTS5's own 'optimize' is
// one write transaction: 9 s at 100,000 memories, longer than the 5 s busy
// timeout, so it would fail concurrent saves. Compaction therefore runs as many
// short 'merge' steps, each its own transaction, on its own connection, off the
// request path:
//
//   - single flight: at most one run per store, ever (CompactFTS refuses to
//     start a second one);
//   - bounded: a run stops after ftsMaxRun and resumes later;
//   - polite: each step is followed by a pause as long as the step, so
//     compaction uses at most half of the writer's time, and a step that finds
//     the database busy ends the run (contention: try again later) instead of
//     queueing behind a writer;
//   - cancellable: Close cancels the run in flight, automatic or manual, and waits for it;
//   - triggered by writes (every ftsWritesTrigger observations written: saves,
//     imports and observations that arrive through sync pulls) and once shortly
//     after start, never by a read;
//   - on the file the store opened: the compaction connection uses the exact
//     path the store resolved at open, never one rebuilt from the config.
//
// The result is the same index content in fewer segments: search results and
// ranks are unchanged (rank ties are broken by rowid). The only persistent
// side effect besides the index pages is the FTS5 'usermerge' option (2), which
// the merge command needs to combine pairs; it is stored in observations_fts_config
// and is harmless to other readers of the database.

// FTSCompactMode selects whether the store compacts its FTS5 index by itself.
type FTSCompactMode string

const (
	// FTSCompactOff (the zero value) never starts compaction on its own. The
	// library default is off so that opening a store in a test or a one-shot
	// command never starts background work; qbit-jay's commands select auto
	// (the default) or off through QBIT_JAY_FTS_COMPACT.
	FTSCompactOff FTSCompactMode = ""
	// FTSCompactAuto compacts in the background as described above.
	FTSCompactAuto FTSCompactMode = "auto"
)

// ParseFTSCompactMode maps the value of QBIT_JAY_FTS_COMPACT: "off" (any case)
// disables compaction; "", "auto" and anything else select the default, auto.
func ParseFTSCompactMode(v string) FTSCompactMode {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "off", "0", "false", "no":
		return FTSCompactOff
	}
	return FTSCompactAuto
}

// ErrFTSCompactionRunning is returned by CompactFTS while another run is in
// flight.
var ErrFTSCompactionRunning = errors.New("fts compaction already running")

// FTSCompactResult describes one run.
type FTSCompactResult struct {
	SegmentsBefore int
	SegmentsAfter  int
	Steps          int
	Elapsed        time.Duration
	// Skipped is non-empty when the run did nothing, or stopped early, and
	// says why: "not needed", "contention" or "canceled".
	Skipped string
	// Truncated reports that the run hit its time bound with work left.
	Truncated bool
}

// Tunables. Variables so tests can shrink them; production never changes them.
var (
	ftsWritesTrigger = int64(500)             // saves between compaction checks
	ftsStartupDelay  = 20 * time.Second       // first check after the store opens
	ftsRetryDelay    = 2 * time.Minute        // after a truncated or contended run
	ftsSegmentLimit  = 6                      // compact when there are more segments than this
	ftsStepPages     = 64                     // pages of merge work per step
	ftsMaxRun        = 60 * time.Second       // bound of one run
	ftsMinPause      = 20 * time.Millisecond  // minimum pause between steps
	ftsBusyTimeout   = 100 * time.Millisecond // longer than this waiting for a writer is contention
	ftsStepHook      func(step int)           // test seam, called before each step
	ftsRunHook       func(started bool)       // test seam, called at the start and end of a run
	ftsClock         = time.Now               // test seam
	ftsSleep         = sleepContext           // test seam
	ftsLogf          = log.Printf             // test seam
)

type ftsCompactor struct {
	store   *Store
	auto    bool
	mu      sync.Mutex // guards closed, timer and wg.Add
	closed  bool
	timer   *time.Timer
	wg      sync.WaitGroup
	ctx     context.Context
	cancel  context.CancelFunc
	running atomic.Bool
	writes  atomic.Int64
	last    atomic.Int64 // unix nanoseconds of the end of the last run
}

// startFTSCompaction creates the compactor of the store. It exists in every
// mode so that Close can cancel and wait for a manual CompactFTS run too; only
// auto mode schedules runs (a timer and the write counter).
func (s *Store) startFTSCompaction() {
	c := &ftsCompactor{store: s, auto: s.cfg.FTSCompact == FTSCompactAuto}
	c.ctx, c.cancel = context.WithCancel(context.Background())
	s.fts = c
	if c.auto {
		c.arm(ftsStartupDelay)
	}
}

// stopFTSCompaction cancels the run in flight, waits for it and prevents any
// later one. It is safe to call more than once.
func (s *Store) stopFTSCompaction() {
	c := s.fts
	if c == nil {
		return
	}
	c.mu.Lock()
	c.closed = true
	if c.timer != nil {
		c.timer.Stop()
	}
	c.mu.Unlock()
	c.cancel()
	c.wg.Wait()
}

// noteObservationWrite counts one save.
func (s *Store) noteObservationWrite() { s.noteObservationWrites(1) }

// noteObservationWrites counts n observations written to the database: saves,
// imports and observations that arrive through sync pulls all grow the FTS5
// index the same way. It is called after the write committed and costs one
// atomic add; the run itself starts on its own goroutine.
func (s *Store) noteObservationWrites(n int64) {
	c := s.fts
	if c == nil || !c.auto || n <= 0 {
		return
	}
	if c.writes.Add(n) >= ftsWritesTrigger {
		c.kick()
	}
}

// arm schedules a check after d.
func (c *ftsCompactor) arm(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	if c.timer != nil {
		c.timer.Stop()
	}
	c.timer = time.AfterFunc(d, c.kick)
}

// kick starts a run unless one is in flight or the store is closing.
func (c *ftsCompactor) kick() {
	c.mu.Lock()
	if c.closed || !c.running.CompareAndSwap(false, true) {
		c.mu.Unlock()
		return
	}
	c.wg.Add(1)
	c.mu.Unlock()
	go func() {
		defer c.wg.Done()
		defer c.running.Store(false)
		c.writes.Store(0)
		res, err := c.store.compactFTS(c.ctx)
		c.last.Store(ftsClock().UnixNano())
		switch {
		case err != nil && c.ctx.Err() == nil:
			// Not re-armed: a persistent failure must not log every two
			// minutes. The next batch of writes tries again.
			ftsLogf("[store] fts compaction failed: %v", err)
		case res.Truncated || res.Skipped == "contention":
			c.arm(ftsRetryDelay)
		}
		if res.Steps > 0 {
			note := ""
			if res.Skipped != "" {
				note = ", " + res.Skipped
			}
			ftsLogf("[store] fts compaction: %d -> %d segments in %d steps, %s%s", res.SegmentsBefore, res.SegmentsAfter, res.Steps, res.Elapsed.Round(time.Millisecond), note)
		}
	}()
}

// CompactFTS runs one bounded compaction of the observations FTS5 index now,
// synchronously, whatever the configured mode. It returns
// ErrFTSCompactionRunning when the automatic run (or another call) is in
// flight. Tests and measurements use it; the automatic mode calls the same code.
func (s *Store) CompactFTS(ctx context.Context) (FTSCompactResult, error) {
	c := s.fts
	if c == nil {
		return FTSCompactResult{}, errors.New("fts compaction: store is not open")
	}
	c.mu.Lock()
	if c.closed || !c.running.CompareAndSwap(false, true) {
		c.mu.Unlock()
		return FTSCompactResult{}, ErrFTSCompactionRunning
	}
	c.wg.Add(1)
	c.mu.Unlock()
	defer c.wg.Done()
	defer c.running.Store(false)
	// Close cancels the compactor's context: the manual run ends with it too,
	// so Close never waits for a long run.
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(c.ctx, cancel)
	defer stop()
	return s.compactFTS(runCtx)
}

// FTSSegments returns the number of segments of the observations FTS5 index.
func (s *Store) FTSSegments(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(DISTINCT segid) FROM observations_fts_idx`).Scan(&n)
	return n, err
}

func isBusy(err error) bool {
	var se *sqlite.Error
	if errors.As(err, &se) {
		switch se.Code() & 0xff {
		case 5, 6: // SQLITE_BUSY, SQLITE_LOCKED
			return true
		}
	}
	return false
}

func sleepContext(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// compactFTS is one run; callers hold the single-flight flag.
func (s *Store) compactFTS(ctx context.Context) (res FTSCompactResult, err error) {
	if ftsRunHook != nil {
		ftsRunHook(true)
		defer ftsRunHook(false)
	}
	start := ftsClock()
	defer func() { res.Elapsed = ftsClock().Sub(start) }()
	if err := ctx.Err(); err != nil {
		res.Skipped = "canceled"
		return res, nil
	}
	// Its own connection: the store's pool is a single connection that saves
	// and searches queue on.
	db, err := openDB(s.dbPath, s.generation)
	if err != nil {
		return res, fmt.Errorf("open compaction connection: %w", err)
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()
	conn, err := db.Conn(ctx)
	if err != nil {
		if ctx.Err() != nil {
			res.Skipped = "canceled"
			return res, nil
		}
		return res, err
	}
	defer func() { _ = conn.Close() }()
	if _, err := conn.ExecContext(ctx, fmt.Sprintf("PRAGMA busy_timeout = %d", ftsBusyTimeout.Milliseconds())); err != nil {
		return res, s.compactErr(ctx, &res, err)
	}

	if err := conn.QueryRowContext(ctx, `SELECT COUNT(DISTINCT segid) FROM observations_fts_idx`).Scan(&res.SegmentsBefore); err != nil {
		return res, s.compactErr(ctx, &res, err)
	}
	res.SegmentsAfter = res.SegmentsBefore
	if res.SegmentsBefore <= ftsSegmentLimit {
		res.Skipped = "not needed"
		return res, nil
	}
	// 'merge' combines segments of a level only when the level holds at least
	// usermerge of them (default 4); 2 lets it finish the job.
	if _, err := conn.ExecContext(ctx, `INSERT INTO observations_fts(observations_fts, rank) VALUES('usermerge', 2)`); err != nil {
		return res, s.compactErr(ctx, &res, err)
	}
	deadline := start.Add(ftsMaxRun)
	for {
		if ftsStepHook != nil {
			ftsStepHook(res.Steps)
		}
		if err := ctx.Err(); err != nil {
			res.Skipped = "canceled"
			break
		}
		if !ftsClock().Before(deadline) {
			res.Truncated = true
			break
		}
		stepStart := ftsClock()
		var before, after int64
		if err := conn.QueryRowContext(ctx, `SELECT total_changes()`).Scan(&before); err != nil {
			return res, s.compactErr(ctx, &res, err)
		}
		if _, err := conn.ExecContext(ctx, `INSERT INTO observations_fts(observations_fts, rank) VALUES('merge', ?)`, ftsStepPages); err != nil {
			return res, s.compactErr(ctx, &res, err)
		}
		if err := conn.QueryRowContext(ctx, `SELECT total_changes()`).Scan(&after); err != nil {
			return res, s.compactErr(ctx, &res, err)
		}
		res.Steps++
		if after-before < 2 { // FTS5: fewer than two changes means no work was left
			break
		}
		pause := ftsClock().Sub(stepStart)
		if pause < ftsMinPause {
			pause = ftsMinPause
		}
		if !ftsSleep(ctx, pause) {
			res.Skipped = "canceled"
			break
		}
	}
	// Count again on the same connection; failure to count is not a failed run.
	_ = conn.QueryRowContext(context.WithoutCancel(ctx), `SELECT COUNT(DISTINCT segid) FROM observations_fts_idx`).Scan(&res.SegmentsAfter)
	return res, nil
}

// compactErr turns the two expected endings of a step (cancellation and a busy
// database) into a quiet result and returns any other error.
func (s *Store) compactErr(ctx context.Context, res *FTSCompactResult, err error) error {
	switch {
	case ctx.Err() != nil:
		res.Skipped = "canceled"
		return nil
	case isBusy(err):
		res.Skipped = "contention"
		return nil
	}
	return err
}
