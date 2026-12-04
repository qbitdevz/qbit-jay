package semantic_test

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/qbitdevz/qbit-jay/internal/qbit/semantic"
	"github.com/qbitdevz/qbit-jay/internal/qbit/semantic/semantictest"
)

func openFake(t *testing.T) (*semantic.Model, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "m")
	semantictest.WriteModel(t, dir)
	m, err := semantic.Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = m.Close() })
	return m, dir
}

func dot(a, b []float32) float64 {
	var s float64
	for i := range a {
		s += float64(a[i]) * float64(b[i])
	}
	return s
}

func TestOpenReportsMissingModel(t *testing.T) {
	if _, err := semantic.Open(filepath.Join(t.TempDir(), "none")); !errors.Is(err, semantic.ErrNotInstalled) {
		t.Fatalf("Open(missing) = %v, want ErrNotInstalled", err)
	}
	if _, err := semantic.Open(t.TempDir()); !errors.Is(err, semantic.ErrNotInstalled) {
		t.Fatalf("Open(empty dir) = %v, want ErrNotInstalled", err)
	}
}

func TestOpenRejectsDamagedModel(t *testing.T) {
	for name, damage := range map[string]func(dir string){
		"truncated weights": func(dir string) {
			p := filepath.Join(dir, semantic.WeightsFile)
			b, _ := os.ReadFile(p)
			_ = os.WriteFile(p, b[:len(b)-4], 0o644)
		},
		"missing tokenizer": func(dir string) { _ = os.Rename(filepath.Join(dir, semantic.TokenizerFile), filepath.Join(dir, "x")) },
	} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "m")
			semantictest.WriteModel(t, dir)
			damage(dir)
			m, err := semantic.Open(dir)
			if err == nil {
				_ = m.Close()
				t.Fatal("Open accepted a damaged model")
			}
			if errors.Is(err, semantic.ErrNotInstalled) {
				t.Fatalf("a damaged model is not 'not installed': %v", err)
			}
		})
	}
}

func TestModelIdentity(t *testing.T) {
	m, dir := openFake(t)
	rec, err := semantic.ReadRecord(dir)
	if err != nil {
		t.Fatal(err)
	}
	var weights string
	for _, f := range rec.Files {
		if f.Name == semantic.WeightsFile {
			weights = f.SHA256
		}
	}
	if want := "qbit:fake-model@" + weights[:12]; m.ID() != want {
		t.Fatalf("ID = %q, want %q", m.ID(), want)
	}
	if m.Dim() != semantictest.Dim {
		t.Fatalf("Dim = %d", m.Dim())
	}
}

// The embedding is the mean of the token rows, normalized.
func TestEncodeIsNormalizedMeanOfTokenRows(t *testing.T) {
	m, _ := openFake(t)
	v := m.Encode("cache")
	if len(v) != semantictest.Dim {
		t.Fatalf("len = %d", len(v))
	}
	if n := dot(v, v); math.Abs(n-1) > 1e-5 {
		t.Fatalf("norm^2 = %v, want 1", n)
	}
	// One token, so the result is its row normalized: topic 0 dominates.
	if v[0] < 0.99 {
		t.Fatalf("cache vector %v does not point at topic 0", v)
	}
	// "cache retry" is the mean of two topic rows: both components equal.
	w := m.Encode("cache retry")
	if math.Abs(float64(w[0]-w[1])) > 0.1 || w[0] < 0.6 {
		t.Fatalf("cache retry vector %v", w)
	}
}

func TestEncodeAcrossLanguagesAndTopics(t *testing.T) {
	m, _ := openFake(t)
	same := dot(m.Encode("cache"), m.Encode("caché"))
	other := dot(m.Encode("cache"), m.Encode("despliegue"))
	if same < 0.98 || other > 0.3 {
		t.Fatalf("cos(cache, caché) = %v, cos(cache, despliegue) = %v", same, other)
	}
	// Runs of whitespace do not matter.
	a, b := m.Encode("cache \n\t retry "), m.Encode("cache retry")
	if c := dot(a, b); c < 0.99999 {
		t.Fatalf("cos(normalized forms) = %v", c)
	}
}

func TestEncodeEmptyAndUnknownGiveTheZeroVector(t *testing.T) {
	m, _ := openFake(t)
	// Each of these tokenizes to unknown pieces only, which are dropped.
	for _, text := range []string{"", "   ", "\n\t", "日本語"} {
		v := m.Encode(text)
		if len(v) != semantictest.Dim {
			t.Fatalf("%q: len %d", text, len(v))
		}
		for _, x := range v {
			if x != 0 {
				t.Fatalf("%q: want the zero vector, got %v", text, v)
			}
		}
	}
}

func TestEncodeBoundsVeryLongInput(t *testing.T) {
	m, _ := openFake(t)
	long := strings.Repeat("cache retry ", 250_000) // 3 MB
	v := m.Encode(long)
	if dot(v, v) < 0.99 {
		t.Fatal("a long text must still embed")
	}
}

func TestEncodeConcurrently(t *testing.T) {
	m, _ := openFake(t)
	want := m.Encode("cache retry deploy")
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				got := m.Encode("cache retry deploy")
				for k := range got {
					if got[k] != want[k] {
						t.Errorf("concurrent Encode differs at %d", k)
						return
					}
				}
			}
		}()
	}
	wg.Wait()
}
