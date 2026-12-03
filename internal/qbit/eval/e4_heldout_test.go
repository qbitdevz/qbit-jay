//go:build eval

package eval

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func e4SamplePairs() []E4Pair {
	return []E4Pair{
		{ID: "p1", Project: "alpha", Lang: "en", Relation: PairSame,
			First:  E4PairSave{Title: "Use WAL mode", Content: "We switched the db to WAL mode, 5 s busy timeout.", Keep: []string{"WAL mode", "5 s busy timeout"}},
			Second: E4PairSave{Title: "Database journal is WAL", Content: "The db journal is WAL now with a 5 s busy timeout.", Keep: []string{"WAL", "5 s busy timeout"}}},
		{ID: "p2", Project: "beta", Scope: "personal", Lang: "es", Relation: PairUpdate, Note: "valor cambiado",
			First:  E4PairSave{Title: "Límite 10", Content: "El límite de subida es 10 MB.", Keep: []string{"10 MB"}},
			Second: E4PairSave{Title: "Límite 25", Content: "El límite de subida es 25 MB.", Keep: []string{"25 MB"}}},
		{ID: "p3", Project: "alpha", Lang: "en", Relation: PairDifferent,
			First:  E4PairSave{Title: "Retry payments webhook", Content: "Payments webhook retries 3 times.", Keep: []string{"3 times"}},
			Second: E4PairSave{Title: "Retry invoices webhook", Content: "Invoices webhook retries 7 times.", Keep: []string{"7 times"}}},
	}
}

func e4WriteFixture(t *testing.T, pairs []E4Pair, pin bool) string {
	t.Helper()
	f := E4HeldoutFile{Heldout: true, Pairs: pairs}
	if pin {
		f.Fingerprint = E4PairsFingerprint(pairs)
	}
	data, _ := json.Marshal(f)
	p := filepath.Join(t.TempDir(), "h.json")
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestE4HeldoutConversion(t *testing.T) {
	st, _, err := LoadE4Heldout(e4WriteFixture(t, e4SamplePairs(), true))
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Saves) != 6 || len(st.Groups) != 4 || st.Possible() != 2 {
		t.Fatalf("saves %d, groups %d, possible %d", len(st.Saves), len(st.Groups), st.Possible())
	}
	// Firsts first, seconds after, in file order.
	for i, want := range []string{"Use WAL mode", "Límite 10", "Retry payments webhook", "Database journal is WAL", "Límite 25", "Retry invoices webhook"} {
		if st.Saves[i].Title != want {
			t.Errorf("save %d is %q, want %q", i, st.Saves[i].Title, want)
		}
	}
	if st.Saves[0].Group != st.Saves[3].Group || st.Saves[1].Group != st.Saves[4].Group || st.Saves[2].Group == st.Saves[5].Group {
		t.Error("ground truth groups are wrong")
	}
	if got := st.Groups[st.Saves[4].Group].Final; len(got) != 1 || got[0] != "25 MB" {
		t.Errorf("an update must keep the second facts, got %v", got)
	}
	if st.Saves[1].Scope != "personal" || st.Saves[0].Type != "decision" {
		t.Errorf("defaults: %+v", st.Saves[0])
	}
}

func TestE4HeldoutRejectsBadFixtures(t *testing.T) {
	mut := func(f func(p []E4Pair)) []E4Pair {
		p := e4SamplePairs()
		f(p)
		return p
	}
	cases := map[string][]E4Pair{
		"relation":       mut(func(p []E4Pair) { p[0].Relation = "maybe" }),
		"lang":           mut(func(p []E4Pair) { p[0].Lang = "fr" }),
		"keep missing":   mut(func(p []E4Pair) { p[0].First.Keep = nil }),
		"keep not in":    mut(func(p []E4Pair) { p[0].First.Keep = []string{"nowhere"} }),
		"empty title":    mut(func(p []E4Pair) { p[1].Second.Title = " " }),
		"repeated id":    mut(func(p []E4Pair) { p[1].ID = "p1" }),
		"scope":          mut(func(p []E4Pair) { p[1].Scope = "team" }),
		"same text diff": mut(func(p []E4Pair) { p[2].Second = p[2].First }),
	}
	for name, pairs := range cases {
		if _, _, err := LoadE4Heldout(e4WriteFixture(t, pairs, true)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, _, err := LoadE4Heldout(e4WriteFixture(t, e4SamplePairs(), false)); err == nil || !strings.Contains(err.Error(), "fingerprint") {
		t.Errorf("an unpinned set must be refused, got %v", err)
	}
	p := e4WriteFixture(t, e4SamplePairs(), true)
	data, _ := os.ReadFile(p)
	if err := os.WriteFile(p, []byte(strings.Replace(string(data), "WAL mode", "WAL mode!", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadE4Heldout(p); err == nil {
		t.Error("an edited set was accepted")
	}
	// Unknown fields are a typo in the authoring, not something to ignore.
	if err := os.WriteFile(p, []byte(`{"pairs":[],"unexpected":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadE4Heldout(p); err == nil {
		t.Error("an unknown field was accepted")
	}
}

// The committed fixture loads and is pinned: the loader checks the
// fingerprint, so an edited pair fails here (a changed set is a new set).
func TestE4HeldoutFixtureLoads(t *testing.T) {
	st, f, err := LoadE4Heldout(filepath.Join("testdata", "e4_heldout.json"))
	if err != nil {
		t.Fatal(err)
	}
	if st == nil && len(f.Pairs) != 0 {
		t.Fatal("pairs without a stream")
	}
}

// The authored set keeps its composition (150 pairs: 60 same, 30 update, 60
// different, both languages). The pairs themselves are pinned by the
// fingerprint; this only guards the counts the README documents.
func TestE4HeldoutComposition(t *testing.T) {
	_, f, err := LoadE4Heldout(filepath.Join("testdata", "e4_heldout.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Pairs) == 0 {
		t.Skip("held-out set not authored yet")
	}
	rel := map[string]int{}
	lang := map[string]int{}
	for _, p := range f.Pairs {
		rel[p.Relation]++
		lang[p.Lang]++
	}
	if len(f.Pairs) != 150 || rel[PairSame] != 60 || rel[PairUpdate] != 30 || rel[PairDifferent] != 60 {
		t.Errorf("composition changed: %d pairs, %v", len(f.Pairs), rel)
	}
	if lang["en"] == 0 || lang["es"] == 0 {
		t.Errorf("both languages are required: %v", lang)
	}
}

// TestE4HeldoutFingerprint prints the fingerprint to pin into the fixture.
func TestE4HeldoutFingerprint(t *testing.T) {
	if os.Getenv("QBIT_JAY_E4_PRINT_FINGERPRINT") != "1" {
		t.Skip("set QBIT_JAY_E4_PRINT_FINGERPRINT=1")
	}
	data, err := os.ReadFile(filepath.Join("testdata", "e4_heldout.json"))
	if err != nil {
		t.Fatal(err)
	}
	var f E4HeldoutFile
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	fmt.Printf("fingerprint: %s (%d pairs)\n", E4PairsFingerprint(f.Pairs), len(f.Pairs))
}

// TestE4Heldout replays the held-out set; it skips while the fixture is empty.
func TestE4Heldout(t *testing.T) {
	st, _, err := LoadE4Heldout(filepath.Join("testdata", "e4_heldout.json"))
	if err != nil {
		t.Fatal(err)
	}
	if st == nil {
		t.Skip("testdata/e4_heldout.json has no pairs yet")
	}
	root := e4Env(t)
	res, err := RunE4(st, root, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Errors != 0 {
		t.Fatalf("%d saves failed, first: %s", res.Errors, res.FirstError)
	}
	res.Print(os.Stdout)
}
