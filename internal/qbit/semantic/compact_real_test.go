//go:build realmodel

package semantic

// Checks against the real 531 MB model; opt-in so the default suite has no test
// that skips for a missing model. Run with
//
//	QBIT_JAY_M4_MODEL=<model dir> go test -tags realmodel -run Real -v ./internal/qbit/semantic/
//
// (the model directory is the one `qbit-jay semantic install` fills). Without
// the variable they skip; nothing is downloaded by a test.

import (
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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
