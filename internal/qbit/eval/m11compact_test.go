//go:build eval

package eval

import (
	"context"
	"fmt"
	"os"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/qbitdevz/qbit-jay/internal/store"
)

// FTS5 compaction measurements (M11, T3). TestM11CompactPersist: what the
// compaction costs and whether the gain survives continued writes.
// TestM11CompactInterfere: what saves and searches pay while it runs.
// QBIT_JAY_M11_COMPACT=1 makes TestM11Measure (and every m11Copy user) compact
// the copy first, which is the state a long-running process reaches.

func init() {
	m11CompactHook = func(t *testing.T, dir string) {
		// The compaction pass must not start the semantic worker (M4 T6).
		if prev, ok := os.LookupEnv("QBIT_JAY_SEMANTIC"); ok {
			_ = os.Unsetenv("QBIT_JAY_SEMANTIC")
			defer func() { _ = os.Setenv("QBIT_JAY_SEMANTIC", prev) }()
		}
		l, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		m11LastCompaction = compactToCompletion(t, l.Store)
		if _, err := l.RawDB().Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
			t.Fatal(err)
		}
		if err := l.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

// compactToCompletion calls CompactFTS until a run has nothing left to do.
func compactToCompletion(t testing.TB, s *store.Store) compactStats {
	t.Helper()
	var cs compactStats
	start := time.Now()
	for {
		res, err := s.CompactFTS(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if cs.Runs == 0 {
			cs.SegmentsBefore = res.SegmentsBefore
		}
		cs.Runs++
		cs.Steps += res.Steps
		cs.SegmentsAfter = res.SegmentsAfter
		if res.Skipped == "contention" {
			time.Sleep(100 * time.Millisecond)
			continue
		}
		if !res.Truncated {
			break
		}
	}
	cs.ElapsedMs = float64(time.Since(start).Microseconds()) / 1000
	return cs
}

type latency struct{ d []time.Duration }

func (l *latency) add(d time.Duration) { l.d = append(l.d, d) }

func (l *latency) summary() string {
	if len(l.d) == 0 {
		return "n=0"
	}
	s := append([]time.Duration(nil), l.d...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	return fmt.Sprintf("n=%d p50 %.1f p95 %.1f max %.1f ms", len(s), percentile(s, 0.5), percentile(s, 0.95), float64(s[len(s)-1].Microseconds())/1000)
}

func measureSearches(t *testing.T, l *Loaded, c *Corpus, h *m11Handler, n int) (storeLat, mcpLat latency) {
	t.Helper()
	qs := SearchWorkload(c, n+20)
	for i, q := range qs {
		t0 := time.Now()
		if _, err := l.Store.SearchPreviewsContext(context.Background(), q.Query, searchOpts(q)); err != nil {
			t.Fatal(err)
		}
		d := time.Since(t0)
		args := map[string]any{"query": q.Query, "project": q.Project}
		if q.Mode == "any" {
			args["match_mode"] = "any"
		}
		t1 := time.Now()
		if _, err := h.call(m11Request(i, "mem_search", args)); err != nil {
			t.Fatal(err)
		}
		d2 := time.Since(t1)
		if i >= 20 {
			storeLat.add(d)
			mcpLat.add(d2)
		}
	}
	return
}

func fileMiB(t *testing.T, l *Loaded) float64 {
	t.Helper()
	if _, err := l.RawDB().Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatal(err)
	}
	return float64(l.DBBytes()) / (1 << 20)
}

func TestM11CompactPersist(t *testing.T) {
	root := m11DB(t)
	if os.Getenv("QBIT_JAY_M11_COMPACT") != "" {
		t.Skip("QBIT_JAY_M11_COMPACT is set: this test compacts by itself")
	}
	for _, size := range sizesFromEnv(t) {
		l, c, _, _ := m11Copy(t, root, size)
		h := newM11Handler(l.Store)
		ctx := context.Background()
		for _, p := range projects { // the store-level saves need their sessions
			_ = l.Store.CreateSession("flat-"+p.name, p.name, "/synthetic/"+p.name)
		}
		report := func(stage string) {
			seg, err := l.Store.FTSSegments(ctx)
			if err != nil {
				t.Fatal(err)
			}
			s, m := measureSearches(t, l, c, h, 300)
			fmt.Printf("n=%d %-34s segments %3d  db %7.2f MiB  store search %s | MCP search %s\n", size, stage, seg, fileMiB(t, l), s.summary(), m.summary())
		}
		report("fresh (no compaction)")
		cs := compactToCompletion(t, l.Store)
		fmt.Printf("n=%d compaction 1: %d -> %d segments, %d steps in %d runs, %.0f ms\n", size, cs.SegmentsBefore, cs.SegmentsAfter, cs.Steps, cs.Runs, cs.ElapsedMs)
		report("after compaction")
		// 1,000 more saves, one at a time through the store, as a session would.
		extra := ExtraSaves(c.Seed, len(c.Memories), 1000+1500)[1500:]
		var saves latency
		for i, m := range extra {
			t0 := time.Now()
			if _, err := l.Store.AddObservation(obsParams(m, "flat-"+m.Project, m.Content)); err != nil {
				t.Fatalf("save %d: %v", i, err)
			}
			saves.add(time.Since(t0))
			if i == 499 {
				report("after compaction + 500 saves")
			}
		}
		fmt.Printf("n=%d the 1,000 saves: store %s\n", size, saves.summary())
		report("after compaction + 1000 saves")
		cs = compactToCompletion(t, l.Store)
		fmt.Printf("n=%d compaction 2 (after 1000 saves): %d -> %d segments, %d steps in %d runs, %.0f ms\n", size, cs.SegmentsBefore, cs.SegmentsAfter, cs.Steps, cs.Runs, cs.ElapsedMs)
		report("after the second compaction")
	}
}

func TestM11CompactInterfere(t *testing.T) {
	root := m11DB(t)
	if os.Getenv("QBIT_JAY_M11_COMPACT") != "" {
		t.Skip("QBIT_JAY_M11_COMPACT is set")
	}
	for _, size := range sizesFromEnv(t) {
		l, c, _, _ := m11Copy(t, root, size)
		h := newM11Handler(l.Store)
		qs := SearchWorkload(c, 3000)
		extra := ExtraSaves(c.Seed, len(c.Memories), 6000)
		next := 0
		type phase struct{ saves, searches latency }
		round := func(i int, ph *phase) {
			m := extra[next]
			next++
			args := map[string]any{"title": m.Title, "content": m.Content, "type": m.Type, "scope": "project", "project": m.Project}
			if m.TopicKey != "" {
				args["topic_key"] = m.TopicKey
			}
			t0 := time.Now()
			if _, err := h.call(m11Request(i, "mem_save", args)); err != nil {
				t.Errorf("save during the phase: %v", err)
				return
			}
			ph.saves.add(time.Since(t0))
			q := qs[i%len(qs)]
			sargs := map[string]any{"query": q.Query, "project": q.Project}
			if q.Mode == "any" {
				sargs["match_mode"] = "any"
			}
			t1 := time.Now()
			if _, err := h.call(m11Request(i, "mem_search", sargs)); err != nil {
				t.Errorf("search during the phase: %v", err)
				return
			}
			ph.searches.add(time.Since(t1))
		}
		var before, during, after phase
		for i := 0; i < 150; i++ {
			round(i, &before)
		}
		var wg sync.WaitGroup
		var cs compactStats
		done := make(chan struct{})
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer close(done)
			cs = compactToCompletion(t, l.Store)
		}()
	loop:
		for i := 0; ; i++ {
			select {
			case <-done:
				break loop
			default:
				round(1000+i, &during)
			}
		}
		wg.Wait()
		for i := 0; i < 150; i++ {
			round(2000+i, &after)
		}
		fmt.Printf("\nn=%d interference (MCP, saves and searches back to back, one client)\n", size)
		fmt.Printf("  compaction: %d -> %d segments, %d steps, %.0f ms\n", cs.SegmentsBefore, cs.SegmentsAfter, cs.Steps, cs.ElapsedMs)
		for _, r := range []struct {
			n string
			p *phase
		}{{"before (fresh, no compaction)", &before}, {"during compaction", &during}, {"after compaction", &after}} {
			fmt.Printf("  %-30s mem_save %s | mem_search %s\n", r.n, r.p.saves.summary(), r.p.searches.summary())
		}
	}
}
