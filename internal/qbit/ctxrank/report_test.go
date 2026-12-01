package ctxrank

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qbitdevz/qbit-jay/internal/store"
)

func repoDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestCollectStatusStates(t *testing.T) {
	resetState(t)
	dir := repoDir(t)

	runGit = func(context.Context, string, ...string) ([]byte, error) {
		return []byte("## feat/website-v2...origin/feat/website-v2\n M internal/store/a.go\n"), nil
	}
	sig, st := CollectStatus(dir)
	if st.State != GitOK || st.Failed() || sig.Branch != "feat/website-v2" || len(sig.ModifiedFiles) != 1 {
		t.Fatalf("ok: %+v %+v", sig, st)
	}

	clearCache()
	runGit = func(ctx context.Context, _ string, _ ...string) ([]byte, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	t.Setenv("QBIT_JAY_CONTEXT_GIT_TIMEOUT_MS", "5")
	_, st = CollectStatus(dir)
	if st.State != GitTimeout || !st.Failed() || st.TimeoutMS != 5 || !strings.Contains(st.Detail, "5 ms") {
		t.Fatalf("timeout: %+v", st)
	}

	clearCache()
	runGit = func(context.Context, string, ...string) ([]byte, error) {
		return nil, &exec.Error{Name: "git", Err: exec.ErrNotFound}
	}
	if _, st = CollectStatus(dir); st.State != GitUnavailable || !st.Failed() {
		t.Fatalf("missing git: %+v", st)
	}

	clearCache()
	runGit = func(context.Context, string, ...string) ([]byte, error) { return nil, errors.New("fatal: bad object") }
	if _, st = CollectStatus(dir); st.State != GitError || !st.Failed() || !strings.Contains(st.Detail, "bad object") {
		t.Fatalf("error: %+v", st)
	}

	if _, st = CollectStatus(t.TempDir()); st.State != GitNotRepo || st.Failed() {
		t.Fatalf("not a repository must be a note, not a failure: %+v", st)
	}
	if _, st = CollectStatus(filepath.Join(dir, "missing")); st.State != GitBadDir || !st.Failed() {
		t.Fatalf("missing directory: %+v", st)
	}
	if _, st = CollectStatus(""); st.State != GitOff || st.Failed() {
		t.Fatalf("no directory: %+v", st)
	}
	// A failure is cached like a success (5 s), so a slow git is not retried per call.
	calls := 0
	clearCache()
	runGit = func(context.Context, string, ...string) ([]byte, error) { calls++; return nil, errors.New("boom") }
	CollectStatus(dir)
	_, st = CollectStatus(dir)
	if calls != 1 || st.State != GitError {
		t.Fatalf("calls = %d, state = %q", calls, st.State)
	}
}

func TestApplyRankerAndBuildReport(t *testing.T) {
	resetState(t)
	dir := repoDir(t)
	runGit = func(context.Context, string, ...string) ([]byte, error) {
		return []byte("## feat/website-v2\n M a.go\n M b.go\n M c.go\n M d.go\n"), nil
	}
	var opts store.ContextOptions
	git := ApplyRanker(&opts, "relevance", filepath.Join(dir, "internal", "store"), "  stripe ")
	// The directory below the repository root does not exist: bad_dir.
	if git.State != GitBadDir {
		t.Fatalf("git = %+v", git)
	}
	sub := filepath.Join(dir, "internal", "store")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	clearCache()
	opts = store.ContextOptions{}
	git = ApplyRanker(&opts, "relevance", sub, "  stripe ")
	rep := store.ContextReport{Ranker: "relevance", Computed: true, ObservationBytes: 40, BudgetBytes: 50, BudgetSource: store.BudgetSourceRanker,
		Items: []store.ContextItem{{Reason: store.ReasonBranch}, {Reason: store.ReasonBranch}, {Reason: store.ReasonRecent}}}
	r := BuildReport("recency", opts, rep, git, 99)
	if r.Ranker != "relevance" || r.ConfiguredRanker != "recency" || !r.Computed || r.ItemCount != 3 || r.BytesUsed != 40 || r.BudgetBytes != 50 || r.ContextBytes != 99 {
		t.Fatalf("report: %+v", r)
	}
	if r.BudgetSource != store.BudgetSourceRanker {
		t.Fatalf("budget source must pass through: %+v", r)
	}
	if r.Fallback || r.ReasonCounts[store.ReasonBranch] != 2 || r.ReasonCounts[store.ReasonRecent] != 1 {
		t.Fatalf("counts/fallback: %+v", r)
	}
	if r.Signals.Branch != "feat/website-v2" || r.Signals.Subfolder != "internal/store" || r.Signals.ModifiedFiles != 4 || r.Signals.Query != "stripe" || len(r.Signals.FileNames) != 4 {
		t.Fatalf("signals: %+v", r.Signals)
	}

	// Recency reads no git and reports no signals.
	opts = store.ContextOptions{}
	if git = ApplyRanker(&opts, "recency", sub, "ignored"); git.State != GitOff || opts.Ranker != nil {
		t.Fatalf("recency: %+v %v", git, opts.Ranker)
	}
	if r = BuildReport("recency", opts, store.ContextReport{Ranker: "recency"}, git, 0); r.Signals.ModifiedFiles != 0 || r.Signals.Query != "" || r.Computed {
		t.Fatalf("recency report: %+v", r)
	}

	// A failed git is a fallback with its reason.
	clearCache()
	runGit = func(context.Context, string, ...string) ([]byte, error) { return nil, errors.New("boom") }
	opts = store.ContextOptions{}
	git = ApplyRanker(&opts, "relevance", sub, "")
	r = BuildReport("relevance", opts, rep, git, 1)
	if !r.Fallback || !strings.Contains(r.FallbackReason, "boom") {
		t.Fatalf("fallback: %+v", r)
	}
}
