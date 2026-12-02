package queryexpand

import "testing"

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
