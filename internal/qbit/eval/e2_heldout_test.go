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

// The held-out query set: queries written by an LLM for memories sampled at
// random from the 10,000-memory E2 corpus, never shown to whoever tunes a
// Spanish→English vocabulary. See testdata/README.md ("e2_heldout_queries.json").
const (
	heldoutSeed       uint64 = 41041 // sampling seed (the corpus seed is DefaultSeed)
	heldoutPopulation        = 10000 // memories of the corpus the sample is drawn from
	heldoutCross             = 150   // Spanish queries over English memories
	heldoutSameEN            = 50    // English queries over English memories
	heldoutSameES            = 50    // Spanish queries over Spanish memories

	// heldoutFingerprint pins the fixture (see HeldoutFixture.ComputeFingerprint).
	// Changing the queries means a new held-out set, not an edit.
	heldoutFingerprint = "d1366e24e4c554ee1de731a63e384cc88e763b4da353481d23907bc599030a72"
)

var heldoutPath = filepath.Join("testdata", "e2_heldout_queries.json")

// HeldoutFixture has the E2 fixture schema plus the held-out markers.
type HeldoutFixture struct {
	Heldout      bool           `json:"heldout"`
	Note         string         `json:"note"`
	Seed         uint64         `json:"seed"`
	SamplingSeed uint64         `json:"sampling_seed"`
	Memories     int            `json:"memories"` // population the sample was drawn from
	Fingerprint  string         `json:"corpus_fingerprint"`
	QueriesSHA   string         `json:"queries_sha256"`
	Queries      []FixtureQuery `json:"queries"`
}

// ComputeFingerprint hashes everything that defines the set.
func (f *HeldoutFixture) ComputeFingerprint() string {
	h := sha256.New()
	fmt.Fprintf(h, "heldout\x00%d\x00%d\x00%d\x00%s\x00", f.Seed, f.SamplingSeed, f.Memories, f.Fingerprint)
	for _, q := range f.Queries {
		fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\x00", q.Mem, q.Lang, q.Kind, q.Query)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// heldoutSample draws the memories: non-ODD, outside the 150 memories of the E2
// fixture, shuffled with heldoutSeed. English memories come first (the first
// heldoutCross get a Spanish query, the next heldoutSameEN an English one), then
// Spanish ones.
func heldoutSample(c *Corpus) (cross, sameEN, sameES []Memory) {
	var en, es []Memory
	for _, mem := range c.Memories[e2Memories:] {
		if mem.ODD {
			continue
		}
		if mem.Lang == "en" {
			en = append(en, mem)
		} else {
			es = append(es, mem)
		}
	}
	r := rand.New(rand.NewPCG(heldoutSeed, heldoutSeed^0x9E3779B97F4A7C15))
	r.Shuffle(len(en), func(i, j int) { en[i], en[j] = en[j], en[i] })
	r.Shuffle(len(es), func(i, j int) { es[i], es[j] = es[j], es[i] })
	return en[:heldoutCross], en[heldoutCross : heldoutCross+heldoutSameEN], es[:heldoutSameES]
}

// TestHeldoutDump writes the sampled memories to read the queries from. Only
// for regenerating the fixture:
//
//	QBIT_JAY_HELDOUT_DUMP=<file> go test -tags eval -run TestHeldoutDump ./internal/qbit/eval/
func TestHeldoutDump(t *testing.T) {
	path := os.Getenv("QBIT_JAY_HELDOUT_DUMP")
	if path == "" {
		t.Skip("set QBIT_JAY_HELDOUT_DUMP to a file path")
	}
	cross, sameEN, sameES := heldoutSample(Generate(DefaultSeed, heldoutPopulation))
	var b strings.Builder
	for _, grp := range []struct {
		name string
		ms   []Memory
	}{{"cross", cross}, {"same-en", sameEN}, {"same-es", sameES}} {
		for _, mem := range grp.ms {
			fmt.Fprintf(&b, "%s|%s|%s|%s\n%s\n", mem.Key, grp.name, mem.Lang, mem.Title, strings.ReplaceAll(mem.Content, "\n", " / "))
		}
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestHeldoutBuild turns the hand-written list into the fixture. Only for
// regenerating it. Input: one line per query, "key|query" (the language and
// kind follow from the sample).
//
//	QBIT_JAY_HELDOUT_BUILD=<queries.txt> go test -tags eval -run TestHeldoutBuild ./internal/qbit/eval/
func TestHeldoutBuild(t *testing.T) {
	path := os.Getenv("QBIT_JAY_HELDOUT_BUILD")
	if path == "" {
		t.Skip("set QBIT_JAY_HELDOUT_BUILD to the query list")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	c := Generate(DefaultSeed, heldoutPopulation)
	cross, sameEN, sameES := heldoutSample(c)
	want := map[string]FixtureQuery{}
	var order []string
	add := func(ms []Memory, lang, kind string) {
		for _, mem := range ms {
			want[mem.Key] = FixtureQuery{Mem: mem.Key, Lang: lang, Kind: kind}
			order = append(order, mem.Key)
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
		Note: "held-out: written without reading any vocabulary table or search result, " +
			"for memories outside the E2 fixture; never tune a table against it, never regenerate after measuring",
		Seed: DefaultSeed, SamplingSeed: heldoutSeed, Memories: heldoutPopulation,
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
	f.QueriesSHA = f.ComputeFingerprint()
	out, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(heldoutPath, append(out, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	fmt.Printf("wrote %s with %d queries, fingerprint %s\n", heldoutPath, len(f.Queries), f.QueriesSHA)
}

// TestHeldoutFixture pins the held-out set: counts, the sample (it must be the
// one heldoutSeed draws from the current generator), disjointness from the E2
// fixture, and the fingerprint.
func TestHeldoutFixture(t *testing.T) {
	data, err := os.ReadFile(heldoutPath)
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
	if f.Seed != DefaultSeed || f.SamplingSeed != heldoutSeed || f.Memories != heldoutPopulation {
		t.Fatalf("seeds/population changed: %d %d %d", f.Seed, f.SamplingSeed, f.Memories)
	}
	if got := c.Fingerprint(heldoutPopulation); f.Fingerprint != got {
		t.Fatalf("generator changed: corpus fingerprint %s, fixture %s; the queries must be rewritten", got, f.Fingerprint)
	}
	if got := f.ComputeFingerprint(); got != f.QueriesSHA || got != heldoutFingerprint {
		t.Fatalf("fingerprint %s, fixture says %s, test pins %s", got, f.QueriesSHA, heldoutFingerprint)
	}
	cross, sameEN, sameES := heldoutSample(c)
	wantQ := map[string]FixtureQuery{}
	for _, mem := range cross {
		wantQ[mem.Key] = FixtureQuery{Lang: "es", Kind: KindCross}
	}
	for _, mem := range sameEN {
		wantQ[mem.Key] = FixtureQuery{Lang: "en", Kind: KindSame}
	}
	for _, mem := range sameES {
		wantQ[mem.Key] = FixtureQuery{Lang: "es", Kind: KindSame}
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
		var idx int
		if _, err := fmt.Sscanf(q.Mem, "m%d", &idx); err != nil || idx < e2Memories || c.Memories[idx].ODD {
			t.Fatalf("%s is inside the E2 fixture or an ODD memory", q.Mem)
		}
		if strings.TrimSpace(q.Query) == "" {
			t.Fatalf("empty query for %s", q.Mem)
		}
	}
	topics := map[int]bool{}
	for _, mem := range cross {
		topics[mem.Topic] = true
	}
	t.Logf("cross group covers %d of %d topics", len(topics), len(distinctTopics()))
}

func distinctTopics() []int {
	out := make([]int, len(topics))
	for i := range topics {
		out[i] = i
	}
	return out
}
