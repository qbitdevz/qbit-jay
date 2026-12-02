//go:build eval

package eval

import (
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// M4.1 experiment: local query expansion. Nothing here is a product change; it
// lives in the eval package (build tag eval) so the options can be measured
// before one is built.
//
// The store indexes with `trigram remove_diacritics 1` and `mem_search` ANDs
// every query word as a quoted phrase, so a phrase matches any text that
// contains it as a substring, accents and case ignored. That shapes the
// pieces: accent folding is already done by the index (the folding here only
// serves table lookup and stopwords), "stemming" means shortening a query word
// to a prefix that still matches its inflections, and a stopword in the query
// (the Spanish "de", "la", "para", the English "what", "did") is a word every
// target must contain, so removing them is the first lever.

// ExpandOpts selects the pieces of the local expansion, for ablation.
type ExpandOpts struct {
	Stopwords bool // drop Spanish and English function words
	Stem      bool // shorten words to a prefix matching their inflections
	Table     bool // add English equivalents from the vocabulary table
	WordsOnly bool // with Table: single-word entries only, no idioms
}

// Full is every piece on.
var Full = ExpandOpts{Stopwords: true, Stem: true, Table: true}

// concept is one query idea: alternatives joined by OR, each alternative a
// list of phrases joined by AND. The first alternative is the original term(s).
type concept struct {
	alts [][]string
}

const stopwordText = `
de del la las el los lo un una unos unas al en con por para sin sobre tras entre desde hasta hacia ante bajo
que qué cual cuál como cómo cuando cuándo donde dónde quien quién cuyo se su sus mi mis nuestro nuestra
y o u e ni pero sino mas aunque porque pues si ya muy mas más tambien también ese esa esto eso este esta estos estas
ser es fue fueron era son esta están estan hay ha han hemos fuimos hicimos decidimos descubrimos encontramos
the a an of for in on at to and or but with without what how did do does we our us you your i it its is are was were be been
about from by into onto over under after before when where who whom which that this these those why as than then there
have has had having can could should would will shall may might not no
`

var (
	stopOnce sync.Once
	stopSet  map[string]bool
	vocabMu  sync.Once
	vocab    map[string][][]string // stemmed Spanish key -> English alternatives (each a list of words)
	vocabMax int                   // longest key, in words
)

func stopwords() map[string]bool {
	stopOnce.Do(func() {
		stopSet = map[string]bool{}
		for _, w := range strings.Fields(stopwordText) {
			stopSet[foldAccents(strings.ToLower(w))] = true
		}
	})
	return stopSet
}

var foldMap = map[rune]rune{'á': 'a', 'à': 'a', 'ä': 'a', 'â': 'a', 'é': 'e', 'è': 'e', 'ë': 'e', 'ê': 'e',
	'í': 'i', 'ì': 'i', 'ï': 'i', 'î': 'i', 'ó': 'o', 'ò': 'o', 'ö': 'o', 'ô': 'o', 'ú': 'u', 'ù': 'u', 'ü': 'u', 'û': 'u', 'ñ': 'n'}

// foldAccents lowercases and removes the diacritics of Spanish text.
func foldAccents(s string) string {
	s = strings.ToLower(s)
	var b strings.Builder
	for _, r := range s {
		if f, ok := foldMap[r]; ok {
			r = f
		}
		b.WriteRune(r)
	}
	return b.String()
}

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

// esStem and enStem return a prefix of the folded word, never shorter than
// four runes, so the stem is a substring of the word and of its inflections.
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

// stemTerm is the shorter of the two stems: the most permissive prefix.
func stemTerm(w string) string {
	a, b := esStem(w), enStem(w)
	if utf8.RuneCountInString(b) < utf8.RuneCountInString(a) {
		return b
	}
	return a
}

// tokenize splits the query on whitespace, trims punctuation from both ends of
// every word (the store keeps "¿cómo" with its question mark and the quoted
// phrase then matches nothing) and folds case and accents.
func tokenize(query string) []string {
	var out []string
	for _, f := range strings.Fields(query) {
		f = strings.TrimFunc(f, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
		if f == "" {
			continue
		}
		out = append(out, foldAccents(f))
	}
	return out
}

func loadVocab() {
	vocabMu.Do(func() {
		vocab = map[string][][]string{}
		for _, line := range strings.Split(m41VocabText, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			es, en, ok := strings.Cut(line, "=")
			if !ok {
				continue
			}
			var key []string
			for _, t := range tokenize(es) {
				if stopwords()[t] {
					continue
				}
				key = append(key, esStem(t))
			}
			if len(key) == 0 {
				continue
			}
			var alts [][]string
			for _, alt := range strings.Split(en, ";") {
				if ws := strings.Fields(foldAccents(alt)); len(ws) > 0 {
					alts = append(alts, ws)
				}
			}
			k := strings.Join(key, " ")
			vocab[k] = append(vocab[k], alts...)
			vocabMax = max(vocabMax, len(key))
		}
	})
}

// VocabSize is the number of distinct Spanish entries of the table.
func VocabSize() int {
	loadVocab()
	return len(vocab)
}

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

// Plan turns a query into concepts. ok is false when the query cannot be
// rewritten safely and must go to the store untouched: nothing is left after
// the stopwords, or a word is shorter than three letters (the store sends such
// queries down its LIKE path, which this experiment does not reproduce).
func (o ExpandOpts) Plan(query string) (cs []concept, ok bool) {
	loadVocab()
	var toks []string
	for _, t := range tokenize(query) {
		if o.Stopwords && stopwords()[t] {
			continue
		}
		toks = append(toks, t)
	}
	if len(toks) == 0 {
		return nil, false
	}
	prep := func(t string) string {
		if o.Stem {
			return stemTerm(t)
		}
		return t
	}
	for i := 0; i < len(toks); {
		n := 1
		var english [][]string
		if o.Table {
			maxLen := vocabMax
			if o.WordsOnly {
				maxLen = 1
			}
			for l := min(maxLen, len(toks)-i); l >= 1; l-- {
				keyParts := make([]string, l)
				for j := range l {
					keyParts[j] = esStem(toks[i+j])
				}
				if alts, hit := vocab[strings.Join(keyParts, " ")]; hit {
					n, english = l, alts
					break
				}
			}
		}
		orig := make([]string, n)
		for j := range n {
			orig[j] = prep(toks[i+j])
			if utf8.RuneCountInString(orig[j]) < 3 {
				return nil, false
			}
		}
		c := concept{alts: [][]string{uniq(orig)}}
		for _, alt := range english {
			var words []string
			for _, w := range alt {
				if utf8.RuneCountInString(w) < 3 {
					continue
				}
				words = append(words, prep(w))
			}
			if words = uniq(words); len(words) > 0 {
				c.alts = append(c.alts, words)
			}
		}
		cs = append(cs, c)
		i += n
	}
	return cs, true
}

func quote(p string) string { return `"` + strings.ReplaceAll(p, `"`, `""`) + `"` }

// RenderAll is the FTS5 expression of match_mode "all": every concept must
// match, through any of its alternatives.
func RenderAll(cs []concept) string {
	parts := make([]string, len(cs))
	for i, c := range cs {
		alts := make([]string, len(c.alts))
		for j, a := range c.alts {
			q := make([]string, len(a))
			for k, p := range a {
				q[k] = quote(p)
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

// RenderAny is the FTS5 expression of match_mode "any": every phrase of every
// concept is an alternative.
func RenderAny(cs []concept) string {
	var all []string
	for _, c := range cs {
		for _, a := range c.alts {
			for _, p := range a {
				all = append(all, quote(p))
			}
		}
	}
	return strings.Join(uniq(all), " OR ")
}

// PlainAll and PlainAny are what the store builds today (sanitizeFTS and
// sanitizeFTSCandidates), for the equivalence check of the experiment's SQL.
func PlainAll(query string) string {
	words := strings.Fields(query)
	for i, w := range words {
		w = strings.ReplaceAll(strings.Trim(w, `"`), `"`, `""`)
		words[i] = `"` + w + `"`
	}
	return strings.Join(words, " ")
}

func PlainAny(query string) string {
	var q []string
	for _, w := range strings.Fields(query) {
		if w = strings.Trim(w, `"`); w != "" {
			q = append(q, `"`+strings.ReplaceAll(w, `"`, `""`)+`"`)
		}
	}
	return strings.Join(q, " OR ")
}

// HasShortTerm is the store's trigger for its LIKE path.
func HasShortTerm(query string) bool {
	for _, t := range strings.Fields(query) {
		if t = strings.Trim(t, `"`); t != "" && utf8.RuneCountInString(t) < 3 {
			return true
		}
	}
	return false
}
