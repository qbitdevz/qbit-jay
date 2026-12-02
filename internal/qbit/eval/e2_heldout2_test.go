//go:build eval

package eval

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The second held-out query set (final validation of the Spanish→English
// vocabulary): same procedure as e2_heldout_test.go with another seed, and
// disjoint from both the E2 fixture and the first held-out set. See
// testdata/README.md ("e2_heldout2_queries.json").
const (
	heldout2Seed uint64 = 82082 // sampling seed (the corpus seed is DefaultSeed)

	// heldout2Fingerprint pins the fixture (see heldout2Hash). Changing the
	// queries means a new held-out set, not an edit.
	heldout2Fingerprint = "4b2116b75f89fa2dc9451582e2c3e44fd392ba037290a563f79df654870a3b4b"
)

var heldout2Path = filepath.Join("testdata", "e2_heldout2_queries.json")

// heldout2Sample draws the memories: non-ODD, outside the 150 memories of the
// E2 fixture and outside the memories of the first held-out set, shuffled with
// heldout2Seed. Same layout as heldoutSample (English first: cross, then same
// language; then Spanish).
func heldout2Sample(c *Corpus) (cross, sameEN, sameES []Memory) {
	used := map[string]bool{}
	c1, e1, s1 := heldoutSample(c)
	for _, grp := range [][]Memory{c1, e1, s1} {
		for _, m := range grp {
			used[m.Key] = true
		}
	}
	var en, es []Memory
	for _, m := range c.Memories[e2Memories:] {
		if m.ODD || used[m.Key] {
			continue
		}
		if m.Lang == "en" {
			en = append(en, m)
		} else {
			es = append(es, m)
		}
	}
	r := rand.New(rand.NewPCG(heldout2Seed, heldout2Seed^0x9E3779B97F4A7C15))
	r.Shuffle(len(en), func(i, j int) { en[i], en[j] = en[j], en[i] })
	r.Shuffle(len(es), func(i, j int) { es[i], es[j] = es[j], es[i] })
	return en[:heldoutCross], en[heldoutCross : heldoutCross+heldoutSameEN], es[:heldoutSameES]
}

// heldout2Hash hashes everything that defines the set.
func heldout2Hash(f *HeldoutFixture) string {
	h := sha256.New()
	fmt.Fprintf(h, "heldout2\x00%d\x00%d\x00%d\x00%s\x00", f.Seed, f.SamplingSeed, f.Memories, f.Fingerprint)
	for _, q := range f.Queries {
		fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\x00", q.Mem, q.Lang, q.Kind, q.Query)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// TestHeldout2Dump writes the sampled memories to read the queries from. Only
// for regenerating the fixture:
//
//	QBIT_JAY_HELDOUT2_DUMP=<file> go test -tags eval -run TestHeldout2Dump ./internal/qbit/eval/
func TestHeldout2Dump(t *testing.T) {
	path := os.Getenv("QBIT_JAY_HELDOUT2_DUMP")
	if path == "" {
		t.Skip("set QBIT_JAY_HELDOUT2_DUMP to a file path")
	}
	cross, sameEN, sameES := heldout2Sample(Generate(DefaultSeed, heldoutPopulation))
	var b strings.Builder
	for _, grp := range []struct {
		name string
		ms   []Memory
	}{{"cross", cross}, {"same-en", sameEN}, {"same-es", sameES}} {
		for _, m := range grp.ms {
			fmt.Fprintf(&b, "%s|%s|%s|%s\n%s\n", m.Key, grp.name, m.Lang, m.Title, strings.ReplaceAll(m.Content, "\n", " / "))
		}
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestHeldout2Build turns the hand-written list ("key|query" per line) into
// the fixture. Only for regenerating it.
//
//	QBIT_JAY_HELDOUT2_BUILD=<queries.txt> go test -tags eval -run TestHeldout2Build ./internal/qbit/eval/
func TestHeldout2Build(t *testing.T) {
	path := os.Getenv("QBIT_JAY_HELDOUT2_BUILD")
	if path == "" {
		t.Skip("set QBIT_JAY_HELDOUT2_BUILD to the query list")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	c := Generate(DefaultSeed, heldoutPopulation)
	cross, sameEN, sameES := heldout2Sample(c)
	want := map[string]FixtureQuery{}
	var order []string
	add := func(ms []Memory, lang, kind string) {
		for _, m := range ms {
			want[m.Key] = FixtureQuery{Mem: m.Key, Lang: lang, Kind: kind}
			order = append(order, m.Key)
		}
	}
	add(cross, "es", KindCross)
	add(sameEN, "en", KindSame)
	add(sameES, "es", KindSame)
	text := map[string]string{}
	for n, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		id, q, ok := strings.Cut(line, "|")
		id, q = strings.TrimSpace(id), strings.TrimSpace(q)
		if _, known := want[id]; !ok || !known || q == "" || text[id] != "" {
			t.Fatalf("line %d: bad, unknown or repeated entry %q", n+1, id)
		}
		text[id] = q
	}
	f := HeldoutFixture{
		Heldout: true,
		Note: "held-out (second set, final validation): written without reading any vocabulary table, " +
			"earlier queries or search result, for memories outside the E2 fixture and the first held-out set; " +
			"never tune a table against it, never regenerate after measuring",
		Seed: DefaultSeed, SamplingSeed: heldout2Seed, Memories: heldoutPopulation,
		Fingerprint: c.Fingerprint(heldoutPopulation),
	}
	for _, id := range order {
		q := want[id]
		if text[id] == "" {
			t.Fatalf("no query for %s", id)
		}
		q.Query = text[id]
		f.Queries = append(f.Queries, q)
	}
	f.QueriesSHA = heldout2Hash(&f)
	out, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(heldout2Path, append(out, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	fmt.Printf("wrote %s with %d queries, fingerprint %s\n", heldout2Path, len(f.Queries), f.QueriesSHA)
}

// TestHeldout2Fixture pins the second held-out set: counts, the sample (it must
// be the one heldout2Seed draws from the current generator, reproducibly),
// disjointness from the E2 fixture and the first held-out set, and the
// fingerprint.
func TestHeldout2Fixture(t *testing.T) {
	data, err := os.ReadFile(heldout2Path)
	if err != nil {
		t.Fatal(err)
	}
	var f HeldoutFixture
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	if !f.Heldout {
		t.Fatal("heldout flag is not set")
	}
	c := Generate(DefaultSeed, heldoutPopulation)
	if f.Seed != DefaultSeed || f.SamplingSeed != heldout2Seed || f.Memories != heldoutPopulation {
		t.Fatalf("seeds/population changed: %d %d %d", f.Seed, f.SamplingSeed, f.Memories)
	}
	if heldout2Seed == heldoutSeed {
		t.Fatal("second held-out set must use its own sampling seed")
	}
	if got := c.Fingerprint(heldoutPopulation); f.Fingerprint != got {
		t.Fatalf("generator changed: corpus fingerprint %s, fixture %s; the queries must be rewritten", got, f.Fingerprint)
	}
	if got := heldout2Hash(&f); got != f.QueriesSHA || got != heldout2Fingerprint {
		t.Fatalf("fingerprint %s, fixture says %s, test pins %s", got, f.QueriesSHA, heldout2Fingerprint)
	}

	cross, sameEN, sameES := heldout2Sample(c)
	cross2, sameEN2, sameES2 := heldout2Sample(Generate(DefaultSeed, heldoutPopulation))
	for i, grp := range [][2][]Memory{{cross, cross2}, {sameEN, sameEN2}, {sameES, sameES2}} {
		for j := range grp[0] {
			if grp[0][j].Key != grp[1][j].Key {
				t.Fatalf("sampling is not reproducible (group %d, position %d)", i, j)
			}
		}
	}
	if len(cross) != heldoutCross || len(sameEN) != heldoutSameEN || len(sameES) != heldoutSameES {
		t.Fatalf("sample sizes %d/%d/%d", len(cross), len(sameEN), len(sameES))
	}

	// Exclusions: the E2 fixture (by index) and every memory of the first
	// held-out set (by its stored queries).
	raw, err := os.ReadFile(heldoutPath)
	if err != nil {
		t.Fatal(err)
	}
	var first HeldoutFixture
	if err := json.Unmarshal(raw, &first); err != nil {
		t.Fatal(err)
	}
	firstMems := map[string]bool{}
	for _, q := range first.Queries {
		firstMems[q.Mem] = true
	}
	if len(firstMems) != heldoutCross+heldoutSameEN+heldoutSameES {
		t.Fatalf("first held-out set has %d memories", len(firstMems))
	}

	wantQ := map[string]FixtureQuery{}
	for _, m := range cross {
		wantQ[m.Key] = FixtureQuery{Lang: "es", Kind: KindCross}
	}
	for _, m := range sameEN {
		wantQ[m.Key] = FixtureQuery{Lang: "en", Kind: KindSame}
	}
	for _, m := range sameES {
		wantQ[m.Key] = FixtureQuery{Lang: "es", Kind: KindSame}
	}
	if len(f.Queries) != heldoutCross+heldoutSameEN+heldoutSameES {
		t.Fatalf("%d queries", len(f.Queries))
	}
	seen := map[string]bool{}
	for _, q := range f.Queries {
		w, ok := wantQ[q.Mem]
		if !ok || seen[q.Mem] || w.Lang != q.Lang || w.Kind != q.Kind {
			t.Fatalf("query for %s does not match the sample", q.Mem)
		}
		seen[q.Mem] = true
		if firstMems[q.Mem] {
			t.Fatalf("%s is also in the first held-out set", q.Mem)
		}
		var idx int
		if _, err := fmt.Sscanf(q.Mem, "m%d", &idx); err != nil || idx < e2Memories || c.Memories[idx].ODD {
			t.Fatalf("%s is inside the E2 fixture or an ODD memory", q.Mem)
		}
		if strings.TrimSpace(q.Query) == "" {
			t.Fatalf("empty query for %s", q.Mem)
		}
	}
	topics := map[int]bool{}
	for _, m := range cross {
		topics[m.Topic] = true
	}
	t.Logf("cross group covers %d of %d topics", len(topics), len(distinctTopics()))
}
