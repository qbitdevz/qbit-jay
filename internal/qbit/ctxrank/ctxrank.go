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
	"os"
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
)

type cacheEntry struct {
	at      time.Time
	signals store.ContextSignals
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
	if RankerName() == "recency" {
		return
	}
	opts.Ranker = store.RelevanceContextRanker{}
	sig := Collect(dir)
	sig.Query = capQuery(query)
	opts.Signals = sig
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
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return store.ContextSignals{}
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	cacheMu.Lock()
	if e, ok := cache[dir]; ok && time.Since(e.at) < cacheTTL {
		cacheMu.Unlock()
		return e.signals
	}
	cacheMu.Unlock()

	sig := collect(dir)

	cacheMu.Lock()
	if len(cache) >= maxCacheEntries {
		cache = map[string]cacheEntry{}
	}
	cache[dir] = cacheEntry{at: time.Now(), signals: sig}
	cacheMu.Unlock()
	return sig
}

func collect(dir string) store.ContextSignals {
	root := findRepoRoot(dir)
	if root == "" {
		return store.ContextSignals{}
	}
	rel := ""
	if r, err := filepath.Rel(root, dir); err == nil {
		rel = r
	}

	ctx, cancel := context.WithTimeout(context.Background(), effectiveGitTimeout())
	defer cancel()
	out, err := runGit(ctx, dir, "status", "--porcelain=v1", "-b", "--untracked-files=all")
	if err != nil || ctx.Err() != nil {
		return SignalsFromStatus(rel, "", nil)
	}
	branch, files := parseStatus(out)
	return SignalsFromStatus(rel, branch, files)
}

// SignalsFromStatus turns what git reported into ranker signals: rel is the
// working directory relative to the repository root ("" or "." for the root),
// branch the current branch name ("" when detached or unknown) and files the
// repo-relative modified paths. collect uses it for live git output; the
// context evaluator (build tag eval) feeds it replayed values, so both go
// through the same derivation.
func SignalsFromStatus(rel, branch string, files []string) store.ContextSignals {
	var sig store.ContextSignals
	if rel != "" && rel != "." && !strings.HasPrefix(rel, "..") {
		sig.Subfolder = store.ContextTokens(filepath.ToSlash(rel))
	}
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
