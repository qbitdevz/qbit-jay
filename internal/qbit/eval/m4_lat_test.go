//go:build eval

package eval

// M4 spike, latency: what the embedding stage adds to mem_search at 10,000
// memories (store level, the M11 workload and the E2 workload), the cost of
// embedding one query and one memory, and a brute-force scan over 10,000 and
// 100,000 vectors. Research only.
//
//	QBIT_JAY_M4_MODEL=<dir> QBIT_JAY_M4_LAT=1 go test -tags eval -run TestM4Latency -v ./internal/qbit/eval/
//	QBIT_JAY_M4_MODEL=<dir> go test -tags eval -run TestM4Speed -v ./internal/qbit/eval/

import (
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"runtime"
	"sort"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/qbitdevz/qbit-jay/internal/store"
)

// m4StoreN is the store search with a given limit (the fused variant needs the
// top 20, the cap of MaxSearchResults).
func m4StoreN(ctx context.Context, l *Loaded, query, project, mode string, n int) ([]int64, error) {
	res, err := l.Store.SearchPreviewsContext(ctx, query, store.SearchOptions{Project: project, Limit: n, MatchMode: mode})
	if err != nil {
		return nil, err
	}
	ids := make([]int64, len(res))
	for i, r := range res {
		ids[i] = r.ID
	}
	return ids, nil
}

func m4RSS() float64 {
	b, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0
	}
	var kb float64
	for _, line := range splitLines(string(b)) {
		var v float64
		if n, _ := fmt.Sscanf(line, "VmRSS: %f kB", &v); n == 1 {
			kb = v
		}
	}
	return kb / 1024
}

func splitLines(s string) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

func TestM4Latency(t *testing.T) {
	if os.Getenv("QBIT_JAY_M4_LAT") == "" {
		t.Skip("set QBIT_JAY_M4_LAT=1 (loads and compacts 10,000 memories)")
	}
	m4Env(t)
	rounds := 6
	if v, err := strconv.Atoi(os.Getenv("QBIT_JAY_M4_LAT_ROUNDS")); err == nil {
		rounds = v
	}
	storage := StaticStorage(os.Getenv("QBIT_JAY_M4_STORAGE"))
	if storage == "" {
		storage = "f32"
	}
	model := m4LoadModel(t, storage)
	defer func() { _ = model.Close() }()
	e := flat(t, 10000)
	if cs := compactToCompletion(t, e.l.Store); cs.Steps > 0 {
		t.Logf("compacted: %d runs, %d steps, segments %d -> %d", cs.Runs, cs.Steps, cs.SegmentsBefore, cs.SegmentsAfter)
	}
	emb, took := m4Embed(t, model, e.c, string(storage))
	fmt.Printf("\nmodel %s (%s), 10,000 memories embedded in %v (16 workers); RSS %.0f MiB\n", model.Name, storage, took, m4RSS())
	byID := map[int64]int{}
	for i, id := range e.l.IDs {
		byID[id] = i
	}
	f, err := LoadFixture(e.c)
	if err != nil {
		t.Fatal(err)
	}
	byKey := map[string]Memory{}
	for _, m := range e.c.Memories {
		byKey[m.Key] = m
	}
	const rrfK, rrfW = 10.0, 0.5 // the constants chosen on E2 (TestM4Quality)
	fused := func(ctx context.Context, l *Loaded, query, project, mode string) ([]int64, error) {
		lex, err := m4StoreN(ctx, l, query, project, mode, 20)
		if err != nil {
			return nil, err
		}
		idx, _ := emb.top(emb.enc(query), project, 20)
		lexIdx := make([]int, len(lex))
		for i, id := range lex {
			lexIdx[i] = byID[id]
		}
		out := m4RRF(rrfK, [][]int{lexIdx, idx}, []float64{1, rrfW})
		ids := make([]int64, len(out))
		for i, x := range out {
			ids[i] = l.IDs[x]
		}
		return ids, nil
	}
	embStage := func(ctx context.Context, l *Loaded, query, project, mode string) ([]int64, error) {
		idx, _ := emb.top(emb.enc(query), project, 20)
		ids := make([]int64, len(idx))
		for i, x := range idx {
			ids[i] = l.IDs[x]
		}
		return ids, nil
	}
	encOnly := func(ctx context.Context, l *Loaded, query, project, mode string) ([]int64, error) {
		_ = emb.enc(query)
		return nil, nil
	}
	vs := []Variant{
		{Name: "product (store call, limit 10)", Search: StoreSearch},
		{Name: "product, store call at limit 20 (what the fusion needs)", Search: func(ctx context.Context, l *Loaded, q, p, m string) ([]int64, error) {
			return m4StoreN(ctx, l, q, p, m, 20)
		}},
		{Name: "embedding stage alone (encode + scan the project)", Search: embStage},
		{Name: "  of which encoding the query", Search: encOnly},
		{Name: "product + embeddings, RRF (limit 20 + stage + fuse)", Search: fused},
	}
	w1 := SearchWorkload(e.c, 300)
	build := func(name string) []timedItem {
		var items []timedItem
		switch name {
		case "m11":
			for _, s := range w1 {
				items = append(items, timedItem{s.Query, s.Project, s.Mode})
			}
		case "e2":
			for _, q := range f.Queries {
				items = append(items, timedItem{q.Query, byKey[q.Mem].Project, "all"})
			}
		}
		return items
	}
	for _, wl := range []string{"m11", "e2"} {
		fmt.Printf("\n### mem_search latency, 10,000 memories (compacted), workload %s, %d interleaved rounds after a warm-up, ms\n\n", wl, rounds)
		fmt.Println("| variant | p50 | p95 | p95 per round | p99 |")
		fmt.Println("| --- | --- | --- | --- | --- |")
		durs := make([][]time.Duration, len(vs))
		per := make([][]float64, len(vs))
		items := build(wl)
		for r := -1; r < rounds; r++ {
			for i, v := range vs {
				var rd []time.Duration
				for _, it := range items {
					start := time.Now()
					if _, err := v.Search(context.Background(), e.l, it.query, it.project, it.mode); err != nil {
						t.Fatal(err)
					}
					rd = append(rd, time.Since(start))
				}
				if r >= 0 {
					durs[i] = append(durs[i], rd...)
					per[i] = append(per[i], percentile(rd, 0.95))
				}
			}
		}
		for i, v := range vs {
			fmt.Printf("| %s | %.3f | %.2f | %s | %.2f |\n", v.Name, percentile(durs[i], 0.50), percentile(durs[i], 0.95), fmtFloats(per[i]), percentile(durs[i], 0.99))
		}
	}
	fmt.Printf("\nRSS at the end: %.0f MiB\n", m4RSS())
}

// m4ScanInt8 is a brute-force scan over int8 vectors with one scale per vector.
type m4Int8Index struct {
	dim   int
	data  []int8
	scale []float32
}

func (x *m4Int8Index) top(q []float32, n int) ([]int, []float32) {
	qs := make([]int8, len(q))
	var mx float32
	for _, v := range q {
		if a := float32(math.Abs(float64(v))); a > mx {
			mx = a
		}
	}
	qscale := mx / 127
	for i, v := range q {
		qs[i] = int8(math.Round(float64(v / qscale)))
	}
	idx := make([]int, 0, n+1)
	sim := make([]float32, 0, n+1)
	rows := len(x.scale)
	for r := 0; r < rows; r++ {
		row := x.data[r*x.dim : (r+1)*x.dim]
		var acc int32
		for i := 0; i < x.dim; i++ {
			acc += int32(row[i]) * int32(qs[i])
		}
		s := float32(acc) * x.scale[r] * qscale
		if len(idx) == n && s <= sim[n-1] {
			continue
		}
		p := len(idx)
		if p < n {
			idx, sim = append(idx, 0), append(sim, 0)
		} else {
			p = n - 1
		}
		for p > 0 && sim[p-1] < s {
			idx[p], sim[p] = idx[p-1], sim[p-1]
			p--
		}
		idx[p], sim[p] = r, s
	}
	return idx, sim
}

func m4TopF32(vecs [][]float32, q []float32, n int) {
	idx := make([]int, 0, n+1)
	sim := make([]float32, 0, n+1)
	for i, v := range vecs {
		s := Dot(q, v)
		if len(idx) == n && s <= sim[n-1] {
			continue
		}
		p := len(idx)
		if p < n {
			idx, sim = append(idx, 0), append(sim, 0)
		} else {
			p = n - 1
		}
		for p > 0 && sim[p-1] < s {
			idx[p], sim[p] = idx[p-1], sim[p-1]
			p--
		}
		idx[p], sim[p] = i, s
	}
}

func m4Median(f func(), runs int) time.Duration {
	ds := make([]time.Duration, runs)
	for i := range ds {
		s := time.Now()
		f()
		ds[i] = time.Since(s)
	}
	sort.Slice(ds, func(a, b int) bool { return ds[a] < ds[b] })
	return ds[runs/2]
}

// TestM4Speed: embedding time per memory and per query for each storage mode of
// the table, load time and resident memory, and the brute-force scan over 10k
// and 100k vectors (f32 and int8, one thread and all threads).
func TestM4Speed(t *testing.T) {
	m4Env(t)
	dir := os.Getenv("QBIT_JAY_M4_MODEL")
	if dir == "" {
		t.Skip("set QBIT_JAY_M4_MODEL=<model dir>")
	}
	c := Generate(DefaultSeed, 10000)
	texts := make([]string, 0, 2000)
	for i := 0; i < len(c.Memories) && len(texts) < 2000; i += 5 {
		texts = append(texts, m4Text(c.Memories[i]))
	}
	_, sets := m4Sets(t)
	var queries []string
	for _, s := range sets {
		for _, q := range s.f.Queries {
			queries = append(queries, q.Query)
		}
	}
	var chars, toks int
	fmt.Println("\n### embedding speed, this machine, per text (single thread unless noted)")
	fmt.Println("\n| table storage | load | RSS after load | per memory (2,000, mean) | per query (700, mean) | per memory, 16 threads |\n| --- | --- | --- | --- | --- | --- |")
	storages := []StaticStorage{"f32", "int8", "disk"}
	if only := os.Getenv("QBIT_JAY_M4_ONLY"); only != "" {
		storages = []StaticStorage{StaticStorage(only)} // one process per mode: RSS is not comparable otherwise
	}
	for _, st := range storages {
		runtime.GC()
		rss0 := m4RSS()
		s0 := time.Now()
		m, err := LoadStatic(dir, st)
		if err != nil {
			t.Fatal(err)
		}
		load := time.Since(s0)
		rss1 := m4RSS()
		for _, tx := range texts[:50] { // warm the page cache for disk
			m.Encode(tx)
		}
		chars, toks = 0, 0
		s1 := time.Now()
		for _, tx := range texts {
			m.Encode(tx)
		}
		perMem := time.Since(s1) / time.Duration(len(texts))
		s1t := time.Now()
		for _, tx := range texts {
			m.Tokens(tx)
		}
		tokOnly := time.Since(s1t) / time.Duration(len(texts))
		for _, tx := range texts {
			chars += len(tx)
			toks += len(m.Tokens(tx))
		}
		s2 := time.Now()
		for _, q := range queries {
			m.Encode(q)
		}
		perQ := time.Since(s2) / time.Duration(len(queries))
		s3 := time.Now()
		var wg sync.WaitGroup
		ch := make(chan string, 64)
		for w := 0; w < 16; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for tx := range ch {
					m.Encode(tx)
				}
			}()
		}
		for _, tx := range texts {
			ch <- tx
		}
		close(ch)
		wg.Wait()
		par := time.Since(s3) / time.Duration(len(texts))
		fmt.Printf("| %s | %v | %+.0f MiB (RSS %.0f) | %v (tokenizing alone %v) | %v | %v |\n", st, load.Round(time.Millisecond), rss1-rss0, rss1, perMem, tokOnly, perQ, par)
		_ = m.Close()
	}
	fmt.Printf("\nthe 2,000 memories average %d characters and %d tokens\n", chars/len(texts), toks/len(texts))

	fmt.Println("\n### brute-force top-10 scan, one query, this machine")
	fmt.Println("\n| vectors | dim | format | one thread | 16 threads (chunks) | memory |\n| --- | --- | --- | --- | --- | --- |")
	r := rand.New(rand.NewPCG(1, 2))
	for _, dim := range []int{256, 384} {
		for _, n := range []int{10000, 100000} {
			vecs := make([][]float32, n)
			flatv := make([]float32, n*dim)
			for i := range vecs {
				v := flatv[i*dim : (i+1)*dim]
				var nn float64
				for j := range v {
					v[j] = float32(r.NormFloat64())
					nn += float64(v[j]) * float64(v[j])
				}
				inv := float32(1 / math.Sqrt(nn))
				for j := range v {
					v[j] *= inv
				}
				vecs[i] = v
			}
			q := vecs[7]
			one := m4Median(func() { m4TopF32(vecs, q, 10) }, 15)
			par := m4Median(func() {
				var wg sync.WaitGroup
				chunk := (n + 15) / 16
				for w := 0; w < 16; w++ {
					lo, hi := w*chunk, min((w+1)*chunk, n)
					wg.Add(1)
					go func() { defer wg.Done(); m4TopF32(vecs[lo:hi], q, 10) }()
				}
				wg.Wait()
			}, 15)
			fmt.Printf("| %d | %d | float32 | %v | %v | %.1f MiB |\n", n, dim, one, par, float64(n*dim*4)/1048576)
			x := &m4Int8Index{dim: dim, data: make([]int8, n*dim), scale: make([]float32, n)}
			for i := range vecs {
				x.scale[i] = 1.0 / 127
				for j, v := range vecs[i] {
					x.data[i*dim+j] = int8(math.Round(float64(v) * 127))
				}
			}
			one8 := m4Median(func() { x.top(q, 10) }, 15)
			fmt.Printf("| %d | %d | int8 + scale | %v | | %.1f MiB |\n", n, dim, one8, float64(n*dim)/1048576)
		}
	}
}

// TestM4DumpE2Queries writes "project|query" for the 450 E2 queries, for the
// Engram tree, which has no fixtures: QBIT_JAY_M4_E2_QUERIES=<file>.
func TestM4DumpE2Queries(t *testing.T) {
	path := os.Getenv("QBIT_JAY_M4_E2_DUMP")
	if path == "" {
		t.Skip("set QBIT_JAY_M4_E2_DUMP=<file>")
	}
	c, sets := m4Sets(t)
	byKey := map[string]Memory{}
	for _, m := range c.Memories {
		byKey[m.Key] = m
	}
	var out string
	for _, q := range sets[0].f.Queries {
		out += byKey[q.Mem].Project + "|" + q.Query + "\n"
	}
	if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
		t.Fatal(err)
	}
}
