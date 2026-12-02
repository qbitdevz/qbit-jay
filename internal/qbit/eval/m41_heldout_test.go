//go:build eval

package eval

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func loadHeldout(t testing.TB) *Fixture {
	t.Helper()
	data, err := os.ReadFile(heldoutPath)
	if err != nil {
		t.Fatal(err)
	}
	var h HeldoutFixture
	if err := json.Unmarshal(data, &h); err != nil {
		t.Fatal(err)
	}
	return &Fixture{Seed: h.Seed, Memories: h.Memories, Fingerprint: h.Fingerprint, Queries: h.Queries}
}

func loadHeldout2(t testing.TB) *Fixture {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "e2_heldout2_queries.json"))
	if err != nil {
		t.Fatal(err)
	}
	var h HeldoutFixture
	if err := json.Unmarshal(data, &h); err != nil {
		t.Fatal(err)
	}
	return &Fixture{Seed: h.Seed, Memories: h.Memories, Fingerprint: h.Fingerprint, Queries: h.Queries}
}

// TestM41Heldout measures the control and the M4.1 server expansion on the
// held-out set (10,000 memories). The vocabulary table must not be edited
// between its commit and this measurement.
func TestM41Heldout(t *testing.T) {
	e := flat(t, heldoutPopulation)
	f := loadHeldout(t)
	vs := []Variant{
		{Name: "current fork (= upstream)", Search: StoreSearch},
		{Name: "(b) stopwords only, sparse append", Search: ExpandSearch(ExpandOpts{Stopwords: true}, Sparse)},
		{Name: "(b) full, sparse append", Search: ExpandSearch(Full, Sparse)},
		{Name: "(b) full, blend", Search: ExpandSearch(Full, Blend)},
		{Name: "(b) full, tiered", Search: ExpandSearch(Full, Tiered)},
	}
	fmt.Println("\n### held-out set, 10,000 memories, default match mode all (es→en 150, es→es 50, en→en 50)")
	fmt.Println("\n| variant | es→en recall@5 / MRR | es→es | en→en | overall | zero results |")
	fmt.Println("| --- | --- | --- | --- | --- | --- |")
	var base M41Result
	for i, v := range vs {
		r, err := RunM41(e.l, e.c, f, v, "all")
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			base = r
		}
		cell := func(d string) string {
			m := r.ByDirection[d]
			return fmt.Sprintf("%.1f %% / %.3f", 100*m.RecallAt5, m.MRR)
		}
		fmt.Printf("| %s | %s | %s | %s | %.1f %% / %.3f | %.1f %% |\n", v.Name, cell("es_query_vs_en_memory"),
			cell("es_query_vs_es_memory"), cell("en_query_vs_en_memory"), 100*r.Overall.RecallAt5, r.Overall.MRR, 100*r.Overall.ZeroResult)
		lost := 0
		for k := range f.Queries {
			if b := base.Ranks[k]; b > 0 && b <= 5 && (r.Ranks[k] == 0 || r.Ranks[k] > 5) {
				lost++
			}
		}
		if i > 0 {
			fmt.Printf("|   ↳ queries that lost their top-5 result vs control: %d | | | | |\n", lost)
		}
	}
	// Spanish content words of the cross queries the table does not know.
	loadVocab()
	missed := map[string]int{}
	words := 0
	for _, q := range f.Queries {
		if q.Lang != "es" || q.Kind != KindCross {
			continue
		}
		var toks []string
		for _, tk := range tokenize(q.Query) {
			if !stopwords()[tk] {
				toks = append(toks, tk)
			}
		}
		for i := 0; i < len(toks); {
			n, found := 1, false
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
			if !found {
				missed[toks[i]]++
			}
			i += n
		}
	}
	type kv struct {
		w string
		n int
	}
	var ms []kv
	covered := words
	for w, n := range missed {
		ms = append(ms, kv{w, n})
		covered -= n
	}
	slices.SortFunc(ms, func(a, b kv) int {
		if a.n != b.n {
			return b.n - a.n
		}
		return strings.Compare(a.w, b.w)
	})
	var parts []string
	for _, m := range ms {
		parts = append(parts, fmt.Sprintf("%s(%d)", m.w, m.n))
	}
	fmt.Printf("\nheld-out es→en: %d content words, table covers %d (%.1f %%); not covered: %s\n",
		words, covered, 100*float64(covered)/float64(words), strings.Join(parts, " "))
}
