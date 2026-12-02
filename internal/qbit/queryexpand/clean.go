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
	"unicode/utf8"
)

// functionWordText lists the function words, space separated: articles,
// prepositions, conjunctions, pronouns, interrogatives and the auxiliaries that
// only carry tense. Accents and case are ignored when matching.
//
// Words that change what is asked are NOT here, in either language: negations
// (no, not, without, never, sin, nunca, ni), modals and auxiliaries that are
// also verbs (can, may, will, do, have), ordering and comparison words (before,
// after, over, under, bajo, más), single letters that can be a name (i), and
// the narrative verbs of "what did we decide" (decidimos, descubrimos). "not
// found" must stay "not found". The M4.1 evaluation measured a longer list
// (docs/qbit/BASELINE.md); the shorter one was re-measured.
const functionWordText = `
de del la las el los lo un una unos unas al en con por para sobre tras entre desde hasta hacia ante
que qué cual cuál como cómo cuando cuándo donde dónde quien quién cuyo se su sus mi mis nuestro nuestra
y o u e pero sino aunque porque pues si muy tambien también ese esa esto eso este esta estos estas
ser es fue fueron era son están estan hay ha han hemos
the a an of for in on at to and or but with what how did we our us you your it its is are was were be been
about from by into onto when where who whom which that this these those why as than then there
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
// inside a word, leading dots, plus signs and hashes (".env", "c++", "#12"), and
// a closing bracket that has its opener in the word ("f()", "arr[0]", "map[k]") are
// kept: they are part of technical words.
func trimWord(w string) string {
	w = strings.TrimLeft(w, leadingPunct)
	// Count the brackets once; a trailing closer is dropped while the word has
	// more closers than openers of its kind. Linear in the length of the word.
	var open, closed [3]int
	for _, r := range w {
		if i := strings.IndexRune(brackets, r); i >= 0 {
			if i < 3 {
				open[i]++
			} else {
				closed[i-3]++
			}
		}
	}
	for w != "" {
		last, size := utf8.DecodeLastRuneInString(w)
		if !strings.ContainsRune(trailingPunct, last) {
			break
		}
		if i := strings.IndexRune(brackets, last); i >= 3 { // a closing bracket
			if open[i-3] >= closed[i-3] {
				break // it has its opener in the word: part of the word
			}
			closed[i-3]--
		}
		w = w[:len(w)-size]
	}
	return w
}

// brackets lists the openers then their closers, in the same order.
const brackets = "([{)]}"

// Clean returns the query without function words and without the punctuation
// around its words, its remaining words joined by single spaces. A query that
// would be left empty is returned unchanged. A query with nothing to clean
// comes back with the same words in the same order and only its whitespace
// normalised, which the search treats exactly like the original.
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
