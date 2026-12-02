//go:build eval

package eval

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"strconv"
	"strings"
	"testing"
	"time"
)

// M11 (speed) profiling. Environment:
//
//	QBIT_JAY_M11_DB       directory that holds the built databases (n<size>/)
//	QBIT_JAY_M11_OUT      JSON result file of TestM11Measure
//	QBIT_JAY_M11_ROUND    round number recorded in the result
//	QBIT_JAY_M11_ANALYZE  1: run ANALYZE on the copy before the run
//	QBIT_JAY_M11_DDL      extra statements, separated by ";", run on the copy
//	                      (scratch indexes; never a schema change of the product)
//	QBIT_JAY_M11_COMPACT  1: compact the FTS5 index of the copy first (fork only)
//	QBIT_JAY_M11_PROF     directory for CPU and allocation profiles per operation
//	QBIT_JAY_M11_SAMPLES  searches,contexts,saves,warmup (default 500,240,200,30)
//	QBIT_JAY_M11_LOAD     "sessions": build and measure the E1-style database (one
//	                      session per audited session, prompts, revisions; directories
//	                      s<size>) instead of the flat one (n<size>: one session per
//	                      project, so thousands of memories per session)
//	QBIT_JAY_EVAL_SIZES   corpus sizes, as for the other evaluators
//
// The databases are built once per tree by TestM11Build (the E3 loader: load
// through the store, patch the timestamps, drop the planner statistics) and
// every measured run gets its own copy.

// compactStats is what one compaction to completion did.
type compactStats struct {
	SegmentsBefore, SegmentsAfter, Steps int
	ElapsedMs                            float64
	Runs                                 int
}

// m11CompactHook compacts the database copy in dir to completion and records
// its stats in m11LastCompaction. Set by m11compact_test.go, which only the
// fork has (upstream has no compaction).
var (
	m11CompactHook    func(t *testing.T, dir string)
	m11LastCompaction compactStats
)

func init() {
	// Allocation profiles need a finer sampling rate than the default 512 KiB.
	if os.Getenv("QBIT_JAY_M11_PROF") != "" {
		runtime.MemProfileRate = 4096
	}
}

// m11Prefix is the directory prefix of the loader selected by QBIT_JAY_M11_LOAD.
func m11Prefix() string {
	if os.Getenv("QBIT_JAY_M11_LOAD") == "sessions" {
		return "s"
	}
	return "n"
}

func m11DB(tb testing.TB) string {
	tb.Helper()
	d := os.Getenv("QBIT_JAY_M11_DB")
	if d == "" {
		tb.Skip("QBIT_JAY_M11_DB is not set")
	}
	return d
}

func m11SizesFromEnv(tb testing.TB) M11Sizes {
	sz := DefaultM11Sizes
	if v := os.Getenv("QBIT_JAY_M11_SAMPLES"); v != "" {
		var err error
		if sz, err = parseM11Samples(v); err != nil {
			tb.Fatal(err)
		}
	}
	return sz
}

// parseM11Samples reads "searches,contexts,saves,warmup". Every operation needs
// at least one timed sample (a percentile of nothing is meaningless, and the
// profilers start and stop around the first and last timed call); warm-up may
// be zero.
func parseM11Samples(v string) (M11Sizes, error) {
	parts := strings.Split(v, ",")
	if len(parts) != 4 {
		return M11Sizes{}, fmt.Errorf("QBIT_JAY_M11_SAMPLES wants searches,contexts,saves,warmup, got %q", v)
	}
	var n [4]int
	for i, p := range parts {
		x, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil || x < 0 {
			return M11Sizes{}, fmt.Errorf("QBIT_JAY_M11_SAMPLES: bad number %q", p)
		}
		n[i] = x
	}
	for i, name := range []string{"searches", "contexts", "saves"} {
		if n[i] < 1 {
			return M11Sizes{}, fmt.Errorf("QBIT_JAY_M11_SAMPLES: %s must be at least 1, got %d", name, n[i])
		}
	}
	return M11Sizes{Searches: n[0], Contexts: n[1], Saves: n[2], Warmup: n[3]}, nil
}

// TestM11Build loads the flat corpus of each size into <QBIT_JAY_M11_DB>/n<size>
// unless it is already there.
func TestM11Build(t *testing.T) {
	root := m11DB(t)
	for _, size := range sizesFromEnv(t) {
		dir := filepath.Join(root, fmt.Sprintf("%s%d", m11Prefix(), size))
		if _, err := os.Stat(filepath.Join(dir, "DONE")); err == nil {
			t.Logf("n=%d already built", size)
			continue
		}
		_ = os.RemoveAll(dir)
		c := Generate(seedFromEnv(), size)
		l, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		if m11Prefix() == "s" {
			err = l.Replay(c, Plan(c), nil)
		} else {
			err = l.LoadFlat(c)
		}
		if err != nil {
			t.Fatal(err)
		}
		sec := time.Since(start).Seconds()
		if _, err := l.RawDB().Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
			t.Fatal(err)
		}
		bytes := l.DBBytes()
		if err := l.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "DONE"), []byte(fmt.Sprintf("%d memories, %.1f s\n", size, sec)), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("n=%d built in %.1f s, %d bytes", size, sec, bytes)
	}
}

// m11Copy gives the test its own copy of the built database of size, applies
// the optional ANALYZE and DDL to it, and opens a store over it.
func m11Copy(t *testing.T, root string, size int) (l *Loaded, c *Corpus, openMs, prepMs float64) {
	t.Helper()
	src := filepath.Join(root, fmt.Sprintf("%s%d", m11Prefix(), size))
	if _, err := os.Stat(filepath.Join(src, "DONE")); err != nil {
		t.Fatalf("n=%d is not built in %s (run TestM11Build)", size, root)
	}
	dst := filepath.Join(t.TempDir(), "db")
	if err := CopyDir(src, dst); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(dst, "DONE"))
	start := time.Now()
	if os.Getenv("QBIT_JAY_M11_ANALYZE") == "1" || os.Getenv("QBIT_JAY_M11_DDL") != "" {
		db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(dst, dbFile()))+"?_pragma=busy_timeout(60000)")
		if err != nil {
			t.Fatal(err)
		}
		if os.Getenv("QBIT_JAY_M11_ANALYZE") == "1" {
			if _, err := db.Exec("ANALYZE"); err != nil {
				t.Fatal(err)
			}
		}
		for _, stmt := range strings.Split(os.Getenv("QBIT_JAY_M11_DDL"), ";") {
			if strings.TrimSpace(stmt) == "" {
				continue
			}
			if _, err := db.Exec(stmt); err != nil {
				t.Fatalf("QBIT_JAY_M11_DDL %q: %v", stmt, err)
			}
		}
		if _, err := db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
			t.Fatal(err)
		}
		_ = db.Close()
	}
	if os.Getenv("QBIT_JAY_M11_COMPACT") != "" {
		// What a long-running process reaches a while after it starts: the FTS5
		// segments merged by the background compaction. Done on a first open,
		// then the store is reopened so the measured one starts cold, as a
		// fresh process does.
		if m11CompactHook == nil {
			t.Fatal("QBIT_JAY_M11_COMPACT needs the fork's compaction (m11compact_test.go)")
		}
		m11CompactHook(t, dst)
	}
	prepMs = float64(time.Since(start).Microseconds()) / 1000
	start = time.Now()
	l, err := Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	openMs = float64(time.Since(start).Microseconds()) / 1000
	t.Cleanup(func() { _ = l.Close() })
	c = Generate(seedFromEnv(), size)
	return l, c, openMs, prepMs
}

// profiler writes a CPU profile and an allocation profile (before/after, to be
// diffed with `go tool pprof -base`) around each operation.
func profiler(t *testing.T, dir, tag string) func(op M11Op, start bool) {
	if dir == "" {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var cpu *os.File
	writeAllocs := func(path string) {
		runtime.GC()
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := pprof.Lookup("allocs").WriteTo(f, 0); err != nil {
			t.Fatal(err)
		}
		_ = f.Close()
	}
	return func(op M11Op, start bool) {
		name := filepath.Join(dir, tag+"-"+strings.ReplaceAll(string(op), "/", "-"))
		if start {
			writeAllocs(name + ".allocs-base.pb.gz")
			f, err := os.Create(name + ".cpu.pb.gz")
			if err != nil {
				t.Fatal(err)
			}
			cpu = f
			if err := pprof.StartCPUProfile(f); err != nil {
				t.Fatal(err)
			}
			return
		}
		if cpu == nil {
			return // stop without a start: nothing was profiled
		}
		pprof.StopCPUProfile()
		_ = cpu.Close()
		cpu = nil
		writeAllocs(name + ".allocs.pb.gz")
	}
}

func printOps(t *testing.T, label string, size int, ops map[M11Op]OpStats) {
	var b strings.Builder
	fmt.Fprintf(&b, "\n%s n=%d\n%-14s %6s %9s %9s %9s %9s %6s %10s\n", label, size, "op", "n", "p50 ms", "p95 ms", "mean ms", "max ms", "errs", "mean bytes")
	for _, op := range M11Ops {
		s, ok := ops[op]
		if !ok {
			continue
		}
		fmt.Fprintf(&b, "%-14s %6d %9.2f %9.2f %9.2f %9.2f %6d %10.0f\n", op, s.N, s.P50ms, s.P95ms, s.MeanMs, s.MaxMs, s.Errors, s.MeanBytes)
	}
	fmt.Print(b.String())
}

// startCPUProfile starts a CPU profile in path and returns its stop function.
func startCPUProfile(t *testing.T, path string) func() {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := pprof.StartCPUProfile(f); err != nil {
		t.Fatal(err)
	}
	return func() { pprof.StopCPUProfile(); _ = f.Close() }
}

// TestM11Migrate measures what the first open of an existing database pays for
// the M11 context-path indexes (store.New creates the missing ones), against a
// second open that finds them, and the size they add. The database is a copy
// of the built size; nothing else is changed.
func TestM11Migrate(t *testing.T) {
	root := m11DB(t)
	for _, size := range sizesFromEnv(t) {
		src := filepath.Join(root, fmt.Sprintf("%s%d", m11Prefix(), size))
		if _, err := os.Stat(filepath.Join(src, "DONE")); err != nil {
			t.Fatalf("n=%d is not built in %s (run TestM11Build)", size, root)
		}
		dst := filepath.Join(t.TempDir(), "db")
		if err := CopyDir(src, dst); err != nil {
			t.Fatal(err)
		}
		_ = os.Remove(filepath.Join(dst, "DONE"))
		checkpoint := func() int64 {
			db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(dst, "qbit-jay.db")))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = db.Close() }()
			if _, err := db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
				t.Fatal(err)
			}
			fi, err := os.Stat(filepath.Join(dst, "qbit-jay.db"))
			if err != nil {
				t.Fatal(err)
			}
			return fi.Size()
		}
		ctxIndexes := func() []string {
			db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(dst, "qbit-jay.db"))+"?mode=ro")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = db.Close() }()
			rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type = 'index' AND (name LIKE 'idx_obs_ctx_%' OR name LIKE 'idx_prompts_ctx_%') ORDER BY name`)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = rows.Close() }()
			var names []string
			for rows.Next() {
				var n string
				if err := rows.Scan(&n); err != nil {
					t.Fatal(err)
				}
				names = append(names, n)
			}
			return names
		}
		// The measurement needs a database from before M11: drop the indexes if
		// the corpus was built with a binary that already had them.
		if len(ctxIndexes()) > 0 {
			raw, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(dst, "qbit-jay.db")))
			if err != nil {
				t.Fatal(err)
			}
			for _, n := range ctxIndexes() {
				if _, err := raw.Exec("DROP INDEX " + n); err != nil {
					t.Fatal(err)
				}
			}
			// DROP INDEX leaves free pages that the rebuild would reuse.
			if _, err := raw.Exec("VACUUM"); err != nil {
				t.Fatal(err)
			}
			_ = raw.Close()
		}
		if got := ctxIndexes(); len(got) != 0 {
			t.Fatalf("n=%d: the copy still has context indexes before the first open: %v", size, got)
		}
		before := checkpoint()
		var firstMs, secondMs []float64
		timeOpen := func() float64 {
			start := time.Now()
			l, err := Open(dst)
			if err != nil {
				t.Fatal(err)
			}
			ms := float64(time.Since(start).Microseconds()) / 1000
			if err := l.Close(); err != nil {
				t.Fatal(err)
			}
			return ms
		}
		firstMs = append(firstMs, timeOpen())
		for i := 0; i < 5; i++ {
			secondMs = append(secondMs, timeOpen())
		}
		after := checkpoint()
		// What the first open is for: the four indexes exist now, the database
		// grew, and the later opens neither added nor removed anything.
		if got := ctxIndexes(); len(got) != 4 {
			t.Fatalf("n=%d: after the first open the context indexes are %v, want the 4 of M11", size, got)
		}
		if after <= before {
			t.Fatalf("n=%d: the database did not grow with the indexes (%d -> %d bytes)", size, before, after)
		}
		if again := checkpoint(); again != after {
			t.Fatalf("n=%d: a later open changed the database size (%d -> %d bytes)", size, after, again)
		}
		db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(dst, "qbit-jay.db"))+"?mode=ro")
		if err != nil {
			t.Fatal(err)
		}
		rows, err := db.Query(`SELECT name, SUM(pgsize) FROM dbstat WHERE name LIKE 'idx_obs_ctx_%' OR name LIKE 'idx_prompts_ctx_%' GROUP BY name ORDER BY name`)
		var per []string
		if err == nil {
			for rows.Next() {
				var n string
				var b int64
				if rows.Scan(&n, &b) == nil {
					per = append(per, fmt.Sprintf("%s %.2f MiB", n, float64(b)/(1<<20)))
				}
			}
			_ = rows.Close()
		}
		_ = db.Close()
		fmt.Printf("\nM11 migrate n=%d (%s): first open %.0f ms (creates the indexes), later opens p50 %.1f ms; database %.2f MiB -> %.2f MiB (+%.2f MiB, +%.1f %%); %s\n",
			size, m11Prefix(), firstMs[0], percentile(durations(secondMs), 0.5), float64(before)/(1<<20), float64(after)/(1<<20),
			float64(after-before)/(1<<20), 100*float64(after-before)/float64(before), strings.Join(per, ", "))
	}
}

func durations(ms []float64) []time.Duration {
	out := make([]time.Duration, len(ms))
	for i, m := range ms {
		out[i] = time.Duration(m * float64(time.Millisecond))
	}
	return out
}
