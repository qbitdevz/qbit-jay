//go:build eval

package eval

// M4 T4: the real-memory measurement. The memory text and the queries are
// PRIVATE: they come only from environment variables (a read-only copy of the
// user's Engram database and a query file outside the repository), are never
// printed, and only aggregate numbers leave this test.
//
//	QBIT_JAY_M4_REAL_DB=<db copy> QBIT_JAY_M4_REAL_QUERIES=<json> QBIT_JAY_M4_REAL_WORK=<dir> \
//	QBIT_JAY_M4_REAL_OUT=<dump file> [QBIT_JAY_SEARCH_EXPAND=auto|off] go test -tags eval -run TestM4RealDump
//	... QBIT_JAY_M4_MODEL=<model dir> QBIT_JAY_M4_REAL_LEX=engram=<f>,product=<f> go test -tags eval -run TestM4RealQuality -v
//
// TestM4RealDump uses only Open and the store, so the same file runs in the
// tree before M4.1 (Engram's search).

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/qbitdevz/qbit-jay/internal/store"
)

type m4RealQuery struct {
	Query string `json:"query"`
	Mem   int64  `json:"mem"`
	Group string `json:"group"`
}

func m4RealQueries(t testing.TB) []m4RealQuery {
	path := os.Getenv("QBIT_JAY_M4_REAL_QUERIES")
	if path == "" {
		t.Skip("set QBIT_JAY_M4_REAL_QUERIES=<private query file>")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal("cannot read the query file")
	}
	var f struct {
		Queries []m4RealQuery `json:"queries"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal("cannot parse the query file")
	}
	return f.Queries
}

// m4RealCopy copies the database file into a fresh directory under work (the
// product store migrates the database it opens; the source is never opened for writing).
func m4RealCopy(t testing.TB, label string) string {
	src, work := os.Getenv("QBIT_JAY_M4_REAL_DB"), os.Getenv("QBIT_JAY_M4_REAL_WORK")
	if src == "" || work == "" {
		t.Skip("set QBIT_JAY_M4_REAL_DB and QBIT_JAY_M4_REAL_WORK")
	}
	dir, err := os.MkdirTemp(work, label+"-")
	if err != nil {
		t.Fatal(err)
	}
	in, err := os.Open(src)
	if err != nil {
		t.Fatal("cannot open the database copy")
	}
	defer func() { _ = in.Close() }()
	out, err := os.Create(filepath.Join(dir, store.DatabaseFile))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	return dir
}

// TestM4RealDump writes, per query, the top 20 observation ids of the store's
// search (match_mode all), scoped to the target's project and unscoped.
func TestM4RealDump(t *testing.T) {
	out := os.Getenv("QBIT_JAY_M4_REAL_OUT")
	if out == "" {
		t.Skip("set QBIT_JAY_M4_REAL_OUT")
	}
	qs := m4RealQueries(t)
	dir := m4RealCopy(t, "dump")
	l, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	res := map[string][][]int64{}
	for _, q := range qs {
		var project string
		if err := l.RawDB().QueryRow(`SELECT project FROM observations WHERE id = ?`, q.Mem).Scan(&project); err != nil {
			t.Fatal("target memory missing")
		}
		for _, scope := range []string{"scoped", "unscoped"} {
			opts := store.SearchOptions{Limit: 20, MatchMode: "all"}
			if scope == "scoped" {
				opts.Project = project
			}
			r, err := l.Store.SearchPreviewsContext(context.Background(), q.Query, opts)
			if err != nil {
				t.Fatal("search failed") // never print the query
			}
			ids := make([]int64, len(r))
			for i, x := range r {
				ids[i] = x.ID
			}
			res[scope] = append(res[scope], ids)
		}
	}
	raw, _ := json.Marshal(res)
	if err := os.WriteFile(out, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Logf("dumped %d queries (SEARCH_EXPAND=%q)", len(qs), os.Getenv("QBIT_JAY_SEARCH_EXPAND"))
}

type m4RealMem struct {
	id      int64
	project string
	vec     []float32
}

// TestM4RealQuality is the T4 measurement. Constants are those chosen on E2 in
// T1 and are not tuned here: RRF k=10, embedding weight 0.5, no floor.
func TestM4RealQuality(t *testing.T) {
	m4Env(t)
	lexEnv := os.Getenv("QBIT_JAY_M4_REAL_LEX")
	if lexEnv == "" {
		t.Skip("set QBIT_JAY_M4_REAL_LEX=engram=<f>,product=<f>")
	}
	qs := m4RealQueries(t)
	model := m4LoadModel(t, "f32")
	defer func() { _ = model.Close() }()
	lex := map[string]map[string][][]int64{}
	for _, kv := range strings.Split(lexEnv, ",") {
		label, file, _ := strings.Cut(kv, "=")
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal("cannot read a lexical dump")
		}
		var d map[string][][]int64
		if err := json.Unmarshal(raw, &d); err != nil {
			t.Fatal(err)
		}
		lex[label] = d
	}
	dir := m4RealCopy(t, "read")
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(dir, store.DatabaseFile))+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	rows, err := db.Query(`SELECT id, COALESCE(project,''), COALESCE(title,''), COALESCE(content,'') FROM observations WHERE deleted_at IS NULL ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	var mems []*m4RealMem
	var texts []string
	for rows.Next() {
		var m m4RealMem
		var title, content string
		if err := rows.Scan(&m.id, &m.project, &title, &content); err != nil {
			t.Fatal(err)
		}
		m.project, _ = store.NormalizeProject(m.project)
		mems = append(mems, &m)
		texts = append(texts, title+"\n"+content)
	}
	_ = rows.Close()
	var wg sync.WaitGroup
	next := make(chan int, 64)
	for w := 0; w < 16; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				mems[i].vec = model.Encode(texts[i])
			}
		}()
	}
	for i := range mems {
		next <- i
	}
	close(next)
	wg.Wait()
	byID := map[int64]*m4RealMem{}
	for _, m := range mems {
		byID[m.id] = m
	}
	fmt.Printf("\nreal-memory measurement: %d live memories, %d queries (es->en %d, es->es %d, en->en %d); model %s f32\n",
		len(mems), len(qs), m4CountGroup(qs, "es->en"), m4CountGroup(qs, "es->es"), m4CountGroup(qs, "en->en"), model.Name)

	embTop := func(qi int, scoped bool) []int64 {
		q := qs[qi]
		qv := model.Encode(q.Query)
		target := byID[q.Mem]
		if target == nil {
			t.Fatal("target memory is not live")
		}
		type c struct {
			id  int64
			sim float32
		}
		var top []c
		for _, m := range mems {
			if scoped && m.project != target.project {
				continue
			}
			s := Dot(qv, m.vec)
			if len(top) == 20 && s <= top[19].sim {
				continue
			}
			p := len(top)
			if p < 20 {
				top = append(top, c{})
			} else {
				p = 19
			}
			for p > 0 && top[p-1].sim < s {
				top[p] = top[p-1]
				p--
			}
			top[p] = c{m.id, s}
		}
		ids := make([]int64, len(top))
		for i, x := range top {
			ids[i] = x.id
		}
		return ids
	}
	toInt := func(a []int64) []int {
		o := make([]int, len(a))
		for i, x := range a {
			o[i] = int(x)
		}
		return o
	}
	toID := func(a []int) []int64 {
		o := make([]int64, len(a))
		for i, x := range a {
			o[i] = int64(x)
		}
		return o
	}
	const rrfK, rrfW = 10.0, 0.5 // chosen on E2 dev in T1, not changed
	for _, scope := range []string{"scoped", "unscoped"} {
		emb := make([][]int64, len(qs))
		for qi := range qs {
			emb[qi] = embTop(qi, scope == "scoped")
		}
		systems := []struct {
			name string
			f    func(qi int) []int64
		}{
			{"Engram BM25 (upstream behaviour)", func(qi int) []int64 { return lex["engram"][scope][qi] }},
			{"product, M4.1 tiers", func(qi int) []int64 { return lex["product"][scope][qi] }},
			{"embeddings only", func(qi int) []int64 { return emb[qi] }},
			{"RRF(product, embeddings), k=10 w=0.5", func(qi int) []int64 {
				return toID(m4RRF(rrfK, [][]int{toInt(lex["product"][scope][qi]), toInt(emb[qi])}, []float64{1, rrfW}))
			}},
			{"append: product, then embeddings", func(qi int) []int64 {
				return toID(m4Append(toInt(lex["product"][scope][qi]), toInt(emb[qi])))
			}},
		}
		type res struct {
			groups map[string]*m4Acc
			hit5   []bool
		}
		all := make([]res, len(systems))
		for si, s := range systems {
			r := res{groups: map[string]*m4Acc{}}
			for qi, q := range qs {
				ids := s.f(qi)
				if len(ids) > 10 {
					ids = ids[:10]
				}
				rank := 0
				for i, id := range ids {
					if id == q.Mem {
						rank = i + 1
						break
					}
				}
				for _, g := range []string{q.Group, "all"} {
					if r.groups[g] == nil {
						r.groups[g] = &m4Acc{}
					}
					r.groups[g].add(rank, len(ids))
				}
				r.hit5 = append(r.hit5, rank > 0 && rank <= 5)
			}
			all[si] = r
		}
		fmt.Printf("\n### %s search, recall@5 / MRR (zero-result rate in the last column)\n\n| system | es->en (150) | es->es (50) | en->en (50) | overall (250) | zero results |\n| --- | --- | --- | --- | --- | --- |\n", scope)
		for si, s := range systems {
			g := all[si].groups
			a := g["all"]
			fmt.Printf("| %s | %s | %s | %s | %s | %.1f %% |\n", s.name, g["es->en"].cell(), g["es->es"].cell(), g["en->en"].cell(), a.cell(), 100*float64(a.zero)/float64(a.n))
		}
		prod := all[1]
		var esen []int
		for qi, q := range qs {
			if q.Group == "es->en" {
				esen = append(esen, qi)
			}
		}
		sub := func(h []bool) []bool {
			o := make([]bool, len(esen))
			for i, qi := range esen {
				o[i] = h[qi]
			}
			return o
		}
		fmt.Printf("\n#### %s: paired against the product (recall@5 difference in points, 95 %% bootstrap CI over queries, 10,000 resamples)\n\n| system | overall | es->en | lost top-5 | gained top-5 |\n| --- | --- | --- | --- | --- |\n", scope)
		for si := 2; si < len(systems); si++ {
			h := all[si].hit5
			lost, gained := 0, 0
			for qi := range h {
				if prod.hit5[qi] && !h[qi] {
					lost++
				}
				if !prod.hit5[qi] && h[qi] {
					gained++
				}
			}
			count := func(b []bool) int {
				n := 0
				for _, x := range b {
					if x {
						n++
					}
				}
				return n
			}
			d1 := 100 * float64(count(h)-count(prod.hit5)) / float64(len(h))
			lo1, hi1 := m4Bootstrap(h, prod.hit5, 20261204)
			d2 := 100 * float64(count(sub(h))-count(sub(prod.hit5))) / float64(len(esen))
			lo2, hi2 := m4Bootstrap(sub(h), sub(prod.hit5), 20261205)
			fmt.Printf("| %s | %+.1f (%+.1f to %+.1f) | %+.1f (%+.1f to %+.1f) | %d | %d |\n", systems[si].name, d1, lo1, hi1, d2, lo2, hi2, lost, gained)
		}
	}
}

func m4CountGroup(qs []m4RealQuery, g string) int {
	n := 0
	for _, q := range qs {
		if q.Group == g {
			n++
		}
	}
	return n
}
