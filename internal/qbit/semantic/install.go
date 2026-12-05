package semantic

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

// File is one pinned file of a model: where it comes from and what it must be.
type File struct {
	Name   string
	URL    string
	SHA256 string // lowercase hex
	Size   int64
}

// Manifest pins a model: every file by URL, sha256 and size.
type Manifest struct {
	Name     string
	Revision string
	License  string
	Source   string
	Files    []File
}

// PinnedManifest is the model `qbit-jay semantic install` downloads:
// minishlab/potion-multilingual-128M at one commit, MIT-licensed (model card),
// model2vec static embeddings distilled from BAAI/bge-m3. The sha256 and size
// of each file were taken from Hugging Face's file listing and by hashing the
// downloaded files (docs/qbit/research/M4-semantic.md). Changing a pin is a
// reviewed code change: a different file never installs silently.
func PinnedManifest() Manifest {
	const rev = "73908c3438cf03b6a01bcb9611d62b23d0726f08"
	const base = "https://huggingface.co/minishlab/potion-multilingual-128M/resolve/" + rev + "/"
	return Manifest{
		Name:     ModelName,
		Revision: rev,
		License:  "MIT (model card of minishlab/potion-multilingual-128M)",
		Source:   "https://huggingface.co/minishlab/potion-multilingual-128M",
		Files: []File{
			{Name: ConfigFile, URL: base + ConfigFile, SHA256: "595e4cab2093732efd5dbe084fd5c1826b5eea693b73b4c1fd971672867d2e54", Size: 271},
			{Name: TokenizerFile, URL: base + TokenizerFile, SHA256: "19f1909063da3cfe3bd83a782381f040dccea475f4816de11116444a73e1b6a1", Size: 18616131},
			{Name: WeightsFile, URL: base + WeightsFile, SHA256: "14b5eb39cb4ce5666da8ad1f3dc6be4346e9b2d601c073302fa0a31bf7943397", Size: 512361560},
		},
	}
}

// TotalSize is the number of bytes the manifest's files add up to.
func (m Manifest) TotalSize() int64 {
	var n int64
	for _, f := range m.Files {
		n += f.Size
	}
	return n
}

// InstallOptions tunes Install.
type InstallOptions struct {
	// Client downloads the files; nil uses a client that follows redirects but
	// never from https to plain http.
	Client *http.Client
	// Progress receives one line per file and the license note; nil discards.
	Progress io.Writer
	// Force downloads and verifies again even when the same model is installed.
	Force bool
	// IdleTimeout aborts a download that receives no byte for this long (not an
	// overall limit: the weights are 512 MB). Zero means 60 s.
	IdleTimeout time.Duration
}

// renameFile is os.Rename; tests replace it to simulate a file that cannot be
// replaced (on Windows, the weights held open by a running mcp or serve).
var renameFile = os.Rename

func (o InstallOptions) logf(format string, args ...any) {
	if o.Progress != nil {
		_, _ = fmt.Fprintf(o.Progress, format+"\n", args...)
	}
}

func defaultClient() *http.Client {
	return &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		if via[0].URL.Scheme == "https" && req.URL.Scheme != "https" {
			return fmt.Errorf("refusing a redirect from https to %s", req.URL.Scheme)
		}
		return nil
	}}
}

// Install downloads the manifest's files into dir, verifies the size and sha256
// of each against the pin, and only then writes the install record. It reports
// whether it downloaded anything: an installed model that matches the manifest
// is left alone unless Force is set. A file that does not match the pin is
// never installed, and a failed install leaves no record and no partial file.
//
// This is the only place qbit-jay talks to the network for the model; search
// and save never do.
func Install(ctx context.Context, dir string, m Manifest, opt InstallOptions) (Record, bool, error) {
	if !opt.Force {
		if rec, err := ReadRecord(dir); err == nil && sameModel(rec, m) && CheckStatus(dir, false).Problem == "" {
			return rec, false, nil
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Record{}, false, err
	}
	client := opt.Client
	if client == nil {
		client = defaultClient()
	}
	opt.logf("Installing %s (%s), license: %s", m.Name, m.Source, m.License)
	// A verified .part file is kept when the swap below fails, so that a retry
	// does not download 512 MB again.
	for _, f := range m.Files {
		part := filepath.Join(dir, f.Name+".part")
		if partMatches(part, f) {
			opt.logf("Reusing the verified download of %s", f.Name)
			continue
		}
		opt.logf("Downloading %s (%d bytes) ...", f.Name, f.Size)
		if err := download(ctx, client, f, part, opt.idle()); err != nil {
			// A failed download leaves nothing behind (as before); the verified
			// files are kept only when the swap, not the download, fails.
			for _, g := range m.Files {
				_ = os.Remove(filepath.Join(dir, g.Name+".part"))
			}
			return Record{}, false, fmt.Errorf("%s: %w", f.Name, err)
		}
		opt.logf("Verified %s sha256 %s", f.Name, f.SHA256)
	}
	// Everything matches the pin. Put the files in place so that a failure at any
	// step leaves the previous install valid: each current file is first moved to
	// <name>.old, then the new one to <name>; on a failure the moves are undone
	// and the downloads stay for a retry. (On Windows a running mcp or serve holds
	// the weights open, and moving them fails here, before anything changed.) The
	// record of the previous install is replaced last.
	rec := Record{Name: m.Name, Revision: m.Revision, License: m.License, Source: m.Source, InstalledAt: time.Now().UTC().Format(time.RFC3339)}
	var movedOld, placed []string
	rollback := func() {
		// Our own new files go back to .part (the download is kept); the old ones
		// come back from .old. These moves are not the ones that can be blocked.
		for _, name := range placed {
			_ = os.Rename(filepath.Join(dir, name), filepath.Join(dir, name+".part"))
		}
		for _, name := range movedOld {
			_ = os.Rename(filepath.Join(dir, name+".old"), filepath.Join(dir, name))
		}
	}
	swapErr := func(err error) error {
		rollback()
		return fmt.Errorf("cannot replace the installed model (%w); the previous install is untouched and the verified download is kept: stop any running `qbit-jay mcp`/`serve` and run the command again", err)
	}
	for _, f := range m.Files {
		cur := filepath.Join(dir, f.Name)
		if _, err := os.Stat(cur); err == nil {
			_ = os.Remove(cur + ".old")
			if err := renameFile(cur, cur+".old"); err != nil {
				return Record{}, false, swapErr(err)
			}
			movedOld = append(movedOld, f.Name)
		}
	}
	for _, f := range m.Files {
		if err := renameFile(filepath.Join(dir, f.Name+".part"), filepath.Join(dir, f.Name)); err != nil {
			return Record{}, false, swapErr(err)
		}
		placed = append(placed, f.Name)
		rec.Files = append(rec.Files, RecordFile{Name: f.Name, SHA256: f.SHA256, Size: f.Size})
	}
	notice := fmt.Sprintf("Model: %s\nRevision: %s\nSource: %s\nLicense: %s\n\nDownloaded by `qbit-jay semantic install`; the files are the model authors' work and keep their license.\n",
		m.Name, m.Revision, m.Source, m.License)
	if err := os.WriteFile(filepath.Join(dir, "NOTICE.txt"), []byte(notice), 0o644); err != nil {
		return Record{}, false, swapErr(err)
	}
	if err := WriteRecord(dir, rec); err != nil {
		// The new files are named in no record: put the old ones back.
		rollback()
		return Record{}, false, err
	}
	for _, name := range movedOld {
		_ = os.Remove(filepath.Join(dir, name+".old"))
	}
	// Prepare the compact tokenizer now (about a second) so that no search pays
	// for it; if it cannot be written, the first open builds it.
	if tok, ok := rec.File(TokenizerFile); ok {
		if _, err := loadTokenizer(dir, tok.SHA256); err != nil {
			opt.logf("Could not prepare the compact tokenizer (%v); it will be built on first use", err)
		} else {
			opt.logf("Prepared %s", TokenizerCache)
		}
	}
	return rec, true, nil
}

func sameModel(rec Record, m Manifest) bool {
	if rec.Name != m.Name || rec.Revision != m.Revision || len(rec.Files) != len(m.Files) {
		return false
	}
	for _, f := range m.Files {
		got, ok := rec.File(f.Name)
		if !ok || got.SHA256 != f.SHA256 || got.Size != f.Size {
			return false
		}
	}
	return true
}

// download fetches f to path, refusing more bytes than the pinned size and any
// content whose size or sha256 differs from the pin.
func download(parent context.Context, client *http.Client, f File, path string, idle time.Duration) error {
	// The limit is on silence, not on the total: every read that returns bytes
	// pushes the deadline back, so a slow but live 512 MB download completes.
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	var stalled atomic.Bool
	watchdog := time.AfterFunc(idle, func() { stalled.Store(true); cancel() })
	defer watchdog.Stop()
	err := downloadTo(ctx, client, f, path, func() { watchdog.Reset(idle) })
	if err != nil && stalled.Load() && parent.Err() == nil {
		return fmt.Errorf("the download stalled: no data for %s (check the connection and run the command again)", idle)
	}
	return err
}

func downloadTo(ctx context.Context, client *http.Client, f File, path string, beat func()) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.URL, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download failed: %s", resp.Status)
	}
	out, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	sum := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(out, sum, beatWriter(beat)), io.LimitReader(resp.Body, f.Size+1))
	if closeErr := out.Close(); copyErr == nil {
		copyErr = closeErr
	}
	if copyErr != nil {
		return copyErr
	}
	if n != f.Size {
		return fmt.Errorf("got %d bytes, the pin says %d", n, f.Size)
	}
	if got := hex.EncodeToString(sum.Sum(nil)); got != f.SHA256 {
		return fmt.Errorf("sha256 %s does not match the pin %s", got, f.SHA256)
	}
	return nil
}

type beatWriter func()

func (b beatWriter) Write(p []byte) (int, error) { b(); return len(p), nil }

func (o InstallOptions) idle() time.Duration {
	if o.IdleTimeout > 0 {
		return o.IdleTimeout
	}
	return 60 * time.Second
}

// partMatches reports whether path is a complete, verified download of f.
func partMatches(path string, f File) bool {
	info, err := os.Stat(path)
	if err != nil || info.Size() != f.Size {
		return false
	}
	got, err := fileSHA256(path)
	return err == nil && got == f.SHA256
}

// Status is the state of the model directory.
type Status struct {
	Dir       string
	Installed bool // an install record exists
	Record    Record
	ModelID   string
	// Problem is non-empty when the record exists (or is unreadable) and the
	// files do not match it.
	Problem string
}

// CheckStatus reports whether dir holds an installed model. The quick check
// compares file sizes with the record; full also hashes every file (about two
// seconds for the 512 MB table).
func CheckStatus(dir string, full bool) Status {
	st := Status{Dir: dir}
	rec, err := ReadRecord(dir)
	if errors.Is(err, ErrNotInstalled) {
		return st
	}
	if err != nil {
		st.Problem = err.Error()
		return st
	}
	st.Installed, st.Record, st.ModelID = true, rec, rec.ModelID()
	var problems []string
	for _, f := range rec.Files {
		path := filepath.Join(dir, f.Name)
		info, err := os.Stat(path)
		switch {
		case err != nil:
			problems = append(problems, fmt.Sprintf("%s: %v", f.Name, err))
		case info.Size() != f.Size:
			problems = append(problems, fmt.Sprintf("%s: %d bytes, the record says %d", f.Name, info.Size(), f.Size))
		case full:
			if got, err := fileSHA256(path); err != nil {
				problems = append(problems, fmt.Sprintf("%s: %v", f.Name, err))
			} else if got != f.SHA256 {
				problems = append(problems, fmt.Sprintf("%s: sha256 %s does not match the record", f.Name, got))
			}
		}
	}
	st.Problem = strings.Join(problems, "; ")
	return st
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
