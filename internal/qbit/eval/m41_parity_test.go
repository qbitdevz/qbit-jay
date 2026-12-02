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
	// Subset: every word of the product's list (read from its source, which
	// does not export it) is in the measured list.
	productWords := productFunctionWords(t)
	if len(productWords) < 100 {
		t.Fatalf("read only %d function words from the product source", len(productWords))
	}
	for _, w := range productWords {
		if !stopwords()[queryexpand.Fold(w)] {
			t.Errorf("product function word %q is not in the measured list", w)
		}
		if !queryexpand.IsFunctionWord(w) {
			t.Errorf("product source lists %q but IsFunctionWord rejects it", w)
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
	// The comparison must cover most of the queries: if the list were cut so far
	// that most queries are skipped, the parity check would be hollow.
	if compared*10 < len(queries)*9 {
		t.Fatalf("only %d of %d queries compared (need at least 90 %%): the reviewed list drifted too far from the measured one", compared, len(queries))
	}
}

// productFunctionWords reads the words of functionWordText from the product's
// source file (the list is unexported).
func productFunctionWords(t *testing.T) []string {
	t.Helper()
	src, err := os.ReadFile(filepath.Join("..", "queryexpand", "clean.go"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	i := strings.Index(text, "const functionWordText = `")
	if i < 0 {
		t.Fatal("functionWordText not found in clean.go")
	}
	text = text[i+len("const functionWordText = `"):]
	j := strings.Index(text, "`")
	if j < 0 {
		t.Fatal("functionWordText is not terminated")
	}
	return strings.Fields(text[:j])
}
