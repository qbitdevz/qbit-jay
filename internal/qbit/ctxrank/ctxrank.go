// Package ctxrank wires the qbit-jay context ranker (spec M3) into every path
// that builds context: it reads the cheap local signals of the moment (git
// branch, modified files, working subfolder, an optional caller query) and
// selects the ranker from QBIT_JAY_CONTEXT_RANKER.
//
// Git is read through a small cached runner with a 50 ms timeout. Anything
// that goes wrong (git missing, not a repository, timeout, error) silently
// yields no git signals, so the ranker degrades to recency.
package ctxrank

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/qbitdevz/qbit-jay/internal/command"
	"github.com/qbitdevz/qbit-jay/internal/qbit/env"
	"github.com/qbitdevz/qbit-jay/internal/store"
)

// MaxQueryBytes caps the caller-provided `query` signal.
const MaxQueryBytes = 500

const (
	maxModifiedFiles = 30
	maxCacheEntries  = 64
)

var (
	// gitTimeout bounds every git call (spec S6 proposes 50 ms).
	gitTimeout = 50 * time.Millisecond
	// cacheTTL is how long a directory's git signals (or failure) are reused.
	cacheTTL = 5 * time.Second

	// runGit is the test seam for the git process.
	runGit = func(ctx context.Context, dir string, args ...string) ([]byte, error) {
		full := append([]string{"-C", dir, "-c", "core.fsmonitor=false"}, args...)
		cmd := command.NewContext(ctx, "git", full...)
		cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
		return cmd.Output()
	}

	cacheMu sync.Mutex
	cache   = map[string]cacheEntry{}
	// inflight holds the git read being made for a directory, so concurrent
	// requests for it wait for one `git status` instead of starting their own.
	inflight = map[string]*flight{}
)

// flight is one in-progress read of a directory; done closes when it ends.
type flight struct {
	done chan struct{}
	sig  store.ContextSignals
	git  GitStatus
}

type cacheEntry struct {
	at      time.Time
	signals store.ContextSignals
	git     GitStatus
}

// effectiveGitTimeout is gitTimeout unless QBIT_JAY_CONTEXT_GIT_TIMEOUT_MS holds
// an integer between 1 and 2000. `git status` can take ~100 ms on Windows or in
// large repositories, where the 50 ms default always falls back to recency.
func effectiveGitTimeout() time.Duration {
	if raw := strings.TrimSpace(env.Get("CONTEXT_GIT_TIMEOUT_MS")); raw != "" {
		if ms, err := strconv.Atoi(raw); err == nil && ms >= 1 && ms <= 2000 {
			return time.Duration(ms) * time.Millisecond
		}
	}
	return gitTimeout
}

func clearCache() {
	cacheMu.Lock()
	cache = map[string]cacheEntry{}
	cacheMu.Unlock()
}

// storeEntry caches an entry, keeping the cache within maxCacheEntries by
// dropping expired entries first and then the single oldest one, so a busy
// server never loses its whole working set at once. cacheMu must be held.
func storeEntry(dir string, e cacheEntry) {
	if _, present := cache[dir]; !present && len(cache) >= maxCacheEntries {
		oldest, oldestAt := "", time.Time{}
		for k, v := range cache {
			if time.Since(v.at) >= cacheTTL {
				delete(cache, k)
				continue
			}
			if oldest == "" || v.at.Before(oldestAt) {
				oldest, oldestAt = k, v.at
			}
		}
		if len(cache) >= maxCacheEntries && oldest != "" {
			delete(cache, oldest)
		}
	}
	cache[dir] = e
}

// RankerName returns the configured ranker name: "recency" (default,
// upstream's behavior) or "relevance" (opt-in). QBIT_JAY_CONTEXT_RANKER wins over ENGRAM_CONTEXT_RANKER; any other
// value selects the default.
func RankerName() string {
	return store.ContextRankerByName(env.Get("CONTEXT_RANKER")).Name()
}

// Apply configures opts for the configured ranker. dir is the caller's working
// directory (may be empty) and query the optional free-text signal. In
// recency mode (the default) opts is left untouched, which is upstream's exact behavior.
func Apply(opts *store.ContextOptions, dir, query string) {
	ApplyRanker(opts, RankerName(), dir, query)
}

// ApplyRanker is Apply for an explicit ranker name ("relevance" or anything
// else for recency) and also reports what happened to the git signals. In
// recency mode git is not read and the status is GitOff.
func ApplyRanker(opts *store.ContextOptions, name, dir, query string) GitStatus {
	if store.ContextRankerByName(name).Name() == "recency" {
		return GitStatus{State: GitOff}
	}
	opts.Ranker = store.RelevanceContextRanker{}
	sig, git := CollectStatus(dir)
	sig.Query = capQuery(query)
	opts.Signals = sig
	return git
}

func capQuery(q string) string {
	q = strings.TrimSpace(q)
	if len(q) > MaxQueryBytes {
		q = strings.TrimSpace(truncateUTF8(q, MaxQueryBytes))
		if len(q) > MaxQueryBytes { // trimming never grows, but keep the bound explicit
			q = q[:MaxQueryBytes]
		}
	}
	return q
}

func truncateUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n]
}

// Collect returns the git/folder signals for dir. It never fails: unknown
// directories, a missing git, a timeout or any error give an empty result.
func Collect(dir string) store.ContextSignals {
	sig, _ := CollectStatus(dir)
	return sig
}

// Git states reported by CollectStatus.
const (
	GitOff         = "off"         // git was not asked for (no directory, or the recency ranker)
	GitOK          = "ok"          // git status was read
	GitNotRepo     = "not_repo"    // the directory is not inside a git repository
	GitBadDir      = "bad_dir"     // the directory does not exist or is not a directory
	GitTimeout     = "timeout"     // git status did not answer within the limit
	GitUnavailable = "unavailable" // the git executable was not found
	GitError       = "error"       // git ran and failed
)

// GitStatus says what happened when the git signals were read. The ranker
// itself still degrades silently to recency; this is for the people looking.
type GitStatus struct {
	State string `json:"state"`
	// Detail is a short human sentence for the states that need one.
	Detail string `json:"detail,omitempty"`
	// TimeoutMS is the limit that applied (set for GitTimeout).
	TimeoutMS int `json:"timeout_ms,omitempty"`
}

// Failed reports whether git could not provide signals although it was asked
// to: the ranker fell back to recency for the branch and file signals.
func (g GitStatus) Failed() bool {
	switch g.State {
	case GitBadDir, GitTimeout, GitUnavailable, GitError:
		return true
	}
	return false
}

// CollectStatus is Collect plus the outcome of the git read. Results,
// failures included, are cached for cacheTTL.
func CollectStatus(dir string) (store.ContextSignals, GitStatus) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return store.ContextSignals{}, GitStatus{State: GitOff}
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	cacheMu.Lock()
	if e, ok := cache[dir]; ok && time.Since(e.at) < cacheTTL {
		cacheMu.Unlock()
		return e.signals, e.git
	}
	if f, ok := inflight[dir]; ok {
		// Someone is already reading this directory: share their result.
		cacheMu.Unlock()
		<-f.done
		return f.sig, f.git
	}
	f := &flight{done: make(chan struct{})}
	inflight[dir] = f
	cacheMu.Unlock()

	defer func() {
		// Release the waiters even if collect panics; they get the empty,
		// zero-state result rather than blocking forever.
		cacheMu.Lock()
		delete(inflight, dir)
		cacheMu.Unlock()
		close(f.done)
	}()
	f.sig, f.git = collect(dir)

	cacheMu.Lock()
	storeEntry(dir, cacheEntry{at: time.Now(), signals: f.sig, git: f.git})
	cacheMu.Unlock()
	return f.sig, f.git
}

func collect(dir string) (store.ContextSignals, GitStatus) {
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return store.ContextSignals{}, GitStatus{State: GitBadDir, Detail: "the working directory does not exist or is not a directory"}
	}
	root := findRepoRoot(dir)
	if root == "" {
		return store.ContextSignals{}, GitStatus{State: GitNotRepo, Detail: "the working directory is not inside a git repository"}
	}
	rel := ""
	if r, err := filepath.Rel(root, dir); err == nil {
		rel = r
	}

	limit := effectiveGitTimeout()
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	out, err := runGit(ctx, dir, "status", "--porcelain=v1", "-b", "--untracked-files=all")
	if err != nil || ctx.Err() != nil {
		sig := SignalsFromStatus(rel, "", nil)
		switch {
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			return sig, GitStatus{State: GitTimeout, TimeoutMS: int(limit / time.Millisecond),
				Detail: "git status did not answer within " + strconv.Itoa(int(limit/time.Millisecond)) + " ms"}
		case errors.Is(err, exec.ErrNotFound):
			return sig, GitStatus{State: GitUnavailable, Detail: "git is not installed or not on PATH"}
		default:
			return sig, GitStatus{State: GitError, Detail: "git status failed: " + shortError(err)}
		}
	}
	branch, files := parseStatus(out)
	return SignalsFromStatus(rel, branch, files), GitStatus{State: GitOK}
}

func shortError(err error) string {
	if err == nil {
		return "unknown error"
	}
	msg := strings.Join(strings.Fields(err.Error()), " ")
	if len(msg) > 160 {
		msg = truncateUTF8(msg, 160) + "…"
	}
	return msg
}

// SignalsFromStatus turns what git reported into ranker signals: rel is the
// working directory relative to the repository root ("" or "." for the root),
// branch the current branch name ("" when detached or unknown) and files the
// repo-relative modified paths. collect uses it for live git output; the
// context evaluator (build tag eval) feeds it replayed values, so both go
// through the same derivation.
func SignalsFromStatus(rel, branch string, files []string) store.ContextSignals {
	var sig store.ContextSignals
	// A subfolder only counts inside the repository: not the root itself, not
	// a path that climbs out of it.
	if rel != "" && rel != "." && !strings.HasPrefix(rel, "..") {
		sig.SubfolderPath = filepath.ToSlash(rel)
		sig.Subfolder = store.ContextTokens(sig.SubfolderPath)
	}
	sig.Branch = branch
	sig.BranchTokens, sig.BranchSlug = branchSignals(branch)
	sig.ModifiedFiles = files
	return sig
}

// findRepoRoot walks up from dir looking for a .git entry (directory or the
// file of a worktree), without spawning a process.
func findRepoRoot(dir string) string {
	for d := dir; ; {
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			return d
		}
		parent := filepath.Dir(d)
		if parent == d {
			return ""
		}
		d = parent
	}
}

// parseStatus reads `git status --porcelain=v1 -b`: the branch from the "## "
// header and up to maxModifiedFiles repo-relative paths (renames report the
// new path). A detached HEAD yields an empty branch.
func parseStatus(out []byte) (branch string, files []string) {
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.HasPrefix(line, "## ") {
			branch = parseBranchHeader(strings.TrimPrefix(line, "## "))
			continue
		}
		if len(line) < 4 || len(files) >= maxModifiedFiles {
			continue
		}
		p := line[3:]
		if i := strings.Index(p, " -> "); i >= 0 {
			p = p[i+4:]
		}
		p = strings.Trim(p, `"`)
		if p != "" {
			files = append(files, path.Clean(filepath.ToSlash(p)))
		}
	}
	return branch, files
}

func parseBranchHeader(h string) string {
	for _, prefix := range []string{"No commits yet on ", "Initial commit on "} {
		if strings.HasPrefix(h, prefix) {
			h = strings.TrimPrefix(h, prefix)
			break
		}
	}
	if strings.HasPrefix(h, "HEAD (no branch)") {
		return ""
	}
	if i := strings.Index(h, "..."); i >= 0 {
		h = h[:i]
	}
	if i := strings.Index(h, " "); i >= 0 {
		h = h[:i]
	}
	return h
}

// branchSignals returns the significant tokens of a branch name and its slug
// (the part after the type prefix: feat/website-v2 -> website-v2). Generic
// branches (main, develop...) give nothing.
func branchSignals(branch string) ([]string, string) {
	tokens := store.ContextTokens(branch)
	if len(tokens) == 0 {
		return nil, ""
	}
	slug := strings.ToLower(branch)
	if i := strings.Index(slug, "/"); i >= 0 {
		slug = slug[i+1:]
	}
	return tokens, slug
}
