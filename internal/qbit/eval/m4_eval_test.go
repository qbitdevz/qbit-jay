//go:build eval

package eval

// M4 spike: do local embeddings beat the product on the E2 and held-out query
// sets? Research only. The model is read from QBIT_JAY_M4_MODEL (a directory
// downloaded by hand, outside the repository). See docs/qbit/research/M4-semantic.md.
//
//	QBIT_JAY_M4_DUMP=<file>   go test -tags eval -run TestM4DumpLexical   top-20 of the lexical search, per query
//	QBIT_JAY_M4_MODEL=<dir> QBIT_JAY_M4_LEX=engram=<f>,off=<f>,product=<f> go test -tags eval -run TestM4Quality

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qbitdevz/qbit-jay/internal/store"
)

type m4Set struct {
	name string
	f    *Fixture
}

func m4Sets(t testing.TB) (*Corpus, []m4Set) {
	t.Helper()
	c := Generate(DefaultSeed, 10000)
	e2, err := LoadFixture(c)
	if err != nil {
		t.Fatal(err)
	}
	return c, []m4Set{{"e2", e2}, {"heldout", loadHeldout(t)}, {"heldout2", loadHeldout2(t)}}
}

// lexDump is the top-20 of a lexical search per set and query (memory indices).
type lexDump map[string][][]int

// TestM4DumpLexical writes, for every query of the three sets, the top 20 memory
// indices the store's search returns (match_mode all, limit 20, the cap of
// MaxSearchResults). The search the environment selects: QBIT_JAY_SEARCH_EXPAND=
// off|auto; on a tree before M4.1 it is Engram's.
func TestM4DumpLexical(t *testing.T) {
	path := os.Getenv("QBIT_JAY_M4_DUMP")
	if path == "" {
		t.Skip("set QBIT_JAY_M4_DUMP=<file>")
	}
	e := flat(t, 10000)
	byID := map[int64]int{}
	for i, id := range e.l.IDs {
		byID[id] = i
	}
	_, sets := m4Sets(t)
	byKey := map[string]Memory{}
	for _, m := range e.c.Memories {
		byKey[m.Key] = m
	}
	out := lexDump{}
	for _, s := range sets {
		for _, q := range s.f.Queries {
			m := byKey[q.Mem]
			res, err := e.l.Store.SearchPreviewsContext(context.Background(), q.Query, store.SearchOptions{Project: m.Project, Limit: 20, MatchMode: "all"})
			if err != nil {
				t.Fatal(err)
			}
			ids := make([]int, len(res))
			marks := make([]int, len(res))
			for i, r := range res {
				ids[i] = byID[r.ID]
				switch r.Match {
				case store.MatchExpanded:
					marks[i] = 1
				case store.MatchApproximate:
					marks[i] = 2
				}
			}
			out[s.name] = append(out[s.name], ids)
			out[s.name+":marks"] = append(out[s.name+":marks"], marks)
		}
	}
	raw, _ := json.Marshal(out)
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("wrote %s (SEARCH_EXPAND=%q)", path, os.Getenv("QBIT_JAY_SEARCH_EXPAND"))
}

var m4KeySuffix = regexp.MustCompile(`\s*\(m\d+\)\s*$`)

// m4Text is what a memory embeds as: title (without the synthetic " (m00042)"
// uniqueness suffix) and content.
func m4Text(m Memory) string { return m4KeySuffix.ReplaceAllString(m.Title, "") + "\n" + m.Content }

// m4Emb is the embedded corpus: one vector per memory, by project.
type m4Emb struct {
	model  *Static
	vecs   [][]float32
	byProj map[string][]int
	c      *Corpus
	// enc embeds a query; the model's Encode, or a lookup in precomputed vectors.
	enc func(string) []float32
}

func m4LoadModel(t testing.TB, storage StaticStorage) *Static {
	dir := os.Getenv("QBIT_JAY_M4_MODEL")
	if dir == "" {
		t.Skip("set QBIT_JAY_M4_MODEL=<model dir>")
	}
	s, err := LoadStatic(dir, storage)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// m4Embed embeds every memory, in parallel, caching the vectors under
// QBIT_JAY_M4_CACHE (default the test temp root) keyed by model and storage.
func m4Embed(t testing.TB, model *Static, c *Corpus, tag string) (*m4Emb, time.Duration) {
	e := &m4Emb{model: model, c: c, vecs: make([][]float32, len(c.Memories)), byProj: map[string][]int{}, enc: model.Encode}
	for i, m := range c.Memories {
		e.byProj[m.Project] = append(e.byProj[m.Project], i)
	}
	cache := filepath.Join(os.Getenv("QBIT_JAY_M4_CACHE"), fmt.Sprintf("%s-%s-%d.f32", model.Name, tag, len(c.Memories)))
	if os.Getenv("QBIT_JAY_M4_CACHE") != "" {
		if raw, err := os.ReadFile(cache); err == nil && len(raw) == len(c.Memories)*model.Dim*4 {
			for i := range e.vecs {
				v := make([]float32, model.Dim)
				for j := range v {
					v[j] = math.Float32frombits(uint32(raw[(i*model.Dim+j)*4]) | uint32(raw[(i*model.Dim+j)*4+1])<<8 |
						uint32(raw[(i*model.Dim+j)*4+2])<<16 | uint32(raw[(i*model.Dim+j)*4+3])<<24)
				}
				e.vecs[i] = v
			}
			return e, 0
		}
	}
	start := time.Now()
	var wg sync.WaitGroup
	workers := 16
	next := make(chan int, 256)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				e.vecs[i] = model.Encode(m4Text(c.Memories[i]))
			}
		}()
	}
	for i := range c.Memories {
		next <- i
	}
	close(next)
	wg.Wait()
	d := time.Since(start)
	if os.Getenv("QBIT_JAY_M4_CACHE") != "" {
		buf := make([]byte, 0, len(c.Memories)*model.Dim*4)
		for _, v := range e.vecs {
			for _, x := range v {
				b := math.Float32bits(x)
				buf = append(buf, byte(b), byte(b>>8), byte(b>>16), byte(b>>24))
			}
		}
		_ = os.WriteFile(cache, buf, 0o644)
	}
	return e, d
}

// top returns the n memories of project most similar to q, with their cosine.
func (e *m4Emb) top(q []float32, project string, n int) ([]int, []float32) {
	idx := make([]int, 0, n+1)
	sim := make([]float32, 0, n+1)
	for _, i := range e.byProj[project] {
		s := Dot(q, e.vecs[i])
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
	return idx, sim
}

// ---- scoring ----

type m4Acc struct {
	n, r5, zero int
	rr          float64
}

func (a *m4Acc) add(rank, nres int) {
	a.n++
	if nres == 0 {
		a.zero++
	}
	if rank > 0 {
		a.rr += 1 / float64(rank)
		if rank <= 5 {
			a.r5++
		}
	}
}

func (a *m4Acc) cell() string {
	if a == nil || a.n == 0 {
		return "n/a"
	}
	return fmt.Sprintf("%.1f %% / %.3f", 100*float64(a.r5)/float64(a.n), a.rr/float64(a.n))
}

// m4Result is one system on one set: per-query hit@5 flags (for paired
// bootstraps and the no-loss count) and the accumulators by group.
type m4Result struct {
	groups map[string]*m4Acc
	hit5   []bool
	ranks  []int
	topic5 float64 // share of the top 5 that has the target's topic (proxy)
}

type m4System func(set string, qi int) []int

func m4Score(c *Corpus, s m4Set, sys m4System) m4Result {
	byKey := map[string]Memory{}
	for _, m := range c.Memories {
		byKey[m.Key] = m
	}
	r := m4Result{groups: map[string]*m4Acc{}}
	var t5, n5 float64
	for qi, q := range s.f.Queries {
		m := byKey[q.Mem]
		ids := sys(s.name, qi)
		if len(ids) > 10 {
			ids = ids[:10]
		}
		rank := 0
		for i, id := range ids {
			if id == m.Index {
				rank = i + 1
				break
			}
		}
		for i, id := range ids {
			if i >= 5 {
				break
			}
			n5++
			if c.Memories[id].Topic == m.Topic {
				t5++
			}
		}
		for _, g := range []string{q.Lang + "→" + m.Lang, "all"} {
			if r.groups[g] == nil {
				r.groups[g] = &m4Acc{}
			}
			r.groups[g].add(rank, len(ids))
		}
		r.hit5 = append(r.hit5, rank > 0 && rank <= 5)
		r.ranks = append(r.ranks, rank)
	}
	if n5 > 0 {
		r.topic5 = t5 / n5
	}
	return r
}

// ---- fusion ----

// m4RRF fuses ranked lists: score = sum w_i / (k + rank_i), rank from 1.
func m4RRF(k float64, lists [][]int, w []float64) []int {
	score := map[int]float64{}
	first := map[int]int{}
	n := 0
	for li, l := range lists {
		for r, id := range l {
			score[id] += w[li] / (k + float64(r+1))
			if _, ok := first[id]; !ok {
				first[id] = n
				n++
			}
		}
	}
	ids := make([]int, 0, len(score))
	for id := range score {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(a, b int) bool {
		if score[ids[a]] != score[ids[b]] {
			return score[ids[a]] > score[ids[b]]
		}
		return first[ids[a]] < first[ids[b]]
	})
	if len(ids) > 10 {
		ids = ids[:10]
	}
	return ids
}

// m4Append keeps the lexical results as they are and fills up to 10 with the
// embedding candidates, in order (the M4.1 "original is a prefix" policy).
func m4Append(lex, emb []int) []int {
	seen := map[int]bool{}
	var out []int
	for _, id := range lex {
		if len(out) == 10 {
			break
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	for _, id := range emb {
		if len(out) == 10 {
			break
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// m4Sparse is append only when the lexical search returned fewer than five.
func m4Sparse(lex, emb []int) []int {
	if len(lex) >= 5 {
		if len(lex) > 10 {
			return lex[:10]
		}
		return lex
	}
	return m4Append(lex, emb)
}

// m4Prep holds what every system needs per query: the embedding candidates
// (top 20 with cosine) and the lexical lists.
type m4Prep struct {
	embIdx [][]int
	embSim [][]float32
}

func m4PrepSet(c *Corpus, e *m4Emb, s m4Set) m4Prep {
	byKey := map[string]Memory{}
	for _, m := range c.Memories {
		byKey[m.Key] = m
	}
	p := m4Prep{}
	for _, q := range s.f.Queries {
		idx, sim := e.top(e.enc(q.Query), byKey[q.Mem].Project, 20)
		p.embIdx = append(p.embIdx, idx)
		p.embSim = append(p.embSim, sim)
	}
	return p
}

func m4Floor(idx []int, sim []float32, theta float32) []int {
	var out []int
	for i, id := range idx {
		if sim[i] >= theta {
			out = append(out, id)
		}
	}
	return out
}

func m4Lex(t testing.TB) map[string]lexDump {
	out := map[string]lexDump{}
	for _, kv := range strings.Split(os.Getenv("QBIT_JAY_M4_LEX"), ",") {
		label, file, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var d lexDump
		if err := json.Unmarshal(raw, &d); err != nil {
			t.Fatal(err)
		}
		out[label] = d
	}
	if len(out) == 0 {
		t.Skip("set QBIT_JAY_M4_LEX=engram=<f>,off=<f>,product=<f>")
	}
	// pexact: the product's results without the "approximate" tier (the marker
	// the product already puts on them), i.e. the original query and the
	// vocabulary expansion only.
	if p, ok := out["product"]; ok {
		ex := lexDump{}
		for set, lists := range p {
			if strings.HasSuffix(set, ":marks") {
				continue
			}
			for qi, l := range lists {
				var keep []int
				for i, id := range l {
					if p[set+":marks"][qi][i] != 2 {
						keep = append(keep, id)
					}
				}
				ex[set] = append(ex[set], keep)
			}
		}
		out["pexact"] = ex
	}
	return out
}

func m4Bootstrap(a, b []bool, seed uint64) (lo, hi float64) {
	r := rand.New(rand.NewPCG(seed, seed^0xabcdef))
	n := len(a)
	diffs := make([]float64, 10000)
	for i := range diffs {
		var d int
		for j := 0; j < n; j++ {
			k := r.IntN(n)
			if a[k] {
				d++
			}
			if b[k] {
				d--
			}
		}
		diffs[i] = 100 * float64(d) / float64(n)
	}
	sort.Float64s(diffs)
	return diffs[250], diffs[9750]
}

func m4Head(withEnES bool) string {
	h := "| system | es→en R@5 / MRR | es→es | en→en |"
	sep := "| --- | --- | --- | --- |"
	if withEnES {
		h += " en→es |"
		sep += " --- |"
	}
	return h + " overall | zero results | same-topic@5 |\n" + sep + " --- | --- | --- |"
}

func m4Row(name string, r m4Result, withEnES bool) string {
	s := fmt.Sprintf("| %s | %s | %s | %s |", name, r.groups["es→en"].cell(), r.groups["es→es"].cell(), r.groups["en→en"].cell())
	if withEnES {
		s += " " + r.groups["en→es"].cell() + " |"
	}
	a := r.groups["all"]
	return s + fmt.Sprintf(" %s | %.1f %% | %.1f %% |", a.cell(), 100*float64(a.zero)/float64(a.n), 100*r.topic5)
}

func m4Env(t testing.TB) {
	root := t.TempDir()
	e4Isolate(t.Setenv, root)
}

// TestM4Quality is S4 on E2 and both held-out sets. The RRF constants and the
// similarity floor are chosen on E2 only and then used unchanged on the
// held-out sets, which are reported once.
func TestM4Quality(t *testing.T) {
	m4Env(t)
	storage := StaticStorage(os.Getenv("QBIT_JAY_M4_STORAGE"))
	if storage == "" {
		storage = "f32"
	}
	lex := m4Lex(t)
	c, sets := m4Sets(t)
	var emb *m4Emb
	if dir := os.Getenv("QBIT_JAY_M4_VECS"); dir != "" {
		emb = m4FromVecs(t, dir, c)
		fmt.Printf("\nprecomputed vectors from %s, dim %d\n", dir, len(emb.vecs[0]))
	} else {
		model := m4LoadModel(t, storage)
		defer func() { _ = model.Close() }()
		var took time.Duration
		emb, took = m4Embed(t, model, c, string(storage))
		fmt.Printf("\nmodel %s (%s), dim %d, embedded %d memories in %v (16 workers)\n", model.Name, storage, model.Dim, len(c.Memories), took)
	}

	prep := map[string]m4Prep{}
	byName := map[string]m4Set{}
	for _, s := range sets {
		prep[s.name] = m4PrepSet(c, emb, s)
		byName[s.name] = s
	}
	lexOf := func(label string) m4System {
		return func(set string, qi int) []int { return lex[label][set][qi] }
	}
	embOnly := func(theta float32) m4System {
		return func(set string, qi int) []int {
			p := prep[set]
			return m4Floor(p.embIdx[qi], p.embSim[qi], theta)
		}
	}
	rrf := func(label string, k float64, w float64, theta float32) m4System {
		return func(set string, qi int) []int {
			p := prep[set]
			return m4RRF(k, [][]int{lex[label][set][qi], m4Floor(p.embIdx[qi], p.embSim[qi], theta)}, []float64{1, w})
		}
	}
	appendSys := func(label string, theta float32) m4System {
		return func(set string, qi int) []int {
			p := prep[set]
			return m4Append(lex[label][set][qi], m4Floor(p.embIdx[qi], p.embSim[qi], theta))
		}
	}
	sparseSys := func(label string, theta float32) m4System {
		return func(set string, qi int) []int {
			p := prep[set]
			return m4Sparse(lex[label][set][qi], m4Floor(p.embIdx[qi], p.embSim[qi], theta))
		}
	}

	// similarity distribution of the best candidate on E2 (to choose the floors).
	var best []float64
	for _, s := range prep["e2"].embSim {
		if len(s) > 0 {
			best = append(best, float64(s[0]))
		}
	}
	sort.Float64s(best)
	fmt.Printf("E2: cosine of the best embedding candidate, p10 %.2f p50 %.2f p90 %.2f\n", best[len(best)/10], best[len(best)/2], best[len(best)*9/10])

	// ---- tuning on E2 only ----
	score := func(set string, sys m4System) m4Result { return m4Score(c, byName[set], sys) }
	objective := func(r m4Result) float64 {
		a := r.groups["all"]
		return float64(a.r5)/float64(a.n) + 0.01*a.rr/float64(a.n)
	}
	fmt.Println("\n### tuning on E2 only (objective: recall@5, MRR breaks ties)")
	fmt.Println("\n| system | k | emb weight | floor | E2 recall@5 / MRR |\n| --- | --- | --- | --- | --- |")
	type pick struct {
		k, w  float64
		theta float32
	}
	tune := func(label string) pick {
		bestP, bestO := pick{}, -1.0
		for _, k := range []float64{10, 30, 60} {
			for _, w := range []float64{0.5, 1, 2} {
				for _, th := range []float32{-1, 0.3, 0.4, 0.5} {
					r := score("e2", rrf(label, k, w, th))
					o := objective(r)
					if o > bestO+1e-12 {
						bestO, bestP = o, pick{k, w, th}
					}
					if th == -1 {
						fmt.Printf("| RRF(%s, emb) | %.0f | %.1f | none | %s |\n", label, k, w, r.groups["all"].cell())
					}
				}
			}
		}
		return bestP
	}
	picks := map[string]pick{}
	for _, label := range []string{"engram", "off", "product", "pexact"} {
		picks[label] = tune(label)
		fmt.Printf("\nchosen for RRF(%s, emb): k=%.0f, weight=%.1f, floor=%.1f\n", label, picks[label].k, picks[label].w, picks[label].theta)
	}
	// the floor of emb-only and of the appended/sparse policies: pick on E2.
	bestTheta, bestO := float32(-1), -1.0
	for _, th := range []float32{-1, 0.2, 0.3, 0.4, 0.5, 0.6} {
		r := score("e2", embOnly(th))
		fmt.Printf("emb-only floor %.1f: E2 %s, zero results %.1f %%\n", th, r.groups["all"].cell(), 100*float64(r.groups["all"].zero)/float64(r.groups["all"].n))
		if o := objective(r); o > bestO+1e-12 {
			bestO, bestTheta = o, th
		}
	}
	fmt.Printf("chosen floor for emb-only / append / sparse: %.1f\n", bestTheta)

	// ---- the report ----
	for _, s := range sets {
		withEnES := s.name == "e2"
		fmt.Printf("\n### %s (%d queries), 10,000 memories, match_mode all, limit 10, recall@5 / MRR\n\n%s\n", s.name, len(s.f.Queries), m4Head(withEnES))
		type row struct {
			name string
			sys  m4System
		}
		pe, po, pp, px := picks["engram"], picks["off"], picks["product"], picks["pexact"]
		rows := []row{
			{"Engram (BM25, upstream search)", lexOf("engram")},
			{"product, function words only (QBIT_JAY_SEARCH_EXPAND=off)", lexOf("off")},
			{"product, M4.1 tiers (shipped)", lexOf("product")},
			{"embeddings only", embOnly(-1)},
			{fmt.Sprintf("embeddings only, floor %.1f", bestTheta), embOnly(bestTheta)},
			{fmt.Sprintf("RRF(Engram, emb) k=%.0f w=%.1f", pe.k, pe.w), rrf("engram", pe.k, pe.w, pe.theta)},
			{fmt.Sprintf("RRF(product off, emb) k=%.0f w=%.1f", po.k, po.w), rrf("off", po.k, po.w, po.theta)},
			{fmt.Sprintf("RRF(product tiers, emb) k=%.0f w=%.1f floor %.1f", pp.k, pp.w, pp.theta), rrf("product", pp.k, pp.w, pp.theta)},
			{"RRF(product tiers, emb) k=60 w=1, no tuning", rrf("product", 60, 1, -1)},
			{fmt.Sprintf("RRF(product without the approximate tier, emb) k=%.0f w=%.1f", px.k, px.w), rrf("pexact", px.k, px.w, px.theta)},
			{"append: product without the approximate tier, then emb", appendSys("pexact", bestTheta)},
			{"append: product tiers, then emb", appendSys("product", bestTheta)},
			{"append when lexical < 5 (sparse): product off, then emb", sparseSys("off", bestTheta)},
		}
		results := map[string]m4Result{}
		for _, r := range rows {
			res := score(s.name, r.sys)
			results[r.name] = res
			fmt.Println(m4Row(r.name, res, withEnES))
		}
		// no-loss and paired bootstrap against the product.
		base := results["product, M4.1 tiers (shipped)"]
		fmt.Printf("\nvs product tiers (paired, %s):\n\n| system | recall@5 difference (95 %% bootstrap CI) | lost top-5 | gained top-5 |\n| --- | --- | --- | --- |\n", s.name)
		for _, r := range rows[3:] {
			res := results[r.name]
			lost, gained := 0, 0
			for i := range res.hit5 {
				if base.hit5[i] && !res.hit5[i] {
					lost++
				}
				if !base.hit5[i] && res.hit5[i] {
					gained++
				}
			}
			lo, hi := m4Bootstrap(res.hit5, base.hit5, 20261204)
			a, b := res.groups["all"], base.groups["all"]
			fmt.Printf("| %s | %+.1f pts (%+.1f to %+.1f) | %d | %d |\n", r.name, 100*(float64(a.r5)/float64(a.n)-float64(b.r5)/float64(b.n)), lo, hi, lost, gained)
		}
	}
	_ = strconv.Itoa

	// Diagnostic, not a product feature: es→en queries ranked against the English
	// memories of the project only (the memory language is ground truth), to see
	// whether a model's cross-language signal is there but outranked by Spanish
	// memories of the same topic.
	fmt.Println("\n### diagnostic: es→en recall@5 by embeddings only, all memories of the project against English memories only")
	fmt.Println("\n| set | queries | all memories | English memories only |\n| --- | --- | --- | --- |")
	for _, s := range sets {
		byKey := map[string]Memory{}
		for _, m := range c.Memories {
			byKey[m.Key] = m
		}
		n, hitAll, hitEN := 0, 0, 0
		for qi, q := range s.f.Queries {
			m := byKey[q.Mem]
			if q.Lang != "es" || m.Lang != "en" {
				continue
			}
			n++
			qv := emb.enc(q.Query)
			for _, id := range prep[s.name].embIdx[qi][:min(5, len(prep[s.name].embIdx[qi]))] {
				if id == m.Index {
					hitAll++
				}
			}
			var en []int
			for _, i := range emb.byProj[m.Project] {
				if c.Memories[i].Lang == "en" {
					en = append(en, i)
				}
			}
			sort.Slice(en, func(a, b int) bool { return Dot(qv, emb.vecs[en[a]]) > Dot(qv, emb.vecs[en[b]]) })
			for _, id := range en[:5] {
				if id == m.Index {
					hitEN++
				}
			}
		}
		fmt.Printf("| %s | %d | %.1f %% | %.1f %% |\n", s.name, n, 100*float64(hitAll)/float64(n), 100*float64(hitEN)/float64(n))
	}
}

// ---- reference check against the Python model2vec ----

// TestM4DumpTexts writes what an external embedder needs: the memory texts in
// corpus order and the distinct query texts of the three sets.
func TestM4DumpTexts(t *testing.T) {
	dir := os.Getenv("QBIT_JAY_M4_TEXTS")
	if dir == "" {
		t.Skip("set QBIT_JAY_M4_TEXTS=<dir>")
	}
	c, sets := m4Sets(t)
	var corpus, queries []string
	for _, m := range c.Memories {
		corpus = append(corpus, m4Text(m))
	}
	seen := map[string]bool{}
	for _, s := range sets {
		for _, q := range s.f.Queries {
			if !seen[q.Query] {
				seen[q.Query] = true
				queries = append(queries, q.Query)
			}
		}
	}
	raw, _ := json.Marshal(map[string]any{"corpus": corpus, "queries": queries})
	if err := os.WriteFile(filepath.Join(dir, "texts.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

// m4FromVecsQueriesOnly returns a lookup over dir/meta.json + dir/queries.f32.
func m4FromVecsQueriesOnly(t testing.TB, dir string) func(string) []float32 {
	e := m4FromVecs(t, dir, &Corpus{}, true)
	return e.enc
}

// m4FromVecs loads vectors an external embedder wrote: dir/meta.json
// {"dim":N,"queries":[...]}, dir/corpus.f32 (10,000 x dim, little endian) and
// dir/queries.f32 (len(queries) x dim).
func m4FromVecs(t testing.TB, dir string, c *Corpus, queriesOnly ...bool) *m4Emb {
	var meta struct {
		Dim     int      `json:"dim"`
		Queries []string `json:"queries"`
	}
	raw, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &meta); err != nil {
		t.Fatal(err)
	}
	read := func(name string, n int) [][]float32 {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || len(b) != n*meta.Dim*4 {
			t.Fatalf("%s: %v, %d bytes, want %d", name, err, len(b), n*meta.Dim*4)
		}
		out := make([][]float32, n)
		for i := range out {
			v := make([]float32, meta.Dim)
			for j := range v {
				o := (i*meta.Dim + j) * 4
				v[j] = math.Float32frombits(uint32(b[o]) | uint32(b[o+1])<<8 | uint32(b[o+2])<<16 | uint32(b[o+3])<<24)
			}
			out[i] = v
		}
		return out
	}
	e := &m4Emb{c: c, byProj: map[string][]int{}}
	if len(queriesOnly) == 0 {
		e.vecs = read("corpus.f32", len(c.Memories))
	}
	for i, m := range c.Memories {
		e.byProj[m.Project] = append(e.byProj[m.Project], i)
	}
	qv := read("queries.f32", len(meta.Queries))
	byText := map[string][]float32{}
	for i, q := range meta.Queries {
		byText[q] = qv[i]
	}
	e.enc = func(q string) []float32 {
		v, ok := byText[q]
		if !ok {
			t.Fatalf("no precomputed vector for query %q", q)
		}
		return v
	}
	return e
}

// TestM4RefDump writes the texts of the reference check (every E2 and held-out
// query and 300 memories) to QBIT_JAY_M4_REF/texts.json. A Python script
// (model2vec) writes vecs.json next to it; TestM4Reference compares.
func TestM4RefDump(t *testing.T) {
	dir := os.Getenv("QBIT_JAY_M4_REF")
	if dir == "" {
		t.Skip("set QBIT_JAY_M4_REF=<dir>")
	}
	c, sets := m4Sets(t)
	var texts []string
	for _, s := range sets {
		for _, q := range s.f.Queries {
			texts = append(texts, q.Query)
		}
	}
	for i := 0; i < len(c.Memories); i += 33 {
		texts = append(texts, m4Text(c.Memories[i]))
	}
	texts = append(texts, "Ünïcödé ﬁnal ① café Straße 日本語 «quotes» — dash\t\ttabs\nnewline", "", "   ", "a")
	raw, _ := json.Marshal(texts)
	if err := os.WriteFile(filepath.Join(dir, "texts.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestM4Reference(t *testing.T) {
	dir := os.Getenv("QBIT_JAY_M4_REF")
	if dir == "" {
		t.Skip("set QBIT_JAY_M4_REF=<dir>")
	}
	model := m4LoadModel(t, "f32")
	defer func() { _ = model.Close() }()
	var texts []string
	var ref struct {
		Vecs [][]float32 `json:"vecs"`
		IDs  [][]int     `json:"ids"`
	}
	for f, v := range map[string]any{"texts.json": &texts, "vecs.json": &ref} {
		raw, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, v); err != nil {
			t.Fatal(err)
		}
	}
	minCos, sum := 2.0, 0.0
	idDiff := 0
	var worst []string
	for i, txt := range texts {
		got := model.Encode(txt)
		cos := float64(Dot(got, ref.Vecs[i]))
		if len(model.Tokens(txt)) == 0 && cos == 0 {
			cos = 1 // both empty
		}
		sum += cos
		if cos < minCos {
			minCos = cos
		}
		g := model.Tokens(txt)
		var want []int
		for _, id := range ref.IDs[i] {
			if id != 1 {
				want = append(want, id)
			}
		}
		same := len(g) == len(want)
		for j := 0; same && j < len(g); j++ {
			same = g[j] == want[j]
		}
		if !same {
			idDiff++
			if len(worst) < 5 {
				worst = append(worst, fmt.Sprintf("%q go=%v py=%v", txt, g, want))
			}
		}
	}
	fmt.Printf("reference check: %d texts, cosine(go, python) mean %.6f min %.6f, token ids differ in %d texts\n", len(texts), sum/float64(len(texts)), minCos, idDiff)
	for _, w := range worst {
		fmt.Println("  ", w)
	}
}
