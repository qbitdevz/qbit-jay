package queryexpand

import (
	"slices"
	"testing"
)

func stemsOf(ws []Word) []string {
	out := make([]string, len(ws))
	for i, w := range ws {
		out[i] = w.Stem
	}
	return out
}

func find(ws []Word, stem string) (Word, bool) {
	for _, w := range ws {
		if w.Stem == stem {
			return w, true
		}
	}
	return Word{}, false
}

func TestWordsDropsFunctionWordsAndKeepsNumbersAndPaths(t *testing.T) {
	ws := Words("The retry limit of the export job is 5 attempts, see internal/export/job.go. El límite es 12.")
	stems := stemsOf(ws)
	for _, gone := range []string{"the", "of", "is", "el", "es"} {
		if slices.Contains(stems, gone) {
			t.Errorf("function word %q kept in %v", gone, stems)
		}
	}
	for _, kept := range []string{"5", "12", "internal/export/job.go"} {
		if !slices.Contains(stems, kept) {
			t.Errorf("%q dropped from %v", kept, stems)
		}
	}
	if len(ws) != len(slices.Compact(slices.Clone(stems))) {
		t.Errorf("a stem is repeated: %v", stems)
	}
}

func TestWordsStemsInflectionsToOneTerm(t *testing.T) {
	a, b := Words("retries"), Words("retry")
	if len(a) != 1 || len(b) != 1 || a[0].Stem != b[0].Stem {
		t.Fatalf("retries -> %v, retry -> %v", a, b)
	}
}

func TestWordsBridgeSpanishToEnglishAndBack(t *testing.T) {
	es, ok := find(Words("reintento"), "reintent")
	if !ok {
		// the stem is whatever stemTerm gives; look the word up by its bridge instead
		es = Words("reintento")[0]
	}
	if !slices.Contains(es.Other, stemTerm("retry")) {
		t.Errorf("reintento does not bridge to retry: %+v", es)
	}
	en := Words("retry")[0]
	if len(en.Other) == 0 {
		t.Fatalf("retry has no Spanish equivalent: %+v", en)
	}
	// the Spanish word of the vocabulary is one of the forms of the Spanish text
	spanish := Words("reintento")[0]
	found := false
	for _, o := range en.Other {
		if slices.Contains(spanish.Forms, o) {
			found = true
		}
	}
	if !found {
		t.Errorf("retry %v and reintento %v share no form", en.Other, spanish.Forms)
	}
}

func TestWordsUnknownWordsAndNumbersHaveNoBridge(t *testing.T) {
	for _, in := range []string{"kubernetes", "4755", "internal/auth/session.go"} {
		ws := Words(in)
		if len(ws) != 1 || len(ws[0].Other) != 0 {
			t.Errorf("%q -> %+v", in, ws)
		}
	}
}

func TestWordsShortWords(t *testing.T) {
	stems := stemsOf(Words("a go to db v2 74 ok"))
	for _, want := range []string{"v2", "74"} {
		if !slices.Contains(stems, want) {
			t.Errorf("%q dropped from %v", want, stems)
		}
	}
	for _, gone := range []string{"a", "go", "db", "ok"} {
		if slices.Contains(stems, gone) {
			t.Errorf("%q kept in %v", gone, stems)
		}
	}
}
