//go:build eval

package eval

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qbitdevz/qbit-jay/internal/qbit/queryexpand"
)

// TestM41ProductMatchesTheMeasuredExperiment pins the product's expansion
// (internal/qbit/queryexpand) to the experiment that was measured at T1 and on
// the held-out set: same vocabulary text, same function words, same FTS5
// expressions for every E2 and held-out query.
func TestM41ProductMatchesTheMeasuredExperiment(t *testing.T) {
	product, err := os.ReadFile(filepath.Join("..", "queryexpand", "vocab_es_en.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(product)) != strings.TrimSpace(m41VocabText) {
		t.Fatal("the product vocabulary differs from the measured table (m41VocabText)")
	}
	for w := range stopwords() {
		if !queryexpand.IsFunctionWord(w) {
			t.Errorf("function word %q of the experiment is missing in the product", w)
		}
	}
	_, f, _ := m41Fixture(t)
	queries := append([]FixtureQuery{}, f.Queries...)
	queries = append(queries, loadHeldout(t).Queries...)
	for _, q := range queries {
		cs, ok := Full.Plan(q.Query)
		p, pok := queryexpand.Expand(q.Query)
		if ok != pok {
			t.Fatalf("%q: experiment ok=%v, product ok=%v", q.Query, ok, pok)
		}
		if ok && (RenderAll(cs) != p.All() || RenderAny(cs) != p.Any()) {
			t.Fatalf("%q:\n experiment %s\n product    %s", q.Query, RenderAll(cs), p.All())
		}
		for _, w := range tokenize(q.Query) {
			if stopwords()[w] != queryexpand.IsFunctionWord(w) {
				t.Fatalf("%q: function-word verdict differs for %q", q.Query, w)
			}
		}
	}
}
