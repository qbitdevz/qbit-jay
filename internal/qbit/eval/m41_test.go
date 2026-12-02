//go:build eval

package eval

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// M4.1 experiments. None of this changes the product:
//
//	TestM41BuildAgentFixture  QBIT_JAY_EVAL_BUILD_AGENT=<lines> writes testdata/m41_agent_expansions.json
//	TestM41Compare            E2 on every variant, by direction (QBIT_JAY_EVAL_SIZES, default 1000,10000)
//	TestM41Latency            mem_search p95 at QBIT_JAY_M41_LAT_SIZE (default 10000), baseline against the variants
//	TestM41Tokens             token cost of the description candidates (S5)

func m41Fixture(t testing.TB) (*Corpus, *Fixture, *AgentFixture) {
	t.Helper()
	c := Generate(DefaultSeed, e2Memories)
	f, err := LoadFixture(c)
	if err != nil {
		t.Fatal(err)
	}
	a, err := LoadAgentFixture(f)
	if err != nil {
		t.Fatal(err)
	}
	return c, f, a
}

func TestM41BuildAgentFixture(t *testing.T) {
	path := os.Getenv("QBIT_JAY_EVAL_BUILD_AGENT")
	if path == "" {
		t.Skip("set QBIT_JAY_EVAL_BUILD_AGENT to the expansion lines")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	f, err := LoadFixture(Generate(DefaultSeed, e2Memories))
	if err != nil {
		t.Fatal(err)
	}
	a, err := ParseAgentLines(string(raw), f)
	if err != nil {
		t.Fatal(err)
	}
	out, err := json.MarshalIndent(a, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(AgentFixturePath, append(out, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("wrote %s: %d expansions, fingerprint %s", AgentFixturePath, len(a.Expansions), a.Fingerprint)
}

// TestM41FixtureStable fails if the E2 fixture, its fingerprint or the agent
// fixture are edited: the ground truth is not touched by M4.1.
func TestM41FixtureStable(t *testing.T) {
	_, f, a := m41Fixture(t)
	const e2Fingerprint = "ad2cd9a46deaa5614e78b2f3c450f4f34c67edd8a4adfd1924a99ef003f92ff2"
	if f.Fingerprint != e2Fingerprint || len(f.Queries) != 450 {
		t.Fatalf("E2 fixture changed: fingerprint %s, %d queries", f.Fingerprint, len(f.Queries))
	}
	if len(a.Expansions) != 231 {
		t.Fatalf("%d agent expansions, want 231", len(a.Expansions))
	}
}

func TestM41Plan(t *testing.T) {
	cases := []struct {
		in       string
		all, any string
		ok       bool
	}{
		{"fix de la cola", `"fix" AND ("cola" OR "queu")`, `"fix" OR "cola" OR "queu"`, true},
		{"¿Cómo es la corrección del desfase de reloj?", "", "", true}, // checked below
		{"de la el", "", "", false},
		{"go db", "", "", false}, // short words: the store's LIKE path
	}
	for _, c := range cases {
		cs, ok := Full.Plan(c.in)
		if ok != c.ok {
			t.Fatalf("%q: ok=%v want %v", c.in, ok, c.ok)
		}
		if ok && c.all != "" {
			if got := RenderAll(cs); got != c.all {
				t.Errorf("%q all: %s want %s", c.in, got, c.all)
			}
			if got := RenderAny(cs); got != c.any {
				t.Errorf("%q any: %s want %s", c.in, got, c.any)
			}
		}
	}
	cs, _ := Full.Plan("¿Cómo es la corrección del desfase de reloj?")
	got := RenderAll(cs)
	for _, want := range []string{`"correc"`, `"clock"`, `"skew"`, `"fix"`} {
		if !strings.Contains(got, want) {
			t.Errorf("expansion %s lacks %s", got, want)
		}
	}
	if VocabSize() < 200 {
		t.Errorf("vocabulary has %d entries", VocabSize())
	}
}

// TestM41RawEquivalence pins the experiment's SQL to the store's.
func TestM41RawEquivalence(t *testing.T) {
	e := flat(t, 1000)
	_, f, _ := m41Fixture(t)
	byKey := map[string]Memory{}
	for _, m := range e.c.Memories[:f.Memories] {
		byKey[m.Key] = m
	}
	rawPath := 0
	for _, mode := range []string{"all", "any"} {
		for _, q := range f.Queries {
			p := byKey[q.Mem].Project
			want, err := StoreSearch(context.Background(), e.l, q.Query, p, mode)
			if err != nil {
				t.Fatal(err)
			}
			got, err := RawPlainSearch(context.Background(), e.l, q.Query, p, mode)
			if err != nil {
				t.Fatal(err)
			}
			if !HasShortTerm(q.Query) {
				rawPath++
			}
			if !slices.Equal(want, got) {
				t.Fatalf("%s %q: store %v, experiment SQL %v", mode, q.Query, want, got)
			}
		}
	}
	t.Logf("identical on %d queries (%d through the experiment SQL, the rest have a short word and go to the store)", 2*len(f.Queries), rawPath)
}

func m41Variants(a *AgentFixture, lite bool) (control, agent, server, both []Variant) {
	control = []Variant{
		{Name: "current fork (= upstream)", Search: StoreSearch},
	}
	agent = []Variant{
		{Name: "(a1) agent: original + English + synonyms, match_mode any", Prep: AgentPrep(a, "expand-any"), Search: StoreSearch},
		{Name: "(a2) agent: same text, default match_mode (hint ignored)", Prep: AgentPrep(a, "expand-all"), Search: StoreSearch},
		{Name: "(a1k) as a1, agent also drops the Spanish function words", Prep: AgentPrep(a, "expand-any-kw"), Search: StoreSearch},
		{Name: "(a2k) as a2, agent also drops the Spanish function words", Prep: AgentPrep(a, "expand-all-kw"), Search: StoreSearch},
		{Name: "(a3) agent: English terms only, default match_mode", Prep: AgentPrep(a, "translate"), Search: StoreSearch},
	}
	opts := []struct {
		name string
		o    ExpandOpts
	}{
		{"stopwords", ExpandOpts{Stopwords: true}},
		{"stopwords+stem", ExpandOpts{Stopwords: true, Stem: true}},
		{"stopwords+table", ExpandOpts{Stopwords: true, Table: true}},
		{"stopwords+stem+table", Full},
		{"stopwords+stem+table (single words, no idioms)", ExpandOpts{Stopwords: true, Stem: true, Table: true, WordsOnly: true}},
	}
	for _, p := range []struct {
		name string
		p    Policy
	}{{"append", Append}, {"blend", Blend}, {"tiered", Tiered}} {
		for _, o := range opts {
			if lite && o.o.Stem && !o.o.Table || lite && o.o.Table && !o.o.Stem {
				continue // ablations in between are measured at the small size only
			}
			server = append(server, Variant{Name: fmt.Sprintf("(b) server %s, %s", o.name, p.name), Search: ExpandSearch(o.o, p.p)})
		}
	}
	both = []Variant{
		{Name: "(c1) a1 + server full, blend", Prep: AgentPrep(a, "expand-any"), Search: ExpandSearch(Full, Blend)},
		{Name: "(c2) a1 + server full, append", Prep: AgentPrep(a, "expand-any"), Search: ExpandSearch(Full, Append)},
		{Name: "(c4) a1k + server full, blend", Prep: AgentPrep(a, "expand-any-kw"), Search: ExpandSearch(Full, Blend)},
		{Name: "(c5) a1k + server full, append", Prep: AgentPrep(a, "expand-any-kw"), Search: ExpandSearch(Full, Append)},
		{Name: "(c3) a3 + server stopwords+stem, blend", Prep: AgentPrep(a, "translate"), Search: ExpandSearch(ExpandOpts{Stopwords: true, Stem: true}, Blend)},
	}
	return
}

var m41Dirs = []string{"es_query_vs_en_memory", "es_query_vs_es_memory", "en_query_vs_en_memory", "en_query_vs_es_memory"}

func m41Row(r M41Result) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "| %s |", r.Name)
	for _, d := range m41Dirs {
		m := r.ByDirection[d]
		fmt.Fprintf(&sb, " %.1f %% / %.3f |", 100*m.RecallAt5, m.MRR)
	}
	fmt.Fprintf(&sb, " %.1f %% / %.3f | %.1f %% |", 100*r.Overall.RecallAt5, r.Overall.MRR, 100*r.Overall.ZeroResult)
	return sb.String()
}

func TestM41Compare(t *testing.T) {
	var all []M41Result
	for _, size := range sizesFromEnv(t) {
		e := flat(t, size)
		f, err := LoadFixture(e.c)
		if err != nil {
			t.Fatal(err)
		}
		a, err := LoadAgentFixture(f)
		if err != nil {
			t.Fatal(err)
		}
		control, agent, server, both := m41Variants(a, size >= 5000)
		for _, mode := range []string{"all", "any"} {
			fmt.Printf("\n### size %d, default match mode of the run: %s (query counts es→en %d, es→es %d, en→en %d, en→es %d)\n\n",
				size, mode, 69, 162, 138, 81)
			fmt.Println("| variant | es→en recall@5 / MRR | es→es | en→en | en→es | overall | zero results |")
			fmt.Println("| --- | --- | --- | --- | --- | --- | --- |")
			var vs []Variant
			vs = append(vs, control...)
			if mode == "all" { // the agent variants carry their own mode
				vs = append(vs, agent...)
			}
			vs = append(vs, server...)
			vs = append(vs, both...)
			base := M41Result{}
			for i, v := range vs {
				r, err := RunM41(e.l, e.c, f, v, mode)
				if err != nil {
					t.Fatal(err)
				}
				if mode == "any" {
					r.Name += " [default any]"
				}
				if i == 0 {
					base = r
				}
				fmt.Println(m41Row(r))
				// Same-language harm, query by query: targets the control found
				// in the top 5 that the variant no longer does.
				lost, gained := 0, 0
				for k, q := range f.Queries {
					if q.Lang != memLang(e.c, f, q) {
						continue
					}
					b, n := base.Ranks[k], r.Ranks[k]
					if b > 0 && b <= 5 && (n == 0 || n > 5) {
						lost++
					}
					if (b == 0 || b > 5) && n > 0 && n <= 5 {
						gained++
					}
				}
				if i > 0 {
					fmt.Printf("|   ↳ same-language queries (300): lost from top 5 vs control: %d, gained: %d | | | | | | |\n", lost, gained)
				}
				r.Size = size
				all = append(all, r)
			}
		}
	}
	if out := os.Getenv("QBIT_JAY_M41_JSON"); out != "" {
		data, _ := json.MarshalIndent(all, "", "  ")
		if err := os.WriteFile(out, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func memLang(c *Corpus, f *Fixture, q FixtureQuery) string {
	for _, m := range c.Memories[:f.Memories] {
		if m.Key == q.Mem {
			return m.Lang
		}
	}
	return ""
}

// ─── S5: tokens ───────────────────────────────────────────────────────────────

// approxTokens is the usual rule of thumb for English prose, four characters
// per token. No Claude tokenizer is available offline; the real count differs.
func approxTokens(s string) float64 { return float64(len(s)) / 4 }

func TestM41Tokens(t *testing.T) {
	e := flat(t, 1000)
	h := newM11Handler(e.l.Store)
	raw := h.srv.HandleMessage(context.Background(), []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	enc, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	var list struct {
		Result struct {
			Tools []json.RawMessage `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(enc, &list); err != nil {
		t.Fatal(err)
	}
	toolBytes, listBytes := 0, len(enc)
	for _, tl := range list.Result.Tools {
		var n struct {
			Name        string `json:"name"`
			Description string `json:"description"`
		}
		if err := json.Unmarshal(tl, &n); err != nil {
			t.Fatal(err)
		}
		if n.Name == "mem_search" {
			toolBytes = len(tl)
			if n.Description != DescCurrent {
				t.Fatalf("the shipped description changed; update DescCurrent:\n%s", n.Description)
			}
		}
	}
	if toolBytes == 0 {
		t.Fatal("mem_search not in tools/list")
	}
	fmt.Printf("\ntools/list: %d tools, %d bytes; mem_search definition: %d bytes\n\n", len(list.Result.Tools), listBytes, toolBytes)
	fmt.Println("| text | chars | words | ≈tokens (chars/4) | description growth | mem_search tool growth | tools/list growth |")
	fmt.Println("| --- | --- | --- | --- | --- | --- | --- |")
	base := DescCurrent
	for _, d := range []struct{ name, text string }{{"current", DescCurrent}, {"expand (append a sentence)", DescExpand},
		{"expand, compact rewrite", DescExpandCompact},
		{"expand + keywords (append)", DescExpandKeywords}, {"expand + keywords, compact rewrite", DescExpandKeywordsCompact}, {"translate (append a sentence)", DescTranslate}, {"translate, compact rewrite", DescTranslateCompact}} {
		delta := len(d.text) - len(base)
		fmt.Printf("| %s | %d | %d | %.1f | %+.1f %% | %+.1f %% | %+.2f %% |\n", d.name, len(d.text), len(strings.Fields(d.text)), approxTokens(d.text),
			100*float64(delta)/float64(len(base)), 100*float64(delta)/float64(toolBytes), 100*float64(delta)/float64(listBytes))
	}
}

// ─── S4: latency ──────────────────────────────────────────────────────────────

type timedItem struct{ query, project, mode string }

func m41Lat(t *testing.T) (size, rounds int) {
	size, rounds = 10000, 3
	if v, err := strconv.Atoi(os.Getenv("QBIT_JAY_M41_LAT_SIZE")); err == nil {
		size = v
	}
	if v, err := strconv.Atoi(os.Getenv("QBIT_JAY_M41_LAT_ROUNDS")); err == nil {
		rounds = v
	}
	return
}

func TestM41Latency(t *testing.T) {
	if os.Getenv("QBIT_JAY_M41_LAT") == "" {
		t.Skip("set QBIT_JAY_M41_LAT=1 (loads and compacts the corpus; about a minute at 10,000)")
	}
	size, rounds := m41Lat(t)
	e := flat(t, size)
	if cs := compactToCompletion(t, e.l.Store); cs.Steps > 0 {
		t.Logf("compacted: %d runs, %d steps, segments %d -> %d", cs.Runs, cs.Steps, cs.SegmentsBefore, cs.SegmentsAfter)
	}
	f, err := LoadFixture(e.c)
	if err != nil {
		t.Fatal(err)
	}
	a, err := LoadAgentFixture(f)
	if err != nil {
		t.Fatal(err)
	}
	byKey := map[string]Memory{}
	for _, m := range e.c.Memories[:f.Memories] {
		byKey[m.Key] = m
	}
	vs := []Variant{
		{Name: "current fork, store call", Search: StoreSearch},
		{Name: "experiment SQL, no expansion", Search: RawPlainSearch},
		{Name: "(b) server full, blend", Search: ExpandSearch(Full, Blend)},
		{Name: "(b) server full, append", Search: ExpandSearch(Full, Append)},
		{Name: "(b) server full, tiered", Search: ExpandSearch(Full, Tiered)},
		{Name: "(b) server full, lean append", Search: ExpandSearch(Full, Lean)},
		{Name: "(b) server full, sparse append", Search: ExpandSearch(Full, Sparse)},
		{Name: "(c4) a1k + server full, blend", Prep: AgentPrep(a, "expand-any-kw"), Search: ExpandSearch(Full, Blend)},
		{Name: "(c5) a1k + server full, append", Prep: AgentPrep(a, "expand-any-kw"), Search: ExpandSearch(Full, Append)},
		{Name: "(a1k) agent keywords + English, store call", Prep: AgentPrep(a, "expand-any-kw"), Search: StoreSearch},
	}
	if os.Getenv("QBIT_JAY_M41_LAT_ONLY") == "product" {
		vs = vs[:1] // only the product's own search
	}
	// Workload 1: the M11 mem_search workload (English words of titles, a quarter
	// match_mode any). Workload 2: the 450 E2 queries (Spanish and English).
	w1 := SearchWorkload(e.c, 300)
	build := func(name string, v Variant) []timedItem {
		var items []timedItem
		switch name {
		case "m11":
			for _, s := range w1 {
				items = append(items, timedItem{s.Query, s.Project, s.Mode})
			}
		case "e2":
			for _, q := range f.Queries {
				query, mode := q.Query, "all"
				if v.Prep != nil {
					query, mode = v.Prep(q, mode)
				}
				items = append(items, timedItem{query, byKey[q.Mem].Project, mode})
			}
		}
		return items
	}
	for _, wl := range []string{"m11", "e2"} {
		fmt.Printf("\n### mem_search latency, %d memories (compacted), workload %s, %d interleaved rounds, ms\n\n", size, wl, rounds)
		fmt.Println("| variant | p50 | p95 | p95 per round | p99 | zero-result share |")
		fmt.Println("| --- | --- | --- | --- | --- | --- |")
		durs := make([][]time.Duration, len(vs))
		per := make([][]float64, len(vs))
		zero := make([]int, len(vs))
		count := make([]int, len(vs))
		// Warm-up round, not recorded.
		for r := -1; r < rounds; r++ {
			for i, v := range vs {
				var rd []time.Duration
				for _, it := range build(wl, v) {
					start := time.Now()
					ids, err := v.Search(context.Background(), e.l, it.query, it.project, it.mode)
					d := time.Since(start)
					if err != nil {
						t.Fatal(err)
					}
					if r >= 0 {
						rd = append(rd, d)
						count[i]++
						if len(ids) == 0 {
							zero[i]++
						}
					}
				}
				if r >= 0 {
					durs[i] = append(durs[i], rd...)
					per[i] = append(per[i], percentile(rd, 0.95))
				}
			}
		}
		for i, v := range vs {
			fmt.Printf("| %s | %.2f | %.2f | %s | %.2f | %.0f %% |\n", v.Name, percentile(durs[i], 0.50), percentile(durs[i], 0.95),
				fmtFloats(per[i]), percentile(durs[i], 0.99), 100*float64(zero[i])/float64(count[i]))
		}
	}
}

func fmtFloats(v []float64) string {
	s := make([]string, len(v))
	for i, x := range v {
		s[i] = fmt.Sprintf("%.2f", x)
	}
	return strings.Join(s, " / ")
}

// TestM41Coverage reports how much of the Spanish E2 queries the table knows.
func TestM41Coverage(t *testing.T) {
	_, f, _ := m41Fixture(t)
	loadVocab()
	words, hit, idiomHits := 0, 0, 0
	missed := map[string]int{}
	for _, q := range f.Queries {
		if q.Lang != "es" {
			continue
		}
		toks := []string{}
		for _, tk := range tokenize(q.Query) {
			if !stopwords()[tk] {
				toks = append(toks, tk)
			}
		}
		for i := 0; i < len(toks); {
			n := 1
			found := false
			for l := min(vocabMax, len(toks)-i); l >= 1; l-- {
				parts := make([]string, l)
				for j := range l {
					parts[j] = esStem(toks[i+j])
				}
				if _, ok := vocab[strings.Join(parts, " ")]; ok {
					n, found = l, true
					break
				}
			}
			words += n
			if found {
				hit += n
				if n > 1 {
					idiomHits++
				}
			} else {
				missed[toks[i]]++
			}
			i += n
		}
	}
	var ms []string
	for w, c := range missed {
		ms = append(ms, fmt.Sprintf("%s(%d)", w, c))
	}
	slices.Sort(ms)
	fmt.Printf("\nvocabulary: %d entries; Spanish E2 content words %d, covered %d (%.1f %%), idiom matches %d; not covered: %s\n",
		VocabSize(), words, hit, 100*float64(hit)/float64(words), idiomHits, strings.Join(ms, " "))
}

// TestM41Agent runs the control and the protocol-only variants (a) alone.
func TestM41Agent(t *testing.T) {
	for _, size := range sizesFromEnv(t) {
		e := flat(t, size)
		f, err := LoadFixture(e.c)
		if err != nil {
			t.Fatal(err)
		}
		a, err := LoadAgentFixture(f)
		if err != nil {
			t.Fatal(err)
		}
		control, agent, _, _ := m41Variants(a, true)
		fmt.Printf("\n### protocol-only (a), size %d, default match mode all\n\n", size)
		fmt.Println("| variant | es→en recall@5 / MRR | es→es | en→en | en→es | overall | zero results |")
		fmt.Println("| --- | --- | --- | --- | --- | --- | --- |")
		for _, v := range append(control, agent...) {
			r, err := RunM41(e.l, e.c, f, v, "all")
			if err != nil {
				t.Fatal(err)
			}
			fmt.Println(m41Row(r))
			for _, k := range []string{"es_query_vs_es_memory/same", "es_query_vs_es_memory/kw", "es_query_vs_en_memory/cross"} {
				m := r.ByDirKind[k]
				fmt.Printf("|   ↳ %s: recall@5 %.1f %%, MRR %.3f (n=%d) | | | | | | |\n", k, 100*m.RecallAt5, m.MRR, m.Queries)
			}
		}
	}
}

// TestM41Both runs the combined variants (c) alone.
func TestM41Both(t *testing.T) {
	for _, size := range sizesFromEnv(t) {
		e := flat(t, size)
		f, err := LoadFixture(e.c)
		if err != nil {
			t.Fatal(err)
		}
		a, err := LoadAgentFixture(f)
		if err != nil {
			t.Fatal(err)
		}
		_, _, _, both := m41Variants(a, true)
		fmt.Printf("\n### combined (c), size %d, the agent step sets match_mode itself\n\n", size)
		fmt.Println("| variant | es→en recall@5 / MRR | es→es | en→en | en→es | overall | zero results |")
		fmt.Println("| --- | --- | --- | --- | --- | --- | --- |")
		for _, v := range both {
			r, err := RunM41(e.l, e.c, f, v, "all")
			if err != nil {
				t.Fatal(err)
			}
			fmt.Println(m41Row(r))
		}
	}
}

// TestM41Lean runs the lean append policy alone, at every size.
func TestM41Lean(t *testing.T) {
	for _, size := range sizesFromEnv(t) {
		e := flat(t, size)
		f, err := LoadFixture(e.c)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Printf("\n### lean append, size %d, default match mode all\n\n", size)
		fmt.Println("| variant | es→en recall@5 / MRR | es→es | en→en | en→es | overall | zero results |")
		fmt.Println("| --- | --- | --- | --- | --- | --- | --- |")
		for _, v := range []Variant{{Name: "current fork (= upstream)", Search: StoreSearch}, {Name: "(b) server full, lean append", Search: ExpandSearch(Full, Lean)}, {Name: "(b) server full, sparse append", Search: ExpandSearch(Full, Sparse)}} {
			r, err := RunM41(e.l, e.c, f, v, "all")
			if err != nil {
				t.Fatal(err)
			}
			fmt.Println(m41Row(r))
		}
	}
}
