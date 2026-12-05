//go:build eval

package eval

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestM11Measure runs the six operations on a fresh copy of each built size and
// writes the result as JSON (one file per size: QBIT_JAY_M11_OUT with the size
// before the extension).
func TestM11Measure(t *testing.T) {
	root := m11DB(t)
	label := os.Getenv("QBIT_JAY_EVAL_LABEL")
	if label == "" {
		label = "unlabelled"
	}
	round, _ := strconv.Atoi(os.Getenv("QBIT_JAY_M11_ROUND"))
	for _, size := range sizesFromEnv(t) {
		l, c, openMs, prepMs := m11Copy(t, root, size)
		waitMs := float64(m4WaitSemantic(t, l).Microseconds()) / 1000
		res := M11Result{Label: label, Commit: os.Getenv("QBIT_JAY_EVAL_COMMIT"), Size: size, Round: round, OpenMs: openMs,
			DBBytes: l.DBBytes(), Counters: map[string]float64{"prepare_ms": prepMs}}
		if cs := m11LastCompaction; cs.Steps > 0 {
			res.Counters["compact_ms"] = cs.ElapsedMs
			res.Counters["segments_before"] = float64(cs.SegmentsBefore)
			res.Counters["segments_after"] = float64(cs.SegmentsAfter)
			res.Counters["compact_steps"] = float64(cs.Steps)
		}
		m11LastCompaction = compactStats{}
		if m4SemanticOn() {
			res.Counters["semantic_ready_ms"] = waitMs
		}
		ops, err := RunM11(l, c, m11SizesFromEnv(t), profiler(t, os.Getenv("QBIT_JAY_M11_PROF"), fmt.Sprintf("%s-n%d", label, size)))
		res.Ops = ops
		res.Counters["rss_kb"], res.Counters["hwm_kb"] = m4ProcMem()
		printOps(t, label, size, ops)
		// The result is written even when a call failed (it carries the error
		// counts), and a failed size does not skip the next ones; the test
		// still fails.
		if out := os.Getenv("QBIT_JAY_M11_OUT"); out != "" {
			if werr := writeM11Result(out, res); werr != nil {
				t.Errorf("n=%d: %v", size, werr)
			}
		}
		if err != nil {
			t.Errorf("n=%d: %v", size, err)
		}
	}
}

// writeM11Result writes res to the file named by out, with the size before the
// extension.
func writeM11Result(out string, res M11Result) error {
	ext := filepath.Ext(out)
	path := strings.TrimSuffix(out, ext) + fmt.Sprintf("-n%d", res.Size) + ext
	data, err := json.MarshalIndent(res, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

// explain returns EXPLAIN QUERY PLAN of a traced statement, with the arguments
// of its first call.
func explain(db *sql.DB, s TracedStat) string {
	head := strings.ToUpper(strings.TrimSpace(s.SQL))
	if !strings.HasPrefix(head, "SELECT") && !strings.HasPrefix(head, "WITH") &&
		!strings.HasPrefix(head, "INSERT") && !strings.HasPrefix(head, "UPDATE") {
		return ""
	}
	rows, err := db.Query("EXPLAIN QUERY PLAN "+s.SQL, s.Sample...)
	if err != nil {
		return "    (explain failed: " + err.Error() + ")\n"
	}
	defer func() { _ = rows.Close() }()
	var b strings.Builder
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			return b.String() + "    (scan failed: " + err.Error() + ")\n"
		}
		fmt.Fprintf(&b, "    %s\n", detail)
	}
	return b.String()
}

func short(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// TestM11Trace prints, per operation, the SQL statements by time (needs the
// scratch tracing shim: -tags 'eval m11trace') and their query plans, on the
// database as it is (no planner statistics) and after ANALYZE.
func TestM11Trace(t *testing.T) {
	if !traceAvailable {
		t.Skip("build with -tags 'eval m11trace' (scripts/qbit/m11-profile.sh adds the shim)")
	}
	root := m11DB(t)
	sz := M11Sizes{Searches: 100, Contexts: 60, Saves: 60, Warmup: 10}
	for _, size := range sizesFromEnv(t) {
		l, c, _, _ := m11Copy(t, root, size)
		snaps := map[M11Op][]TracedStat{}
		_, err := RunM11(l, c, sz, func(op M11Op, start bool) {
			if start {
				traceReset()
			} else {
				snaps[op] = traceSnapshot()
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		calls := map[M11Op]int{OpStoreSearch: sz.Searches, OpMCPSearch: sz.Searches, OpStoreContext: sz.Contexts, OpMCPContext: sz.Contexts, OpStoreSave: sz.Saves, OpMCPSave: sz.Saves}
		fmt.Printf("\n=== SQL statements by time, n=%d (per operation call; plans without planner statistics) ===\n", size)
		for _, op := range M11Ops {
			fmt.Printf("\n--- %s (%d timed calls) ---\n", op, calls[op])
			var total float64
			for _, s := range snaps[op] {
				total += s.TotalMs
			}
			fmt.Printf("sum of statements: %.3f ms per call\n", total/float64(calls[op]))
			for i, s := range snaps[op] {
				if i >= 8 {
					break
				}
				fmt.Printf("%7.3f ms/call  %6.1f stmts/call  %8.1f rows/call  %s\n", s.TotalMs/float64(calls[op]), float64(s.Calls)/float64(calls[op]), float64(s.Rows)/float64(calls[op]), short(s.SQL, 260))
				if i < 6 && (op == OpMCPSearch || op == OpMCPContext || op == OpMCPSave) {
					fmt.Print(explain(l.RawDB(), s))
				}
			}
		}
		if _, err := l.RawDB().Exec("ANALYZE"); err != nil {
			t.Fatal(err)
		}
		fmt.Printf("\n=== query plans after ANALYZE, n=%d ===\n", size)
		for _, op := range []M11Op{OpMCPSearch, OpMCPContext, OpMCPSave} {
			fmt.Printf("\n--- %s ---\n", op)
			for i, s := range snaps[op] {
				if i >= 6 {
					break
				}
				fmt.Printf("  %s\n%s", short(s.SQL, 120), explain(l.RawDB(), s))
			}
		}
	}
}

// TestM11Open times store.New (what every MCP server and CLI command pays at
// startup) against a copy of each built size, and, with the tracing shim,
// prints the SQL statements it runs by time. QBIT_JAY_M11_PROF also writes a
// CPU profile of the opens.
func TestM11Open(t *testing.T) {
	root := m11DB(t)
	const opens = 15
	for _, size := range sizesFromEnv(t) {
		l, _, _, _ := m11Copy(t, root, size)
		dir := l.Dir
		if err := l.Close(); err != nil {
			t.Fatal(err)
		}
		stop := func() {}
		if prof := os.Getenv("QBIT_JAY_M11_PROF"); prof != "" {
			stop = startCPUProfile(t, filepath.Join(prof, fmt.Sprintf("%s-n%d-open.cpu.pb.gz", os.Getenv("QBIT_JAY_EVAL_LABEL"), size)))
		}
		traceReset()
		var ds []time.Duration
		for i := 0; i < opens; i++ {
			start := time.Now()
			o, err := Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			ds = append(ds, time.Since(start))
			if err := o.Close(); err != nil {
				t.Fatal(err)
			}
		}
		stop()
		fmt.Printf("\nn=%d store.New + patch connection: p50 %.1f ms, p95 %.1f ms (%d opens)\n", size, percentile(ds, 0.5), percentile(ds, 0.95), opens)
		for i, s := range traceSnapshot() {
			if i >= 8 {
				break
			}
			fmt.Printf("%7.3f ms/open  %5.1f stmts/open  %s\n", s.TotalMs/opens, float64(s.Calls)/opens, short(s.SQL, 200))
		}
	}
}
