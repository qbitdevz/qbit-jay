package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qbitdevz/qbit-jay/internal/qbit/semantic"
	"github.com/qbitdevz/qbit-jay/internal/store"
)

// fakeManifest serves a tiny fake model and returns a manifest pointing at it.
func fakeManifest(t *testing.T) semantic.Manifest {
	t.Helper()
	src := t.TempDir()
	rec := fakeModel(t, src)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, filepath.Join(src, filepath.Base(r.URL.Path)))
	}))
	t.Cleanup(srv.Close)
	m := semantic.Manifest{Name: "fake-model", Revision: "test", License: "MIT", Source: "https://example.invalid/fake"}
	for _, f := range rec.Files {
		m.Files = append(m.Files, semantic.File{Name: f.Name, URL: srv.URL + "/" + f.Name, SHA256: f.SHA256, Size: f.Size})
	}
	return m
}

func runSemanticCmd(t *testing.T, cfg store.Config, m semantic.Manifest, args ...string) (string, string, error) {
	t.Helper()
	var out, errOut bytes.Buffer
	err := runSemantic(context.Background(), cfg, args, &out, &errOut, nil, m)
	return out.String(), errOut.String(), err
}

func TestSemanticStatusWithoutModel(t *testing.T) {
	t.Setenv("QBIT_JAY_SEMANTIC", "")
	t.Setenv("ENGRAM_SEMANTIC", "")
	cfg := store.FallbackConfig(t.TempDir())
	out, _, err := runSemanticCmd(t, cfg, fakeManifest(t), "status")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"mode: off", "not installed", "qbit-jay semantic install", semantic.ModelDir(cfg.DataDir)} {
		if !strings.Contains(out, want) {
			t.Errorf("status lacks %q:\n%s", want, out)
		}
	}
	// Reading the status never creates the model directory.
	if _, err := os.Stat(semantic.ModelDir(cfg.DataDir)); err == nil {
		t.Fatal("status created the model directory")
	}
}

func TestSemanticInstallThenStatus(t *testing.T) {
	t.Setenv("QBIT_JAY_SEMANTIC", "auto")
	cfg := store.FallbackConfig(t.TempDir())
	m := fakeManifest(t)
	out, _, err := runSemanticCmd(t, cfg, m, "install")
	if err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	for _, want := range []string{"MIT", "Verified " + semantic.WeightsFile, "installed", "QBIT_JAY_SEMANTIC=auto"} {
		if !strings.Contains(out, want) {
			t.Errorf("install output lacks %q:\n%s", want, out)
		}
	}
	got, err := semantic.Open(semantic.ModelDir(cfg.DataDir))
	if err != nil {
		t.Fatalf("installed model does not open: %v", err)
	}
	id := got.ID()
	_ = got.Close()

	out, _, err = runSemanticCmd(t, cfg, m, "status")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"mode: auto", id, "revision test", "license MIT", "files: 3"} {
		if !strings.Contains(out, want) {
			t.Errorf("status lacks %q:\n%s", want, out)
		}
	}
	// A second install is a no-op that says so.
	out, _, err = runSemanticCmd(t, cfg, m, "install")
	if err != nil || !strings.Contains(out, "already installed") {
		t.Fatalf("second install: %v\n%s", err, out)
	}
}

func TestSemanticStatusVerifyFindsDamage(t *testing.T) {
	cfg := store.FallbackConfig(t.TempDir())
	m := fakeManifest(t)
	if _, _, err := runSemanticCmd(t, cfg, m, "install"); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(semantic.ModelDir(cfg.DataDir), semantic.TokenizerFile)
	b, _ := os.ReadFile(p)
	b[len(b)/2] ^= 1
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	if out, _, err := runSemanticCmd(t, cfg, m, "status"); err != nil || strings.Contains(out, "PROBLEM") {
		t.Fatalf("quick status of same-size damage: %v\n%s", err, out)
	}
	out, _, err := runSemanticCmd(t, cfg, m, "status", "--verify")
	if err == nil || !strings.Contains(out, "PROBLEM") || !strings.Contains(out, semantic.TokenizerFile) {
		t.Fatalf("status --verify: %v\n%s", err, out)
	}
}

func TestSemanticInstallFailureLeavesNothing(t *testing.T) {
	cfg := store.FallbackConfig(t.TempDir())
	m := fakeManifest(t)
	m.Files[2].SHA256 = strings.Repeat("0", 64)
	if _, _, err := runSemanticCmd(t, cfg, m, "install"); err == nil {
		t.Fatal("install of a file that does not match the pin succeeded")
	}
	if st := semantic.CheckStatus(semantic.ModelDir(cfg.DataDir), false); st.Installed {
		t.Fatal("a failed install left an installed model")
	}
}

func TestSemanticUsage(t *testing.T) {
	cfg := store.FallbackConfig(t.TempDir())
	for _, args := range [][]string{nil, {"bogus"}, {"install", "--nope"}, {"status", "extra"}} {
		if _, _, err := runSemanticCmd(t, cfg, fakeManifest(t), args...); err == nil {
			t.Errorf("%v: no error", args)
		}
	}
}

// With a database next to the model, status says how many memories already have
// their vector (the servers embed the rest in the background).
func TestSemanticStatusShowsEmbeddingProgress(t *testing.T) {
	cfg := testConfig(t)
	m := fakeManifest(t)
	if _, _, err := runSemanticCmd(t, cfg, m, "install"); err != nil {
		t.Fatal(err)
	}
	// No database yet: nothing to count, and status does not create one.
	out, _, err := runSemanticCmd(t, cfg, m, "status")
	if err != nil || strings.Contains(out, "embedded:") {
		t.Fatalf("status without a database: %v\n%s", err, out)
	}
	seed, err := store.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := seed.CreateSession("s-st", "alpha", "/tmp/alpha"); err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"Cache invalidation", "Retry backoff"} {
		if _, err := seed.AddObservation(store.AddObservationParams{SessionID: "s-st", Type: "decision", Title: title, Content: "cache retry", Project: "alpha", Scope: "project"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := seed.Close(); err != nil {
		t.Fatal(err)
	}
	out, _, err = runSemanticCmd(t, cfg, m, "status")
	if err != nil || !strings.Contains(out, "embedded: 0 of 2 memories") {
		t.Fatalf("before embedding: %v\n%s", err, out)
	}
	bgCfg := cfg
	bgCfg.Semantic, bgCfg.SemanticBackground, bgCfg.SemanticDir = store.SemanticAuto, true, semantic.ModelDir(cfg.DataDir)
	bg, err := store.New(bgCfg)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := semantic.ReadRecord(semantic.ModelDir(cfg.DataDir))
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if fresh, live, _ := bg.SemanticCounts(context.Background(), rec.ModelID()); fresh == 2 && live == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("not embedded")
		}
	}
	if err := bg.Close(); err != nil {
		t.Fatal(err)
	}
	out, _, err = runSemanticCmd(t, cfg, m, "status")
	if err != nil || !strings.Contains(out, "embedded: 2 of 2 memories") {
		t.Fatalf("after embedding: %v\n%s", err, out)
	}
}

// fakeModel copies the committed fake model (internal/qbit/semantic/testdata)
// into dir and returns its install record.
func fakeModel(t testing.TB, dir string) semantic.Record {
	t.Helper()
	src := filepath.Join("..", "..", "internal", "qbit", "semantic", "testdata", "fake-model")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{semantic.ConfigFile, semantic.TokenizerFile, semantic.WeightsFile, semantic.RecordName} {
		b, err := os.ReadFile(filepath.Join(src, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	rec, err := semantic.ReadRecord(dir)
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

// fakeDim is the dimension of the fake model.
const fakeDim = 8
