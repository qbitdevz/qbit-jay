package semantic_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qbitdevz/qbit-jay/internal/qbit/semantic"
)

// R3-002: a forced reinstall whose swap fails (a file held open) leaves the
// previous install valid and keeps the verified download for a retry.
func TestForceInstallSwapFailureKeepsThePreviousInstallAndTheDownload(t *testing.T) {
	m, requests, _ := serve(t)
	dir := filepath.Join(t.TempDir(), "m")
	if _, _, err := semantic.Install(context.Background(), dir, m, semantic.InstallOptions{}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(dir, semantic.WeightsFile))
	if err != nil {
		t.Fatal(err)
	}
	// The weights cannot be moved, as when another process holds them open.
	restore := semantic.SetRename(func(o, n string) error {
		if strings.HasSuffix(o, semantic.WeightsFile) || strings.HasSuffix(n, semantic.WeightsFile) {
			return errors.New("The process cannot access the file because it is being used by another process")
		}
		return os.Rename(o, n)
	})
	base := requests.Load()
	_, _, err = semantic.Install(context.Background(), dir, m, semantic.InstallOptions{Force: true})
	restore()
	if err == nil {
		t.Fatal("the swap of a held file succeeded")
	}
	if st := semantic.CheckStatus(dir, true); st.Problem != "" || !st.Installed {
		t.Fatalf("the previous install is not valid after the failed swap: %+v", st)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, semantic.WeightsFile)); string(got) != string(before) {
		t.Fatal("the weights changed")
	}
	if g, err := semantic.Open(dir); err != nil {
		t.Fatalf("the previous install does not open: %v", err)
	} else {
		_ = g.Close()
	}
	for _, f := range m.Files {
		if _, err := os.Stat(filepath.Join(dir, f.Name+".old")); err == nil {
			t.Fatalf("%s.old left behind", f.Name)
		}
	}
	// The verified download is kept: the retry does not fetch it again.
	if _, err := os.Stat(filepath.Join(dir, semantic.WeightsFile+".part")); err != nil {
		t.Fatalf("the verified download was discarded: %v", err)
	}
	mid := requests.Load()
	if _, did, err := semantic.Install(context.Background(), dir, m, semantic.InstallOptions{Force: true}); err != nil || !did {
		t.Fatalf("retry = %v, %v", did, err)
	}
	if n := requests.Load() - mid; n != 0 {
		t.Fatalf("the retry downloaded %d files again (first forced run made %d)", n, mid-base)
	}
	if st := semantic.CheckStatus(dir, true); st.Problem != "" {
		t.Fatalf("after the retry: %s", st.Problem)
	}
}

// A swap that fails after the first file moved is undone.
func TestForceInstallSwapRollsBackAMidwayFailure(t *testing.T) {
	m, _, _ := serve(t)
	dir := filepath.Join(t.TempDir(), "m")
	if _, _, err := semantic.Install(context.Background(), dir, m, semantic.InstallOptions{}); err != nil {
		t.Fatal(err)
	}
	last := m.Files[len(m.Files)-1].Name
	restore := semantic.SetRename(func(o, n string) error {
		if strings.HasSuffix(o, last+".part") {
			return errors.New("injected")
		}
		return os.Rename(o, n)
	})
	_, _, err := semantic.Install(context.Background(), dir, m, semantic.InstallOptions{Force: true})
	restore()
	if err == nil {
		t.Fatal("expected a failure")
	}
	if st := semantic.CheckStatus(dir, true); st.Problem != "" || !st.Installed {
		t.Fatalf("not valid after a midway failure: %+v", st)
	}
}

// Install hardening: a server that stops sending is a stall, reported as such.
func TestInstallStallIsReportedWithoutAnOverallTimeout(t *testing.T) {
	m, _, _ := serve(t)
	stall := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000000")
		_, _ = w.Write([]byte("abc"))
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-time.After(10 * time.Second):
		}
	}))
	defer stall.Close()
	m.Files[0].URL = stall.URL + "/x"
	dir := filepath.Join(t.TempDir(), "m")
	start := time.Now()
	_, _, err := semantic.Install(context.Background(), dir, m, semantic.InstallOptions{IdleTimeout: 300 * time.Millisecond})
	if err == nil || !strings.Contains(err.Error(), "stalled") {
		t.Fatalf("error = %v, want a stall", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("took %v", time.Since(start))
	}
}
