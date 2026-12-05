package semantic_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/qbitdevz/qbit-jay/internal/qbit/semantic"
)

var hex64 = regexp.MustCompile(`^[0-9a-f]{64}$`)

// The pinned manifest is data a reviewer reads once: https, a full commit
// revision in every URL, a sha256 and a size for every file, the license.
func TestPinnedManifest(t *testing.T) {
	m := semantic.PinnedManifest()
	if m.Name != semantic.ModelName || m.License == "" || !strings.Contains(m.License, "MIT") {
		t.Fatalf("manifest identity: %+v", m)
	}
	if !regexp.MustCompile(`^[0-9a-f]{40}$`).MatchString(m.Revision) {
		t.Fatalf("revision %q is not a full commit id", m.Revision)
	}
	names := map[string]bool{}
	for _, f := range m.Files {
		names[f.Name] = true
		if !strings.HasPrefix(f.URL, "https://huggingface.co/minishlab/potion-multilingual-128M/resolve/"+m.Revision+"/"+f.Name) {
			t.Errorf("%s: URL %q is not pinned to the revision", f.Name, f.URL)
		}
		if !hex64.MatchString(f.SHA256) || f.Size <= 0 {
			t.Errorf("%s: sha256 %q size %d", f.Name, f.SHA256, f.Size)
		}
	}
	for _, n := range []string{semantic.ConfigFile, semantic.TokenizerFile, semantic.WeightsFile} {
		if !names[n] {
			t.Errorf("manifest lists no %s", n)
		}
	}
	// The weights are the file the model identity is derived from, and the one
	// the research measured (docs/qbit/research/M4-semantic.md).
	for _, f := range m.Files {
		if f.Name == semantic.WeightsFile && !strings.HasPrefix(f.SHA256, "14b5eb39cb4ce566") {
			t.Errorf("weights sha256 %s", f.SHA256)
		}
	}
}

// serve publishes the files of a fake model and returns a manifest that points
// at it, with the requests counted.
func serve(t *testing.T) (semantic.Manifest, *atomic.Int64, *httptest.Server) {
	t.Helper()
	src := t.TempDir()
	rec := writeFakeModel(t, src)
	var requests atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.ServeFile(w, r, filepath.Join(src, filepath.Base(r.URL.Path)))
	}))
	t.Cleanup(srv.Close)
	m := semantic.Manifest{Name: "fake-model", Revision: "test", License: "MIT"}
	for _, f := range rec.Files {
		m.Files = append(m.Files, semantic.File{Name: f.Name, URL: srv.URL + "/" + f.Name, SHA256: f.SHA256, Size: f.Size})
	}
	return m, &requests, srv
}

func TestInstallDownloadsVerifiesAndRecords(t *testing.T) {
	m, requests, _ := serve(t)
	dir := filepath.Join(t.TempDir(), "semantic", "fake-model")
	var progress bytes.Buffer
	rec, did, err := semantic.Install(context.Background(), dir, m, semantic.InstallOptions{Progress: &progress})
	if err != nil || !did {
		t.Fatalf("Install = %v, %v", did, err)
	}
	if requests.Load() != 3 {
		t.Fatalf("%d requests, want 3", requests.Load())
	}
	if rec.Name != "fake-model" || rec.Revision != "test" || len(rec.Files) != 3 || rec.InstalledAt == "" {
		t.Fatalf("record %+v", rec)
	}
	if !strings.Contains(progress.String(), semantic.WeightsFile) || !strings.Contains(progress.String(), "MIT") {
		t.Fatalf("progress lacks the file or the license:\n%s", progress.String())
	}
	// The compact tokenizer is prepared at install time, so that the first open
	// does not parse tokenizer.json.
	if _, err := os.Stat(filepath.Join(dir, semantic.TokenizerCache)); err != nil {
		t.Fatalf("tokenizer cache not written by Install: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "NOTICE.txt")); err != nil {
		t.Fatalf("license note not written: %v", err)
	}
	// What was installed opens, and its identity is the record's.
	got, err := semantic.Open(dir)
	if err != nil {
		t.Fatalf("Open after Install: %v", err)
	}
	defer func() { _ = got.Close() }()
	if got.ID() != rec.ModelID() || !strings.HasPrefix(got.ID(), "qbit:fake-model@") {
		t.Fatalf("ID %q vs %q", got.ID(), rec.ModelID())
	}
	// No partial files are left behind.
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".part") || strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("left behind: %s", e.Name())
		}
	}
	if st := semantic.CheckStatus(dir, true); st.Problem != "" {
		t.Fatalf("full check: %s", st.Problem)
	}
}

func TestInstallIsIdempotentAndForceReinstalls(t *testing.T) {
	m, requests, _ := serve(t)
	dir := filepath.Join(t.TempDir(), "m")
	if _, _, err := semantic.Install(context.Background(), dir, m, semantic.InstallOptions{}); err != nil {
		t.Fatal(err)
	}
	before := requests.Load()
	if _, did, err := semantic.Install(context.Background(), dir, m, semantic.InstallOptions{}); err != nil || did {
		t.Fatalf("second Install = %v, %v; want no work", did, err)
	}
	if requests.Load() != before {
		t.Fatal("an installed model was downloaded again")
	}
	if _, did, err := semantic.Install(context.Background(), dir, m, semantic.InstallOptions{Force: true}); err != nil || !did {
		t.Fatalf("forced Install = %v, %v", did, err)
	}
	if requests.Load() != before+3 {
		t.Fatalf("forced install made %d requests", requests.Load()-before)
	}
}

func TestInstallRefusesWhatDoesNotMatchThePin(t *testing.T) {
	for name, tamper := range map[string]func(m *semantic.Manifest){
		"wrong sha256":              func(m *semantic.Manifest) { m.Files[2].SHA256 = strings.Repeat("0", 64) },
		"size smaller than the pin": func(m *semantic.Manifest) { m.Files[1].Size-- },
		"size larger than the pin":  func(m *semantic.Manifest) { m.Files[1].Size++ },
		"not found":                 func(m *semantic.Manifest) { m.Files[0].URL += "-missing" },
	} {
		t.Run(name, func(t *testing.T) {
			m, _, _ := serve(t)
			tamper(&m)
			dir := filepath.Join(t.TempDir(), "m")
			if _, _, err := semantic.Install(context.Background(), dir, m, semantic.InstallOptions{}); err == nil {
				t.Fatal("Install accepted a file that does not match the pin")
			}
			if _, err := semantic.ReadRecord(dir); err == nil {
				t.Fatal("a failed install left an install record")
			}
			if _, err := semantic.Open(dir); err == nil {
				t.Fatal("a failed install left an openable model")
			}
			entries, _ := os.ReadDir(dir)
			for _, e := range entries {
				if strings.HasSuffix(e.Name(), ".part") {
					t.Fatalf("partial download left behind: %s", e.Name())
				}
			}
		})
	}
}

// A server that sends more than the pinned size is cut off, not trusted.
func TestInstallStopsAtThePinnedSize(t *testing.T) {
	m, _, srv := serve(t)
	big := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(bytes.Repeat([]byte("x"), int(m.Files[0].Size)*50))
	}))
	defer big.Close()
	_ = srv
	m.Files[0].URL = big.URL + "/" + m.Files[0].Name
	dir := filepath.Join(t.TempDir(), "m")
	if _, _, err := semantic.Install(context.Background(), dir, m, semantic.InstallOptions{}); err == nil {
		t.Fatal("an oversized response was accepted")
	}
}

func TestInstallHonoursCancellation(t *testing.T) {
	m, _, _ := serve(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := semantic.Install(ctx, filepath.Join(t.TempDir(), "m"), m, semantic.InstallOptions{}); err == nil {
		t.Fatal("Install ignored a cancelled context")
	}
}

func TestInstallRefusesAnHTTPRedirectFromHTTPS(t *testing.T) {
	// A pinned https URL must never be followed to plain http.
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("x")) }))
	defer plain.Close()
	tls := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, plain.URL+"/x", http.StatusFound)
	}))
	defer tls.Close()
	m := semantic.Manifest{Name: "fake-model", Revision: "test", License: "MIT", Files: []semantic.File{
		{Name: semantic.ConfigFile, URL: tls.URL + "/c", SHA256: strings.Repeat("a", 64), Size: 1},
		{Name: semantic.TokenizerFile, URL: tls.URL + "/t", SHA256: strings.Repeat("a", 64), Size: 1},
		{Name: semantic.WeightsFile, URL: tls.URL + "/w", SHA256: strings.Repeat("a", 64), Size: 1},
	}}
	if _, _, err := semantic.Install(context.Background(), t.TempDir(), m, semantic.InstallOptions{Client: tls.Client()}); err == nil {
		t.Fatal("followed a redirect from https to http")
	}
}

func TestStatus(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "m")
	st := semantic.CheckStatus(dir, true)
	if st.Installed || st.Problem != "" {
		t.Fatalf("missing model: %+v", st)
	}
	rec := writeFakeModel(t, dir)
	st = semantic.CheckStatus(dir, true)
	if !st.Installed || st.Problem != "" || st.ModelID != rec.ModelID() || st.Record.License != "MIT" {
		t.Fatalf("installed model: %+v", st)
	}
	// Same size, other bytes: only the full check sees it.
	p := filepath.Join(dir, semantic.TokenizerFile)
	b, _ := os.ReadFile(p)
	b[len(b)/2] ^= 0x01
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	if st := semantic.CheckStatus(dir, false); !st.Installed || st.Problem != "" {
		t.Fatalf("quick check: %+v", st)
	}
	st = semantic.CheckStatus(dir, true)
	if !st.Installed || st.Problem == "" || !strings.Contains(st.Problem, semantic.TokenizerFile) {
		t.Fatalf("full check: %+v", st)
	}
	// Damaged size is seen by the quick check.
	if err := os.WriteFile(p, b[:10], 0o644); err != nil {
		t.Fatal(err)
	}
	if st := semantic.CheckStatus(dir, false); st.Problem == "" {
		t.Fatalf("quick check missed a truncated file: %+v", st)
	}
}
