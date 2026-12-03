//go:build eval

package eval

// Second E4 held-out set (M9 T4, S4): testdata/e4_heldout2.json. It reuses the
// loader of the first set (LoadE4Heldout takes a path) and pins the pairs by
// fingerprint and the composition the authoring rules ask for. Authorship and
// rules: testdata/README.md, section "e4_heldout2.json".

import (
	"os"
	"path/filepath"
	"sort"
	"testing"
)

// e4Heldout2Fingerprint is E4PairsFingerprint of the 150 pairs. A changed
// pair is a new held-out set, not an edit: never just update this constant.
const e4Heldout2Fingerprint = "312e3d7bc3ca64d0e93d1cc112d2891cfb4d5c2f6e92f570b892d1a667f62864"

const e4Heldout2Path = "e4_heldout2.json"

// e4Heldout2Translated lists the `same` pairs whose second save is the first
// one translated (en to es, or es to en).
var e4Heldout2Translated = []string{
	"g003", "g006", "g009", "g022", "g023", "g024", "g027", "g030", "g034", "g042",
	"g046", "g048", "g050", "g052", "g054", "g057", "g058", "g059", "g060",
}

func TestE4Heldout2Fingerprint(t *testing.T) {
	_, f, err := LoadE4Heldout(filepath.Join("testdata", e4Heldout2Path))
	if os.Getenv("QBIT_JAY_E4_PRINT_FINGERPRINT") == "1" && f != nil {
		t.Logf("fingerprint of %s: %s", e4Heldout2Path, E4PairsFingerprint(f.Pairs))
	}
	if f == nil {
		t.Fatalf("cannot read the set: %v", err)
	}
	if got := E4PairsFingerprint(f.Pairs); got != e4Heldout2Fingerprint {
		t.Fatalf("pairs fingerprint %s, pinned %s: a changed set is a new held-out set", got, e4Heldout2Fingerprint)
	}
	if f.Fingerprint != e4Heldout2Fingerprint {
		t.Fatalf("file fingerprint %q, pinned %q", f.Fingerprint, e4Heldout2Fingerprint)
	}
}

func TestE4Heldout2Loads(t *testing.T) {
	st, f, err := LoadE4Heldout(filepath.Join("testdata", e4Heldout2Path))
	if err != nil {
		t.Fatal(err)
	}
	if st == nil || !f.Heldout {
		t.Fatal("the set is empty or not marked heldout")
	}
	// Every pair has two saves in the stream; same and update pairs share a
	// group, a different pair makes two groups.
	if len(st.Saves) != 2*len(f.Pairs) {
		t.Fatalf("saves = %d, want %d", len(st.Saves), 2*len(f.Pairs))
	}
	if want := 90 + 2*60; len(st.Groups) != want {
		t.Fatalf("groups = %d, want %d (90 same/update + 2x60 different)", len(st.Groups), want)
	}
}

func TestE4Heldout2Composition(t *testing.T) {
	_, f, err := LoadE4Heldout(filepath.Join("testdata", e4Heldout2Path))
	if err != nil {
		t.Fatal(err)
	}
	rel := map[string]int{}
	lang := map[string]int{}
	proj := map[string]int{}
	personal, withKey := 0, 0
	diffKeysDifferent := 0
	for _, p := range f.Pairs {
		rel[p.Relation]++
		lang[p.Lang]++
		proj[p.Project]++
		if p.Scope == "personal" {
			personal++
		}
		if p.First.TopicKey != "" || p.Second.TopicKey != "" {
			withKey++
		}
		if p.Relation == PairDifferent {
			if p.First.TopicKey != "" && p.First.TopicKey == p.Second.TopicKey {
				t.Errorf("%s: a different pair must not share a topic_key", p.ID)
			}
			if p.First.TopicKey != "" && p.Second.TopicKey != "" {
				diffKeysDifferent++
			}
		}
	}
	for r, want := range map[string]int{PairSame: 60, PairUpdate: 30, PairDifferent: 60} {
		if rel[r] != want {
			t.Errorf("relation %s = %d, want %d", r, rel[r], want)
		}
	}
	if len(proj) != 8 {
		t.Errorf("projects = %d, want 8: %v", len(proj), proj)
	}
	if lang["en"]+lang["es"] != 150 || lang["es"] < 40 {
		t.Errorf("languages = %v", lang)
	}
	if personal != 4 || withKey != 40 || diffKeysDifferent != 9 {
		t.Errorf("personal=%d withKey=%d differentKeyed=%d, want 4/40/9", personal, withKey, diffKeysDifferent)
	}

	// The translated pairs are exactly the listed ids, all `same`.
	byID := map[string]E4Pair{}
	for _, p := range f.Pairs {
		byID[p.ID] = p
	}
	if !sort.StringsAreSorted(e4Heldout2Translated) || len(e4Heldout2Translated) != 19 {
		t.Fatalf("translated list is not sorted or not 19 long")
	}
	for _, id := range e4Heldout2Translated {
		if byID[id].Relation != PairSame {
			t.Errorf("%s is listed as translated but is %q", id, byID[id].Relation)
		}
	}
}
