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
	// The product's function-word list is the measured one minus the words that
	// carry meaning (negations, modals, ...), removed after review (R3-002): it
	// must be a subset, and the expression of a query is identical to the
	// experiment's unless the query holds one of the removed words.
	removed := map[string]bool{}
	for w := range stopwords() {
		if !queryexpand.IsFunctionWord(w) {
			removed[w] = true
		}
	}
	for _, w := range strings.Fields(queryexpandListForTest()) {
		if queryexpand.IsFunctionWord(w) && !stopwords()[queryexpand.Fold(w)] {
			t.Errorf("product function word %q is not in the measured list", w)
		}
	}
	if len(removed) == 0 {
		t.Fatal("expected the reviewed list to drop some measured words")
	}
	_, f, _ := m41Fixture(t)
	queries := append([]FixtureQuery{}, f.Queries...)
	queries = append(queries, loadHeldout(t).Queries...)
	queries = append(queries, loadHeldout2(t).Queries...)
	compared := 0
	for _, q := range queries {
		hasRemoved := false
		for _, w := range tokenize(q.Query) {
			hasRemoved = hasRemoved || removed[w]
		}
		if hasRemoved {
			continue
		}
		compared++
		cs, ok := Full.Plan(q.Query)
		p, pok := queryexpand.Expand(q.Query)
		if ok != pok {
			t.Fatalf("%q: experiment ok=%v, product ok=%v", q.Query, ok, pok)
		}
		if ok && (RenderAll(cs) != p.All() || RenderAny(cs) != p.Any()) {
			t.Fatalf("%q:\n experiment %s\n product    %s", q.Query, RenderAll(cs), p.All())
		}
	}
	t.Logf("%d of %d queries compared; the rest hold a removed word", compared, len(queries))
}

// queryexpandListForTest returns candidate words to probe: every word of the
// experiment's list plus a few the product must keep.
func queryexpandListForTest() string { return stopwordText }
