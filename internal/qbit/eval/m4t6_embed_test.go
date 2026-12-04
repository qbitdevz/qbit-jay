//go:build eval

package eval

// M4 T6 (S10): the backfill. TestM4T6Embed gives each built size its vectors
// with the product's own background worker, as `qbit-jay mcp` or `serve` would
// after QBIT_JAY_SEMANTIC=auto is set on an existing database, and records how
// long it took and what the process holds. TestM4T6OneShot times what a
// one-shot `search` pays on its first call.
//
//	QBIT_JAY_M11_DB=<root built by TestM11Build> QBIT_JAY_M4T6_SEM=<output root>
//	QBIT_JAY_SEMANTIC_DIR=<data dir>/semantic QBIT_JAY_EVAL_SIZES=10000
//	go test -count=1 -tags eval -run TestM4T6Embed -v ./internal/qbit/eval/

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/qbitdevz/qbit-jay/internal/qbit/semantic"
	"github.com/qbitdevz/qbit-jay/internal/store"
)

func TestM4T6Embed(t *testing.T) {
	t6Env(t)
	root, out := os.Getenv("QBIT_JAY_M11_DB"), os.Getenv("QBIT_JAY_M4T6_SEM")
	if root == "" || out == "" {
		t.Skip("set QBIT_JAY_M11_DB and QBIT_JAY_M4T6_SEM")
	}
	for _, size := range sizesFromEnv(t) {
		name := fmt.Sprintf("%s%d", m11Prefix(), size)
		src, dst := filepath.Join(root, name), filepath.Join(out, name)
		if _, err := os.Stat(filepath.Join(dst, "DONE")); err == nil {
			t.Logf("n=%d already embedded", size)
			continue
		}
		_ = os.RemoveAll(dst)
		if err := os.MkdirAll(out, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := CopyDir(src, dst); err != nil {
			t.Fatal(err)
		}
		_ = os.Remove(filepath.Join(dst, "DONE"))
		rss0, _ := m4ProcMem()
		_ = os.Setenv("QBIT_JAY_SEMANTIC", "auto")
		start := time.Now()
		l, err := Open(dst)
		if err != nil {
			t.Fatal(err)
		}
		// Progress every 5 s to a side channel: pending rows over time.
		var series [][2]float64
		next := time.Now()
		for {
			p, total, err := t6Pending(l.RawDB())
			if err != nil {
				t.Fatal(err)
			}
			if time.Now().After(next) {
				series = append(series, [2]float64{time.Since(start).Seconds(), float64(total - p)})
				next = time.Now().Add(5 * time.Second)
			}
			if total > 0 && p == 0 {
				break
			}
			if time.Since(start) > 30*time.Minute {
				t.Fatal("backfill did not finish in 30 minutes")
			}
			time.Sleep(100 * time.Millisecond)
		}
		backfill := time.Since(start)
		ready := m4WaitSemantic(t, l)
		rss1, hwm := m4ProcMem()
		var vecs, bytes int64
		if err := l.RawDB().QueryRow(`SELECT COUNT(*), COALESCE(SUM(LENGTH(v.vector)),0) FROM semantic_vectors v JOIN observations o ON o.id = v.observation_id WHERE o.deleted_at IS NULL`).Scan(&vecs, &bytes); err != nil {
			t.Fatal(err)
		}
		_ = os.Unsetenv("QBIT_JAY_SEMANTIC")
		if err := l.Close(); err != nil {
			t.Fatal(err)
		}
		// What a long-running process reaches: merge the FTS5 segments the
		// embedding updates fragmented, as the M11 sections do for every copy.
		if m11CompactHook != nil {
			m11CompactHook(t, dst)
		}
		l2, err := Open(dst)
		if err != nil {
			t.Fatal(err)
		}
		dbBytes := l2.DBBytes()
		_, _ = l2.RawDB().Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
		_ = l2.Close()
		res := map[string]any{
			"size": size, "backfill_s": backfill.Seconds(), "index_ready_extra_s": ready.Seconds(),
			"vectors": vecs, "vector_bytes": bytes, "db_bytes_after": dbBytes,
			"rss_start_kb": rss0, "rss_end_kb": rss1, "rss_peak_kb": hwm, "progress": series,
		}
		raw, _ := json.MarshalIndent(res, "", "  ")
		if err := os.WriteFile(filepath.Join(dst, "DONE"), raw, 0o644); err != nil {
			t.Fatal(err)
		}
		fmt.Printf("n=%d: %d vectors (%d bytes) in %.1f s (model load included); RSS %.0f MB at the end, peak %.0f MB; database %d bytes\n",
			size, vecs, bytes, backfill.Seconds(), rss1/1024, hwm/1024, dbBytes)
	}
}

// TestM4T6OneShot: the first `search` of a one-shot process. It splits the
// time into opening the model, the first search (which loads the model and
// reads the vectors of the scope from the database) and later searches, on a
// copy of the embedded 10,000-memory database, with the worker off as in the
// CLI.
func TestM4T6OneShot(t *testing.T) {
	t6Env(t)
	root := os.Getenv("QBIT_JAY_M4T6_SEM")
	if root == "" {
		t.Skip("set QBIT_JAY_M4T6_SEM")
	}
	dir := os.Getenv("QBIT_JAY_SEMANTIC_DIR")
	// Queries that leave free slots after the lexical search (the model is loaded
	// and the vectors are read only then).
	queries := []string{"cache invalidation bug", "xkqzvw plorbit", "plorbit xkqzvw cache", "zzqx cache bug", "invalidation xkqzvw"}
	const reps = 7
	var openModel, storeOpen, encode []time.Duration
	first := map[string][]time.Duration{}
	later := map[string][]time.Duration{}
	for r := 0; r < reps; r++ {
		start := time.Now()
		m, err := semantic.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		openModel = append(openModel, time.Since(start))
		start = time.Now()
		_ = m.Encode("cache invalidation bug")
		encode = append(encode, time.Since(start))
		_ = m.Close()

		for _, mode := range []string{"off", "scoped", "unscoped"} {
			dst := filepath.Join(t.TempDir(), "db")
			if err := CopyDir(filepath.Join(root, "n10000"), dst); err != nil {
				t.Fatal(err)
			}
			_ = os.Remove(filepath.Join(dst, "DONE"))
			cfg := store.Config{DataDir: dst, MaxObservationLength: 50000, MaxContextResults: 20, MaxSearchResults: 20,
				DedupeWindow: 15 * time.Minute, SearchExpand: store.ParseSearchExpandMode("auto")}
			if mode != "off" {
				cfg.Semantic, cfg.SemanticDir, cfg.SemanticBackground = store.SemanticAuto, dir, false
			}
			start = time.Now()
			s, err := store.New(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "off" {
				storeOpen = append(storeOpen, time.Since(start))
			}
			opts := store.SearchOptions{Limit: 10, MatchMode: "all"}
			if mode == "scoped" {
				opts.Project = projects[0].name
			}
			for i, q := range queries {
				st := time.Now()
				if _, err := s.SearchPreviewsContext(context.Background(), q, opts); err != nil {
					t.Fatal(err)
				}
				d := time.Since(st)
				if i == 0 {
					first[mode] = append(first[mode], d)
				} else {
					later[mode] = append(later[mode], d)
				}
			}
			_ = s.Close()
		}
	}
	ms := func(ds []time.Duration) string {
		return fmt.Sprintf("p50 %.1f ms, min %.1f, max %.1f (n=%d)", percentile(ds, 0.5), percentile(ds, 0), percentile(ds, 1), len(ds))
	}
	fmt.Printf("\nsemantic.Open (the model: tokenizer 18 MB parsed, table indexed): %s\n", ms(openModel))
	fmt.Printf("one query encoded by the loaded model: %s\n", ms(encode))
	fmt.Printf("store.New at 10,000 memories, semantic off: %s\n", ms(storeOpen))
	for _, mode := range []string{"off", "scoped", "unscoped"} {
		fmt.Printf("%-9s first search %s; searches 2-5 %s\n", mode, ms(first[mode]), ms(later[mode]))
	}
}
