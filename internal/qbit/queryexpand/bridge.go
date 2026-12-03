package queryexpand

import (
	"strings"
	"sync"
	"unicode/utf8"
)

// Word is one distinct word of a text, prepared for comparing two memories that
// may be written in different languages (M9, T4).
//
// Stem is what the trigram index matches (the stem of the word in either
// language, the shorter one). Forms are the spellings a twin may share with it:
// Stem and the Spanish stem of the vocabulary. Other are the stems the word
// translates to through the vocabulary of the M4.1 expansion: the English
// equivalents of a Spanish word, the Spanish words that list an English one.
// Other is empty for a word the vocabulary does not know, a number, an
// identifier.
type Word struct {
	Stem  string
	Forms []string
	Other []string
}

var (
	reverseOnce sync.Once
	reverse     map[string][]string // English stem -> Spanish vocabulary keys, single words only
)

// loadReverse inverts the single-word entries of the vocabulary once. The
// vocabulary itself is not touched: TestVocab pins it.
func loadReverse() {
	loadVocab()
	reverseOnce.Do(func() {
		reverse = map[string][]string{}
		for key, alts := range vocab {
			if strings.Contains(key, " ") {
				continue
			}
			for _, alt := range alts {
				if len(alt) != 1 {
					continue
				}
				en := stemTerm(alt[0])
				reverse[en] = append(reverse[en], key)
			}
		}
	})
}

// Words returns the distinct words of text in order of appearance, read the way
// a query is: case and accents folded, the punctuation around a word trimmed,
// function words dropped, every other word stemmed. A word whose stem has under
// three letters is kept only when it holds a digit ("50", "v2" count; "a" does
// not). A stem appears once.
func Words(text string) []Word {
	loadReverse()
	var out []Word
	seen := map[string]bool{}
	for _, t := range tokenize(text) {
		if functionWords()[t] {
			continue
		}
		stem := stemTerm(t)
		if utf8.RuneCountInString(stem) < 3 && !hasDigit(stem) {
			continue
		}
		if seen[stem] {
			continue
		}
		seen[stem] = true
		w := Word{Stem: stem, Forms: []string{stem}}
		if wordLike(t) {
			es := esStem(t)
			if es != stem {
				w.Forms = append(w.Forms, es)
			}
			for _, alt := range vocab[es] {
				for _, a := range alt {
					if s := stemTerm(a); utf8.RuneCountInString(s) >= 3 {
						w.Other = append(w.Other, s)
					}
				}
			}
			w.Other = append(w.Other, reverse[stem]...)
			w.Other = uniq(w.Other)
		}
		out = append(out, w)
	}
	return out
}

func hasDigit(s string) bool {
	for _, r := range s {
		if r >= '0' && r <= '9' {
			return true
		}
	}
	return false
}
