// Package queryexpand prepares mem_search queries (M4.1).
//
// Clean drops the words a memory is never expected to contain, Spanish and
// English function words ("de", "la", "para", "what", "did", "the"), and the
// punctuation around words. The store ANDs every query word as a quoted
// phrase, so a function word in the query is a word every result must
// contain; and any word shorter than three letters (most function words) sends
// the whole query to the recency-ordered LIKE scan instead of FTS5 with bm25.
//
// The package has no dependency on the store: it only maps strings to strings.
package queryexpand

import (
	"strings"
	"sync"
)

// functionWordText lists the function words, space separated. Accents and case
// are ignored when matching. It is the list measured in the M4.1 evaluation
// (docs/qbit/BASELINE.md); change it only with a new measurement.
const functionWordText = `
de del la las el los lo un una unos unas al en con por para sin sobre tras entre desde hasta hacia ante bajo
que qué cual cuál como cómo cuando cuándo donde dónde quien quién cuyo se su sus mi mis nuestro nuestra
y o u e ni pero sino mas aunque porque pues si ya muy mas más tambien también ese esa esto eso este esta estos estas
ser es fue fueron era son esta están estan hay ha han hemos fuimos hicimos decidimos descubrimos encontramos
the a an of for in on at to and or but with without what how did do does we our us you your i it its is are was were be been
about from by into onto over under after before when where who whom which that this these those why as than then there
have has had having can could should would will shall may might not no
`

var (
	functionOnce sync.Once
	functionSet  map[string]bool
)

func functionWords() map[string]bool {
	functionOnce.Do(func() {
		functionSet = map[string]bool{}
		for _, w := range strings.Fields(functionWordText) {
			functionSet[Fold(w)] = true
		}
	})
	return functionSet
}

var foldMap = map[rune]rune{'á': 'a', 'à': 'a', 'ä': 'a', 'â': 'a', 'é': 'e', 'è': 'e', 'ë': 'e', 'ê': 'e',
	'í': 'i', 'ì': 'i', 'ï': 'i', 'î': 'i', 'ó': 'o', 'ò': 'o', 'ö': 'o', 'ô': 'o', 'ú': 'u', 'ù': 'u', 'ü': 'u', 'û': 'u', 'ñ': 'n'}

// Fold lowercases s and removes the diacritics of Spanish text.
func Fold(s string) string {
	s = strings.ToLower(s)
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if f, ok := foldMap[r]; ok {
			r = f
		}
		b.WriteRune(r)
	}
	return b.String()
}

// IsFunctionWord reports whether w is a Spanish or English function word.
func IsFunctionWord(w string) bool { return functionWords()[Fold(w)] }

const (
	leadingPunct  = "¿¡([{\"'«"
	trailingPunct = "?!,;:)]}\"'».…"
)

// trimWord removes punctuation from both ends of a query word. Punctuation
// inside a word, and leading dots, plus signs and hashes (".env", "c++", "#12")
// are kept: they are part of technical words.
func trimWord(w string) string {
	w = strings.TrimLeft(w, leadingPunct)
	return strings.TrimRight(w, trailingPunct)
}

// Clean returns the query without function words and without the punctuation
// around its words. A query that would be left empty is returned unchanged,
// and so is a query with nothing to clean (whitespace aside), so the search
// of such a query does not change at all.
func Clean(query string) string {
	fields := strings.Fields(query)
	kept := fields[:0:0]
	for _, f := range fields {
		w := trimWord(f)
		if w == "" || IsFunctionWord(w) {
			continue
		}
		kept = append(kept, w)
	}
	if len(kept) == 0 {
		return query
	}
	return strings.Join(kept, " ")
}
