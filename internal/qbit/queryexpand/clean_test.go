package queryexpand

import "testing"

func TestClean(t *testing.T) {
	cases := []struct{ in, want string }{
		// Function words are dropped, in both languages.
		{"what did we decide about the exponential backoff", "decide exponential backoff"},
		{"cómo se corrigió el problema de reintentos con espera exponencial", "corrigió problema reintentos espera exponencial"},
		// Accents do not matter for the match, case does not either.
		{"QUÉ decidimos sobre la caché", "caché"},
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
		// Nothing to clean: returned unchanged, spacing included.
		{"auth compliance session", "auth compliance session"},
		{"  auth   session ", "auth session"},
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
	for _, w := range []string{"de", "La", "QUÉ", "cómo", "the", "We", "in", "of", "para", "sobre"} {
		if !IsFunctionWord(w) {
			t.Errorf("%q should be a function word", w)
		}
	}
	for _, w := range []string{"go", "db", "cache", "caché", "retry", "reintentos", "ro", ""} {
		if IsFunctionWord(w) {
			t.Errorf("%q should not be a function word", w)
		}
	}
}
