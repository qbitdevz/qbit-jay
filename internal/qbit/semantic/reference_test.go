//go:build realmodel

package semantic_test

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qbitdevz/qbit-jay/internal/qbit/semantic"
)

// referenceTexts are the texts of the check against Python model2vec: Spanish,
// English, mixed, code, accents, unusual Unicode, punctuation and edge cases.
// They are synthetic; no memory text is involved.
func referenceTexts() []string {
	long := strings.Repeat("The search index retries failed writes with exponential backoff and jitter. ", 60)
	return []string{
		"cómo reintentar con espera exponencial",
		"invalidación de la caché de sesión después del despliegue",
		"Exponential backoff for retries\nThe search index retries failed writes with exponential backoff",
		"migración de la base de datos SQLite a WAL; ¿por qué falla el checkpoint?",
		"decisión: usar `pgx` en lugar de database/sql (v5.4.1) — más rápido",
		"internal/store/store.go:6575 runExpansionTiers(ctx, tiers, results, limit)",
		"Ünïcödé ﬁnal ① café Straße 日本語 «quotes» — dash\t\ttabs\nnewline",
		"emoji 🚀 y símbolos ™ © € $5 +10% x^2 a|b ~c",
		"mezcla: deploy del servicio en producción, rollback si falla el health check",
		"a", "ñ", "   ", "", "\n\n", "...", "¿¿??!!",
		"The quick brown fox jumps over the lazy dog",
		"El rápido zorro marrón salta sobre el perro perezoso",
		"https://example.com/path?query=1&x=y#frag",
		"user_id=42;session=abc123def456",
		long,
		strings.Repeat("palabra ", 900),
	}
}

// TestRealModelMatchesPythonReference compares Model.Encode with Python
// model2vec on the texts above. Set QBIT_JAY_M4_MODEL to a model directory
// (config.json, tokenizer.json, model.safetensors, downloaded by hand) and
// QBIT_JAY_M4_REF to a scratch directory: the test writes texts.json there,
// `python docs/qbit/research/m4-reference.py <model dir> <ref dir>` writes
// vecs.json, and a second run compares. Never run without both variables:
// nothing is downloaded by a test.
func TestRealModelMatchesPythonReference(t *testing.T) {
	modelDir, refDir := os.Getenv("QBIT_JAY_M4_MODEL"), os.Getenv("QBIT_JAY_M4_REF")
	if modelDir == "" || refDir == "" {
		t.Skip("set QBIT_JAY_M4_MODEL and QBIT_JAY_M4_REF to compare with Python model2vec")
	}
	texts := referenceTexts()
	raw, err := json.Marshal(texts)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(refDir, "texts.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	refRaw, err := os.ReadFile(filepath.Join(refDir, "vecs.json"))
	if err != nil {
		t.Skipf("texts.json written; run m4-reference.py to write vecs.json, then rerun: %v", err)
	}
	var ref struct {
		Vecs [][]float32 `json:"vecs"`
	}
	if err := json.Unmarshal(refRaw, &ref); err != nil {
		t.Fatal(err)
	}
	if len(ref.Vecs) != len(texts) {
		t.Fatalf("vecs.json has %d vectors for %d texts: stale", len(ref.Vecs), len(texts))
	}

	// A record over the model files in place (links, no copy, no hashing).
	dir := t.TempDir()
	rec := semantic.Record{Name: "reference", Revision: "x", License: "MIT"}
	for _, name := range []string{semantic.ConfigFile, semantic.TokenizerFile, semantic.WeightsFile} {
		src := filepath.Join(modelDir, name)
		st, err := os.Stat(src)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(src, filepath.Join(dir, name)); err != nil {
			t.Skipf("cannot link model files: %v", err)
		}
		rec.Files = append(rec.Files, semantic.RecordFile{Name: name, SHA256: "unchecked", Size: st.Size()})
	}
	if err := semantic.WriteRecord(dir, rec); err != nil {
		t.Fatal(err)
	}
	m, err := semantic.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Close() }()
	minCos := 2.0
	for i, text := range texts {
		got := m.Encode(text)
		cos := dot(got, ref.Vecs[i])
		if cos == 0 && dot(got, got) == 0 && dot(ref.Vecs[i], ref.Vecs[i]) == 0 {
			cos = 1 // both the zero vector
		}
		if cos < minCos {
			minCos = cos
		}
		if cos < 0.99999 {
			t.Errorf("text %d (%.40q): cosine(go, python) = %.8f", i, text, cos)
		}
	}
	t.Logf("%d texts, minimum cosine(go, python) = %.8f", len(texts), minCos)
}

// realDigestBefore is the sha256 over the float32 bits of Encode for every
// reference text, computed with the map-based tokenizer of T5 before the compact
// tokenizer replaced it: the vectors are bit-identical, so the token ids are.
const realDigestBefore = "6689f531a7c9967974247c1eacca5f4fe6edb0bfe8f18cbb0fd3ed08f9ed1863"

// TestRealModelDigest needs only QBIT_JAY_M4_MODEL (a model directory with an
// install record, e.g. the one `semantic install` wrote).
func TestRealModelDigest(t *testing.T) {
	dir := os.Getenv("QBIT_JAY_M4_MODEL")
	if dir == "" {
		t.Skip("set QBIT_JAY_M4_MODEL to an installed model directory")
	}
	m, err := semantic.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Close() }()
	h := sha256.New()
	for _, text := range referenceTexts() {
		for _, x := range m.Encode(text) {
			_ = binary.Write(h, binary.LittleEndian, math.Float32bits(x))
		}
	}
	got := hex.EncodeToString(h.Sum(nil))
	t.Logf("digest %s", got)
	if realDigestBefore != "" && got != realDigestBefore {
		t.Fatalf("vectors changed: digest %s, want %s", got, realDigestBefore)
	}
}
