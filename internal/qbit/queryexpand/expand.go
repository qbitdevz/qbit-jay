package queryexpand

import (
	_ "embed"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// vocabText is the curated Spanish to English software-development vocabulary,
// one entry per line, "spanish words=english alternative;english alternative".
// The Spanish side is singular, accents optional (it is folded and stemmed the
// way a query is). A multi-word Spanish side is an idiom translated as a unit;
// an English alternative with several words means all of them. It is exactly
// the table measured in the M4.1 evaluation (docs/qbit/BASELINE.md); TestVocab
// pins its hash, so editing it is a deliberate act that needs a new measurement.
//
//go:embed vocab_es_en.txt
var vocabText string

var (
	vocabOnce sync.Once
	vocab     map[string][][]string // stemmed Spanish key -> English alternatives, each a list of words
	vocabMax  int                   // longest key, in words
)

var esSuffixes = []string{"amientos", "amiento", "imientos", "imiento", "aciones", "acion", "iciones", "icion", "ciones", "cion",
	"siones", "sion", "adores", "adoras", "adora", "ador", "mente", "idades", "idad", "ables", "able", "ibles", "ible",
	"ando", "iendo", "ados", "adas", "ado", "ada", "idos", "idas", "ido", "ida", "ar", "er", "ir", "os", "as", "es", "s", "o", "a", "e"}

var enSuffixes = []string{"ations", "ation", "ings", "ing", "ied", "ies", "ers", "ed", "er", "es", "ly", "s", "y", "e"}

func stripSuffix(w string, suffixes []string) string {
	for _, suf := range suffixes {
		if strings.HasSuffix(w, suf) && utf8.RuneCountInString(w)-len(suf) >= 4 {
			return strings.TrimSuffix(w, suf)
		}
	}
	return w
}

func wordLike(w string) bool {
	for _, r := range w {
		if !unicode.IsLetter(r) {
			return false
		}
	}
	return true
}

func esStem(w string) string {
	if !wordLike(w) {
		return w
	}
	return stripSuffix(w, esSuffixes)
}

func enStem(w string) string {
	if !wordLike(w) {
		return w
	}
	return stripSuffix(w, enSuffixes)
}

// stemTerm is the shorter of the two stems: a prefix of the folded word, never
// under four letters, so it is a substring of the word and of its inflections,
// which is what the trigram index matches.
func stemTerm(w string) string {
	a, b := esStem(w), enStem(w)
	if utf8.RuneCountInString(b) < utf8.RuneCountInString(a) {
		return b
	}
	return a
}

// tokenize splits on whitespace, trims everything that is not a letter or a
// digit from both ends of each word, and folds case and accents.
func tokenize(query string) []string {
	var out []string
	for _, f := range strings.Fields(query) {
		f = strings.TrimFunc(f, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
		if f != "" {
			out = append(out, Fold(f))
		}
	}
	return out
}

func loadVocab() {
	vocabOnce.Do(func() {
		vocab = map[string][][]string{}
		for _, line := range strings.Split(vocabText, "\n") {
			es, en, ok := strings.Cut(strings.TrimSpace(line), "=")
			if !ok {
				continue
			}
			var key []string
			for _, t := range tokenize(es) {
				if !functionWords()[t] {
					key = append(key, esStem(t))
				}
			}
			if len(key) == 0 {
				continue
			}
			var alts [][]string
			for _, alt := range strings.Split(en, ";") {
				if ws := strings.Fields(Fold(alt)); len(ws) > 0 {
					alts = append(alts, ws)
				}
			}
			k := strings.Join(key, " ")
			vocab[k] = append(vocab[k], alts...)
			vocabMax = max(vocabMax, len(key))
		}
	})
}

// concept is one query idea: alternatives joined by OR, each alternative a
// list of phrases joined by AND. The first alternative is the original words.
type concept struct{ alts [][]string }

// Plan is a query rewritten for expansion.
type Plan struct{ concepts []concept }

func uniq(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// Expand drops function words, stems the remaining words and adds the English
// alternatives of the vocabulary to each of them. ok is false when the query
// cannot be rewritten safely and must be left to the plain search: nothing is
// left after the function words, or a word is shorter than three letters (the
// trigram index cannot answer it).
func Expand(query string) (p Plan, ok bool) {
	loadVocab()
	var toks []string
	for _, t := range tokenize(query) {
		if !functionWords()[t] {
			toks = append(toks, t)
		}
	}
	if len(toks) == 0 {
		return Plan{}, false
	}
	for i := 0; i < len(toks); {
		n := 1
		var english [][]string
		for l := min(vocabMax, len(toks)-i); l >= 1; l-- {
			parts := make([]string, l)
			for j := range l {
				parts[j] = esStem(toks[i+j])
			}
			if alts, hit := vocab[strings.Join(parts, " ")]; hit {
				n, english = l, alts
				break
			}
		}
		orig := make([]string, n)
		for j := range n {
			orig[j] = stemTerm(toks[i+j])
			if utf8.RuneCountInString(orig[j]) < 3 {
				return Plan{}, false
			}
		}
		c := concept{alts: [][]string{uniq(orig)}}
		for _, alt := range english {
			var words []string
			for _, w := range alt {
				if utf8.RuneCountInString(w) >= 3 {
					words = append(words, stemTerm(w))
				}
			}
			if words = uniq(words); len(words) > 0 {
				c.alts = append(c.alts, words)
			}
		}
		p.concepts = append(p.concepts, c)
		i += n
	}
	return p, true
}

// Translated reports whether the vocabulary added an English alternative to at
// least one word. A plan without one only stems the words of the query.
func (p Plan) Translated() bool {
	for _, c := range p.concepts {
		if len(c.alts) > 1 {
			return true
		}
	}
	return false
}

func quote(w string) string { return `"` + strings.ReplaceAll(w, `"`, `""`) + `"` }

// All is the FTS5 expression of match_mode "all": every concept must match,
// through any of its alternatives.
func (p Plan) All() string {
	parts := make([]string, len(p.concepts))
	for i, c := range p.concepts {
		alts := make([]string, len(c.alts))
		for j, a := range c.alts {
			q := make([]string, len(a))
			for k, w := range a {
				q[k] = quote(w)
			}
			alts[j] = strings.Join(q, " AND ")
			if len(q) > 1 {
				alts[j] = "(" + alts[j] + ")"
			}
		}
		parts[i] = strings.Join(alts, " OR ")
		if len(alts) > 1 {
			parts[i] = "(" + parts[i] + ")"
		}
	}
	return strings.Join(parts, " AND ")
}

// Any is the FTS5 expression of match_mode "any": every phrase of every
// concept is an alternative.
func (p Plan) Any() string {
	var all []string
	for _, c := range p.concepts {
		for _, a := range c.alts {
			for _, w := range a {
				all = append(all, quote(w))
			}
		}
	}
	return strings.Join(uniq(all), " OR ")
}
