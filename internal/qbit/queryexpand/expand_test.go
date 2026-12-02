package queryexpand

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
)

// vocabSHA256 pins the vocabulary measured in M4.1 (commit 17d1f23). A change
// to the table needs a new measurement on a held-out set, then a new hash here.
const vocabSHA256 = "cdb0e43c97325a68ae9bf4601048e14003c6d092c380a49d8423fda6c4331871"

func TestVocabIsTheMeasuredOne(t *testing.T) {
	sum := sha256.Sum256([]byte(vocabText))
	if got := hex.EncodeToString(sum[:]); got != vocabSHA256 {
		t.Fatalf("vocabulary hash %s, pinned %s: the table changed without a new measurement", got, vocabSHA256)
	}
	loadVocab()
	if len(vocab) < 200 {
		t.Fatalf("vocabulary has %d entries", len(vocab))
	}
}

func TestExpand(t *testing.T) {
	for _, c := range []struct {
		in, all, any string
		ok           bool
	}{
		{"fix de la cola", `"fix" AND ("cola" OR "queu")`, `"fix" OR "cola" OR "queu"`, true},
		{"mensajes fallidos", `(("mensaj" AND "fall") OR ("dead" AND "lett") OR ("fail" AND "messag"))`, `"mensaj" OR "fall" OR "dead" OR "lett" OR "fail" OR "messag"`, true},
		{"de la el", "", "", false},      // nothing left
		{"go db pool", "", "", false},    // short words: the plain search answers them
		{"¿Cómo se hace?", "", "", true}, // "hace" is not in the table, still expandable
	} {
		p, ok := Expand(c.in)
		if ok != c.ok {
			t.Fatalf("Expand(%q) ok=%v, want %v", c.in, ok, c.ok)
		}
		if ok && c.all != "" {
			if got := p.All(); got != c.all {
				t.Errorf("All(%q) = %s, want %s", c.in, got, c.all)
			}
			if got := p.Any(); got != c.any {
				t.Errorf("Any(%q) = %s, want %s", c.in, got, c.any)
			}
		}
	}
}

func TestExpandKeepsOriginalFirstAndAddsEnglish(t *testing.T) {
	p, ok := Expand("la corrección del desfase de reloj")
	if !ok {
		t.Fatal("not expandable")
	}
	all := p.All()
	for _, want := range []string{`"correc"`, `"fix"`, `"clock"`, `"skew"`, `"desfas" AND "reloj"`} {
		if !strings.Contains(all, want) {
			t.Errorf("%s lacks %s", all, want)
		}
	}
	// The original words come before their alternatives in every concept.
	if i, j := strings.Index(all, `"correc"`), strings.Index(all, `"fix"`); i < 0 || j < i {
		t.Errorf("original word is not first: %s", all)
	}
}
