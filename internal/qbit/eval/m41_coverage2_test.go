//go:build eval

package eval

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// TestM41Heldout2Coverage lists the Spanish content words of the second
// held-out set's es→en queries that the vocabulary does not know.
func TestM41Heldout2Coverage(t *testing.T) {
	loadVocab()
	missed := map[string]int{}
	words := 0
	for _, q := range loadHeldout2(t).Queries {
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
	var ms []string
	covered := words
	for w, n := range missed {
		ms = append(ms, fmt.Sprintf("%s(%d)", w, n))
		covered -= n
	}
	slices.Sort(ms)
	fmt.Printf("heldout2 es→en: %d content words, covered %d (%.1f %%); not covered: %s\n", words, covered, 100*float64(covered)/float64(words), strings.Join(ms, " "))
}
