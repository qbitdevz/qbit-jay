package queryexpand

import (
	"strings"
	"testing"
	"time"
)

func TestClean(t *testing.T) {
	cases := []struct{ in, want string }{
		// Function words are dropped, in both languages.
		{"what did we decide about the exponential backoff", "decide exponential backoff"},
		{"cómo se corrigió el problema de reintentos con espera exponencial", "corrigió problema reintentos espera exponencial"},
		// Accents do not matter for the match, case does not either.
		{"QUÉ decidimos sobre la caché", "decidimos caché"},
		// Punctuation around a word goes; punctuation inside it stays.
		{"¿Cómo funciona el cursor de paginación?", "funciona cursor paginación"},
		{"node.js, billing-api; (n+1)", "node.js billing-api n+1"},
		{"deploy.", "deploy"},
		// Short words that are not function words stay (the store answers
		// them with its substring fallback).
		{"go db pool", "go db pool"},
		{"ro", "ro"},
		// A query made only of function words or punctuation is left alone.
		{"de la", "de la"},
		{"what is the", "what is the"},
		{"?", "?"},
		{"", ""},
		// Nothing to clean: the same words, in the same order, joined by single spaces.
		{"auth compliance session", "auth compliance session"},
		{"  auth   session ", "auth session"}, // only the spacing is normalised
		// Negations and modal or content words are kept: they change the question.
		{"not found", "not found"},
		{"no results for the query", "no results query"},
		{"can I deploy without the flag", "can I deploy without flag"},
		{"errors over 100 ms", "errors over 100 ms"},
		{"sin conexión a la red", "sin conexión red"},
		{"nunca debe fallar", "nunca debe fallar"},
		{"will not work under load", "will not work under load"},
		// Brackets that belong to the word stay: calls, indexes, generics.
		{"f()", "f()"},
		{"call foo() twice", "call foo() twice"},
		{"arr[0], (see map[k])", "arr[0] see map[k]"},
		{"(foo)", "foo"},
		// A topic key keeps its slash.
		{"architecture/auth-model", "architecture/auth-model"},
	}
	for _, c := range cases {
		if got := Clean(c.in); got != c.want {
			t.Errorf("Clean(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestIsFunctionWord(t *testing.T) {
	for _, w := range []string{"de", "La", "QUÉ", "cómo", "the", "We", "in", "of", "para", "sobre", "did", "y", "o", "what", "with", "about"} {
		if !IsFunctionWord(w) {
			t.Errorf("%q should be a function word", w)
		}
	}
	// Negations, modals, auxiliaries that are also verbs, ordering and
	// comparison words, and single letters that can be a name are content.
	kept := []string{"no", "not", "never", "without", "cannot", "can", "could", "should", "would", "will", "shall", "may", "might", "must",
		"do", "does", "have", "has", "had", "over", "under", "before", "after", "i", "x", "sin", "nunca", "ni", "bajo", "más", "mas", "ya",
		"decidimos", "descubrimos", "encontramos", "hicimos", "fuimos"}
	for _, w := range append(kept, "go", "db", "cache", "caché", "retry", "reintentos", "ro", "") {
		if IsFunctionWord(w) {
			t.Errorf("%q should not be a function word", w)
		}
	}
}

// A long token of closing brackets must not cost quadratic time: the count of
// openers and closers is taken once.
func TestCleanLongBracketTokenIsFast(t *testing.T) {
	big := strings.Repeat(")", 100*1024)
	for name, in := range map[string]struct{ q, want string }{
		"only closers":        {"x " + big, "x"},
		"closers after word":  {"foo" + big, "foo"},
		"balanced then extra": {"f(" + big, "f()"},
		"openers kept":        {"f" + strings.Repeat("(", 50*1024) + big, "f" + strings.Repeat("(", 50*1024) + strings.Repeat(")", 50*1024)},
		"mixed trailing":      {"x" + strings.Repeat(")?", 50*1024), "x"},
	} {
		start := time.Now()
		got := Clean(in.q)
		if elapsed := time.Since(start); elapsed > 50*time.Millisecond {
			t.Errorf("%s: %v for %d bytes", name, elapsed, len(in.q))
		}
		if got != in.want {
			t.Errorf("%s: got %d bytes %.20q, want %d bytes %.20q", name, len(got), got, len(in.want), in.want)
		}
	}
}

// referenceTrimWord is the quadratic definition trimWord replaced: drop a
// trailing punctuation rune unless it is a closing bracket whose opener count
// in the word is at least its closer count.
func referenceTrimWord(w string) string {
	w = strings.TrimLeft(w, leadingPunct)
	pairs := map[rune]rune{')': '(', ']': '[', '}': '{'}
	for w != "" {
		r := []rune(w)
		last := r[len(r)-1]
		if !strings.ContainsRune(trailingPunct, last) {
			break
		}
		if opener, ok := pairs[last]; ok && strings.Count(w, string(opener)) >= strings.Count(w, string(last)) {
			break
		}
		w = string(r[:len(r)-1])
	}
	return w
}

// The linear trimWord gives the same words as the definition it replaced, so
// the output of Clean did not change for any query.
func TestTrimWordMatchesTheQuadraticDefinition(t *testing.T) {
	alphabet := []rune("()[]{}ab?!.,;:\"'»«¿¡#+-")
	state := uint64(0x9E3779B97F4A7C15)
	next := func(n int) int {
		state ^= state << 13
		state ^= state >> 7
		state ^= state << 17
		return int(state % uint64(n))
	}
	for i := 0; i < 50000; i++ {
		n := 1 + next(14)
		b := make([]rune, n)
		for j := range b {
			b[j] = alphabet[next(len(alphabet))]
		}
		w := string(b)
		if got, want := trimWord(w), referenceTrimWord(w); got != want {
			t.Fatalf("trimWord(%q) = %q, want %q", w, got, want)
		}
	}
}
