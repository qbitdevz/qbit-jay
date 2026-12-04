package semantic

import (
	"encoding/json"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// M4 L9: the tokenizer is read from a compact binary file instead of decoding
// the 18 MB tokenizer.json; the token ids must not change.

// refUnigram is the tokenizer of T5, kept as the reference: a Go map from piece
// to id and the Viterbi over it, exactly as it was.
type refUnigram struct {
	pieces  map[string]int32
	score   []float32
	unk     int
	maxRune int
	unkCost float32
}

func loadRef(t testing.TB, path string) *refUnigram {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Model struct {
			UnkID int     `json:"unk_id"`
			Vocab [][]any `json:"vocab"`
		} `json:"model"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	u := &refUnigram{pieces: map[string]int32{}, score: make([]float32, len(doc.Model.Vocab)), unk: doc.Model.UnkID}
	minScore := float32(0)
	for i, e := range doc.Model.Vocab {
		p, _ := e[0].(string)
		sc, _ := e[1].(float64)
		u.pieces[p] = int32(i)
		u.score[i] = float32(sc)
		if i > 1 && float32(sc) < minScore {
			minScore = float32(sc)
		}
		if n := len([]rune(p)); n > u.maxRune {
			u.maxRune = n
		}
	}
	u.unkCost = minScore - 10
	return u
}

func (u *refUnigram) encode(text string) []int {
	text = normalizeText(text)
	if text == "" {
		return nil
	}
	text = "▁" + strings.ReplaceAll(text, " ", "▁")
	runes := []rune(text)
	n := len(runes)
	off := make([]int, n+1)
	pos := 0
	for i, r := range runes {
		off[i] = pos
		pos += len(string(r))
	}
	off[n] = pos
	best := make([]float32, n+1)
	from := make([]int32, n+1)
	id := make([]int32, n+1)
	for i := 1; i <= n; i++ {
		best[i] = -math.MaxFloat32
	}
	for i := 0; i < n; i++ {
		if best[i] == -math.MaxFloat32 {
			continue
		}
		matched := false
		for l := 1; l <= u.maxRune && i+l <= n; l++ {
			pid, ok := u.pieces[text[off[i]:off[i+l]]]
			if !ok || int(pid) == u.unk {
				continue
			}
			matched = true
			if sc := best[i] + u.score[pid]; sc > best[i+l] {
				best[i+l], from[i+l], id[i+l] = sc, int32(i), pid
			}
		}
		if !matched || best[i+1] == -math.MaxFloat32 {
			if sc := best[i] + u.unkCost; sc > best[i+1] {
				best[i+1], from[i+1], id[i+1] = sc, int32(i), int32(u.unk)
			}
		}
	}
	var out []int
	for e := n; e > 0; e = int(from[e]) {
		out = append(out, int(id[e]))
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

func fakeTokenizerPath(t *testing.T) string {
	t.Helper()
	return filepath.Join("testdata", "fake-model", TokenizerFile)
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestCompactTokenizerGivesTheSameIdsAsTheMapTokenizer(t *testing.T) {
	ref := loadRef(t, fakeTokenizerPath(t))
	compact, err := loadUnigramJSON(fakeTokenizerPath(t), "k")
	if err != nil {
		t.Fatal(err)
	}
	// Round trip through the file format as well.
	back, err := unigramFromCompact(compact.c.data, compact.c.srcKey)
	if err != nil {
		t.Fatal(err)
	}
	texts := []string{"", " ", "cache", "caché reintento", "Cache, RETRY! deploy", "日本語 and caché", "a", "xyzzy plugh",
		"invalidation of the shared store after release", "ñandú ÅÄÖ ﬁnal ① straße", "cache\tretry\n\ndatos  tabla", "😀 deploy 😀"}
	rng := rand.New(rand.NewPCG(1, 2))
	alphabet := []rune("abcdefghijklmnopqrstuvwxyzé ,.!日ñ")
	for i := 0; i < 400; i++ {
		var b strings.Builder
		for j, n := 0, 1+rng.IntN(60); j < n; j++ {
			b.WriteRune(alphabet[rng.IntN(len(alphabet))])
		}
		texts = append(texts, b.String())
	}
	for _, text := range texts {
		want := ref.encode(text)
		if got := compact.encode(text); !equalInts(got, want) {
			t.Fatalf("%q: compact %v, reference %v", text, got, want)
		}
		if got := back.encode(text); !equalInts(got, want) {
			t.Fatalf("%q: after the file round trip %v, reference %v", text, got, want)
		}
	}
	if compact.unk != ref.unk || compact.maxRune != ref.maxRune || compact.unkCost != ref.unkCost {
		t.Fatalf("parameters differ: %d %d %v vs %d %d %v", compact.unk, compact.maxRune, compact.unkCost, ref.unk, ref.maxRune, ref.unkCost)
	}
}

// A vocabulary that lists a piece twice keeps the later id, as the map did.
func TestCompactVocabKeepsTheLaterOfDuplicatePieces(t *testing.T) {
	c := buildCompact([]vocabEntry{{"<unk>", 0}, {"▁a", -1}, {"▁b", -2}, {"▁a", -3}}, 0, "k")
	u, err := unigramFromCompact(c, "k")
	if err != nil {
		t.Fatal(err)
	}
	if id, ok := u.c.lookupHashed(fnv1a("▁a"), "▁a"); !ok || id != 3 {
		t.Fatalf("lookup(▁a) = %d %v, want the later id 3", id, ok)
	}
	if _, ok := u.c.lookupHashed(fnv1a("▁c"), "▁c"); ok {
		t.Fatal("found a piece that is not there")
	}
	if u.c.scoreOf(3) != -3 || u.c.scoreOf(1) != -1 {
		t.Fatal("scores are not per id")
	}
}

func TestCompactFileRejectsDamageAndOtherSources(t *testing.T) {
	u, err := loadUnigramJSON(fakeTokenizerPath(t), "k")
	if err != nil {
		t.Fatal(err)
	}
	good := u.c.data
	if _, err := unigramFromCompact(good, "another source"); err == nil {
		t.Error("a cache built from another tokenizer.json was accepted")
	}
	for name, mutate := range map[string]func([]byte) []byte{
		"truncated": func(b []byte) []byte { return b[:len(b)-5] },
		"empty":     func(b []byte) []byte { return nil },
		"bad magic": func(b []byte) []byte { c := append([]byte{}, b...); c[0] = 'X'; return c },
		"flipped":   func(b []byte) []byte { c := append([]byte{}, b...); c[len(c)/2] ^= 1; return c },
	} {
		if _, err := unigramFromCompact(mutate(good), u.c.srcKey); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// Open writes the cache next to the model on first use and reads it after;
// a damaged, stale or unwritable cache costs a rebuild, never a failure.
func TestOpenUsesAndRepairsTheTokenizerCache(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{ConfigFile, TokenizerFile, WeightsFile, RecordName} {
		b, err := os.ReadFile(filepath.Join("testdata", "fake-model", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cache := filepath.Join(dir, TokenizerCache)
	jsonLoads := func() int { return int(tokenizerJSONLoads.Load()) }
	before := jsonLoads()
	m, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := m.Encode("caché reintento")
	_ = m.Close()
	if jsonLoads() != before+1 {
		t.Fatalf("first open parsed the JSON %d times", jsonLoads()-before)
	}
	if _, err := os.Stat(cache); err != nil {
		t.Fatalf("no cache written: %v", err)
	}
	// Second open: no JSON parse, same vector.
	m, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := m.Encode("caché reintento")
	_ = m.Close()
	if jsonLoads() != before+1 {
		t.Fatal("the second open parsed the JSON again")
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatal("the cached tokenizer gives another vector")
		}
	}
	// Damaged cache: rebuilt and rewritten.
	if err := os.WriteFile(cache, []byte("garbage"), 0o644); err != nil {
		t.Fatal(err)
	}
	if m, err = Open(dir); err != nil {
		t.Fatal(err)
	}
	_ = m.Close()
	if jsonLoads() != before+2 {
		t.Fatal("a damaged cache was not rebuilt from the JSON")
	}
	if b, _ := os.ReadFile(cache); string(b) == "garbage" {
		t.Fatal("the damaged cache was not replaced")
	}
	// Unwritable directory: opens from the JSON, no failure.
	if os.Geteuid() != 0 {
		if err := os.Remove(cache); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0o555); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = os.Chmod(dir, 0o755) }()
		if m, err = Open(dir); err != nil {
			t.Fatalf("a read-only model directory must still open: %v", err)
		}
		_ = m.Close()
	}
}

// TestRealTokenizerMatchesTheMapTokenizer compares token ids on the real
// 500,353-piece vocabulary (QBIT_JAY_M4_MODEL: a model directory).
func TestRealTokenizerMatchesTheMapTokenizer(t *testing.T) {
	dir := os.Getenv("QBIT_JAY_M4_MODEL")
	if dir == "" {
		t.Skip("set QBIT_JAY_M4_MODEL to a model directory")
	}
	path := filepath.Join(dir, TokenizerFile)
	ref := loadRef(t, path)
	compact, err := loadUnigramJSON(path, "real")
	if err != nil {
		t.Fatal(err)
	}
	texts := []string{"cómo reintentar con espera exponencial", "invalidación de la caché de sesión después del despliegue",
		"Ünïcödé ﬁnal ① café Straße 日本語 «quotes» — dash", "emoji 🚀 y símbolos ™ © € $5 +10% x^2 a|b ~c",
		"internal/store/store.go:6575 runExpansionTiers(ctx, tiers, results, limit)", "https://example.com/path?query=1&x=y#frag",
		strings.Repeat("The search index retries failed writes with exponential backoff. ", 40), "ñ", "¿¿??!!", "user_id=42;session=abc123def456"}
	rng := rand.New(rand.NewPCG(7, 8))
	alphabet := []rune("abcdefghijklmnopqrstuvwxyzáéíóúñü ABCDEFG0123456789.,;:!?-_/日本語한국어العربيةрусский")
	for i := 0; i < 3000; i++ {
		var b strings.Builder
		for j, n := 0, 1+rng.IntN(80); j < n; j++ {
			b.WriteRune(alphabet[rng.IntN(len(alphabet))])
		}
		texts = append(texts, b.String())
	}
	for _, text := range texts {
		if got, want := compact.encode(text), ref.encode(text); !equalInts(got, want) {
			t.Fatalf("%q: compact %v, map %v", text, got, want)
		}
	}
	t.Logf("%d texts: identical token ids", len(texts))
}

// BenchmarkRealTokenizer compares the map tokenizer of T5 with the compact one
// on a memory-sized text (QBIT_JAY_M4_MODEL: a model directory).
func BenchmarkRealTokenizer(b *testing.B) {
	dir := os.Getenv("QBIT_JAY_M4_MODEL")
	if dir == "" {
		b.Skip("set QBIT_JAY_M4_MODEL to a model directory")
	}
	path := filepath.Join(dir, TokenizerFile)
	ref := loadRef(b, path)
	compact, err := loadUnigramJSON(path, "real")
	if err != nil {
		b.Fatal(err)
	}
	text := strings.Repeat("The search index retries failed writes con espera exponencial y la caché de sesión se invalida tras el despliegue. ", 4)
	b.Run("map", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			ref.encode(text)
		}
	})
	b.Run("compact", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			compact.encode(text)
		}
	})
}
