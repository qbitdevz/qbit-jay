package semantic_test

// A tiny fake model2vec model for tests. Tests never download the real model:
// this one has 8 dimensions, about 50 pieces and four topics (cache, retry,
// database, deploy) with a Spanish and an English word for each, so "caché"
// lands next to "cache" without sharing a letter of the English word's tokens.
//
// The files are generated here and committed in testdata/fake-model, which the
// tests of the other packages read (they copy it, or use it in place): the
// generator is test code, so nothing of it is in the binary. TestFakeModelTestdata
// fails when the committed files differ from the generator's output;
// QBIT_JAY_REGEN_FIXTURE=1 rewrites them.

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
	"time"

	"github.com/qbitdevz/qbit-jay/internal/qbit/semantic"
)

// fakeDim is the dimension of the fake model.
const fakeDim = 8

// Topics maps a word (as it must be spelled in a text, lowercase) to the topic
// it belongs to. Words of one topic have nearly the same vector.
var Topics = map[string]int{
	"cache": 0, "caché": 0, "invalidation": 0, "invalidar": 0,
	"retry": 1, "reintento": 1, "backoff": 1, "espera": 1,
	"database": 2, "datos": 2, "sqlite": 2, "tabla": 2,
	"deploy": 3, "despliegue": 3, "release": 3, "publicar": 3,
}

var words = []string{"cache", "caché", "invalidation", "invalidar", "retry", "reintento", "backoff", "espera",
	"database", "datos", "sqlite", "tabla", "deploy", "despliegue", "release", "publicar"}

type piece struct {
	text  string
	score float64
}

func vocab() []piece {
	v := []piece{{"<s>", 0}, {"<pad>", 0}, {"</s>", 0}, {"<unk>", 0}}
	for r := 'a'; r <= 'z'; r++ {
		v = append(v, piece{string(r), -10})
	}
	v = append(v, piece{"é", -10})
	for _, w := range words {
		v = append(v, piece{"▁" + w, -3})
	}
	return v
}

func row(i int, p piece) [fakeDim]float32 {
	var r [fakeDim]float32
	// Small deterministic components everywhere, so no two pieces are equal.
	for d := 0; d < fakeDim; d++ {
		r[d] = float32(math.Sin(float64(i*fakeDim+d+1))) * 0.05
	}
	if topic, ok := Topics[strings.TrimPrefix(p.text, "▁")]; ok && strings.HasPrefix(p.text, "▁") {
		r[topic]++
	}
	return r
}

// writeFakeModel writes the fake model files and its install record into dir and
// returns the record. dir is created.
func writeFakeModel(t testing.TB, dir string) semantic.Record {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := []byte(`{"model_type":"model2vec","hidden_dim":8,"normalize":true}`)
	var tok struct {
		Model struct {
			Type  string  `json:"type"`
			UnkID int     `json:"unk_id"`
			Vocab [][]any `json:"vocab"`
		} `json:"model"`
	}
	tok.Model.Type, tok.Model.UnkID = "Unigram", 3
	rows := vocab()
	for _, p := range rows {
		tok.Model.Vocab = append(tok.Model.Vocab, []any{p.text, p.score})
	}
	tokBytes, err := json.Marshal(tok)
	if err != nil {
		t.Fatal(err)
	}
	data := make([]byte, 0, len(rows)*fakeDim*4)
	for i, p := range rows {
		for _, v := range row(i, p) {
			data = binary.LittleEndian.AppendUint32(data, math.Float32bits(v))
		}
	}
	hdr, err := json.Marshal(map[string]any{"embeddings": map[string]any{"dtype": "F32", "shape": []int{len(rows), fakeDim}, "data_offsets": []int{0, len(data)}}})
	if err != nil {
		t.Fatal(err)
	}
	weights := binary.LittleEndian.AppendUint64(nil, uint64(len(hdr)))
	weights = append(append(weights, hdr...), data...)

	rec := semantic.Record{Name: "fake-model", Revision: "test", License: "MIT", InstalledAt: time.Unix(0, 0).UTC().Format(time.RFC3339)}
	for _, f := range []struct {
		name string
		b    []byte
	}{{semantic.ConfigFile, cfg}, {semantic.TokenizerFile, tokBytes}, {semantic.WeightsFile, weights}} {
		if err := os.WriteFile(filepath.Join(dir, f.name), f.b, 0o644); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(f.b)
		rec.Files = append(rec.Files, semantic.RecordFile{Name: f.name, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(f.b))})
	}
	if err := semantic.WriteRecord(dir, rec); err != nil {
		t.Fatal(err)
	}
	return rec
}

// fakeModelFiles are the files of the committed fake model.
var fakeModelFiles = []string{semantic.ConfigFile, semantic.TokenizerFile, semantic.WeightsFile, semantic.RecordName}

func TestFakeModelTestdata(t *testing.T) {
	gen := t.TempDir()
	writeFakeModel(t, gen)
	committed := filepath.Join("testdata", "fake-model")
	if os.Getenv("QBIT_JAY_REGEN_FIXTURE") == "1" {
		if err := os.MkdirAll(committed, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, name := range fakeModelFiles {
			b, err := os.ReadFile(filepath.Join(gen, name))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(committed, name), b, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return
	}
	for _, name := range fakeModelFiles {
		want, err := os.ReadFile(filepath.Join(gen, name))
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(committed, name))
		if err != nil {
			t.Fatalf("%v (QBIT_JAY_REGEN_FIXTURE=1 go test -run TestFakeModelTestdata ./internal/qbit/semantic writes it)", err)
		}
		if string(got) != string(want) {
			t.Fatalf("testdata/fake-model/%s is out of date (QBIT_JAY_REGEN_FIXTURE=1 go test -run TestFakeModelTestdata ./internal/qbit/semantic)", name)
		}
	}
}
