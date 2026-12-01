package ctxrank

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/qbitdevz/qbit-jay/internal/store"
)

func needGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.email=t@example.com", "-c", "user.name=t", "-c", "commit.gpgsign=false"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func resetState(t *testing.T) {
	t.Helper()
	t.Setenv("QBIT_JAY_CONTEXT_RANKER", "")
	t.Setenv("ENGRAM_CONTEXT_RANKER", "")
	clearCache()
	oldRun, oldTimeout, oldTTL := runGit, gitTimeout, cacheTTL
	t.Cleanup(func() { runGit, gitTimeout, cacheTTL = oldRun, oldTimeout, oldTTL; clearCache() })
}

func TestParseStatus(t *testing.T) {
	cases := []struct {
		name       string
		in         string
		wantBranch string
		wantFiles  []string
	}{
		{"branch with upstream", "## feat/website-v2...origin/feat/website-v2 [ahead 1]\n M internal/store/store.go\n?? docs/new.md\n", "feat/website-v2", []string{"internal/store/store.go", "docs/new.md"}},
		{"local branch only", "## main\n", "main", nil},
		{"no commits yet", "## No commits yet on feat/x\nA  a.go\n", "feat/x", []string{"a.go"}},
		{"initial commit", "## Initial commit on dev\n", "dev", nil},
		{"detached", "## HEAD (no branch)\n M a.go\n", "", []string{"a.go"}},
		{"rename and quotes", "## b\nR  old.go -> new.go\n M \"with space.go\"\n", "b", []string{"new.go", "with space.go"}},
		{"empty", "", "", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			branch, files := parseStatus([]byte(tc.in))
			if branch != tc.wantBranch || !reflect.DeepEqual(files, tc.wantFiles) {
				t.Fatalf("parseStatus = %q %q, want %q %q", branch, files, tc.wantBranch, tc.wantFiles)
			}
		})
	}
}

func TestBranchSignals(t *testing.T) {
	tokens, slug := branchSignals("feat/website-v2")
	if !reflect.DeepEqual(tokens, []string{"website"}) || slug != "website-v2" {
		t.Fatalf("feat/website-v2 -> %q %q", tokens, slug)
	}
	tokens, slug = branchSignals("main")
	if len(tokens) != 0 || slug != "" {
		t.Fatalf("generic branch must give no signal: %q %q", tokens, slug)
	}
	tokens, slug = branchSignals("fix/auth-token-refresh")
	if !reflect.DeepEqual(tokens, []string{"auth", "token", "refresh"}) || slug != "auth-token-refresh" {
		t.Fatalf("fix/auth-token-refresh -> %q %q", tokens, slug)
	}
}

func TestCollectFromRealRepo(t *testing.T) {
	needGit(t)
	resetState(t)
	gitTimeout = 5 * time.Second // CI machines spawn git slowly; only the signal content matters here
	root := t.TempDir()
	git(t, root, "init", "-q")
	git(t, root, "checkout", "-q", "-b", "feat/website-v2")
	sub := filepath.Join(root, "web", "checkout")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "cart.go"), []byte("package x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sig := Collect(sub)
	if !reflect.DeepEqual(sig.BranchTokens, []string{"website"}) || sig.BranchSlug != "website-v2" {
		t.Fatalf("branch signals: %+v", sig)
	}
	if !reflect.DeepEqual(sig.Subfolder, []string{"web", "checkout"}) {
		t.Fatalf("subfolder signals: %+v", sig)
	}
	if len(sig.ModifiedFiles) != 1 || sig.ModifiedFiles[0] != "web/checkout/cart.go" {
		t.Fatalf("modified files: %+v", sig.ModifiedFiles)
	}
}

func TestCollectFallsBackSilently(t *testing.T) {
	resetState(t)
	t.Run("not a repository", func(t *testing.T) {
		clearCache()
		runGit = func(context.Context, string, ...string) ([]byte, error) {
			t.Fatal("git must not run outside a repository")
			return nil, nil
		}
		if sig := Collect(t.TempDir()); sig.Active() {
			t.Fatalf("signals outside a repo: %+v", sig)
		}
	})
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Run("git error", func(t *testing.T) {
		clearCache()
		runGit = func(context.Context, string, ...string) ([]byte, error) { return nil, errors.New("boom") }
		if sig := Collect(root); sig.Active() {
			t.Fatalf("signals after git error: %+v", sig)
		}
	})
	t.Run("git missing", func(t *testing.T) {
		clearCache()
		runGit = func(context.Context, string, ...string) ([]byte, error) { return nil, exec.ErrNotFound }
		if sig := Collect(root); sig.Active() {
			t.Fatalf("signals without git: %+v", sig)
		}
	})
	t.Run("timeout", func(t *testing.T) {
		clearCache()
		gitTimeout = 20 * time.Millisecond
		runGit = func(ctx context.Context, _ string, _ ...string) ([]byte, error) {
			<-ctx.Done()
			return []byte("## feat/late\n M late.go\n"), ctx.Err()
		}
		start := time.Now()
		sig := Collect(root)
		if sig.Active() {
			t.Fatalf("a timed out git must contribute nothing: %+v", sig)
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("Collect took %v, the timeout is not enforced", elapsed)
		}
	})
}

func TestDefaultGitTimeoutIs50ms(t *testing.T) {
	if gitTimeout != 50*time.Millisecond {
		t.Fatalf("gitTimeout = %v, want 50ms", gitTimeout)
	}
}

func TestCollectIsCached(t *testing.T) {
	resetState(t)
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	runGit = func(context.Context, string, ...string) ([]byte, error) {
		calls.Add(1)
		return []byte("## feat/website-v2\n M a.go\n"), nil
	}
	first := Collect(root)
	second := Collect(root)
	if calls.Load() != 1 || !reflect.DeepEqual(first, second) {
		t.Fatalf("git ran %d times for two calls (want 1), signals equal=%v", calls.Load(), reflect.DeepEqual(first, second))
	}
	cacheTTL = 0
	Collect(root)
	if calls.Load() != 2 {
		t.Fatalf("an expired cache entry must run git again, calls=%d", calls.Load())
	}
	// Failures are cached too, so a slow git is not retried on every call.
	clearCache()
	cacheTTL = time.Minute
	calls.Store(0)
	runGit = func(context.Context, string, ...string) ([]byte, error) {
		calls.Add(1)
		return nil, errors.New("slow")
	}
	Collect(root)
	Collect(root)
	if calls.Load() != 1 {
		t.Fatalf("a failed git call must be cached, calls=%d", calls.Load())
	}
}

func TestRankerSelectionFromEnv(t *testing.T) {
	resetState(t)
	if got := RankerName(); got != "recency" {
		t.Fatalf("default ranker = %q, want recency (upstream's)", got)
	}
	t.Setenv("ENGRAM_CONTEXT_RANKER", "relevance")
	if got := RankerName(); got != "relevance" {
		t.Fatalf("ENGRAM_ fallback not honored: %q", got)
	}
	t.Setenv("QBIT_JAY_CONTEXT_RANKER", "recency")
	if got := RankerName(); got != "recency" {
		t.Fatalf("QBIT_JAY_ name must win: %q", got)
	}
	t.Setenv("QBIT_JAY_CONTEXT_RANKER", "nonsense")
	if got := RankerName(); got != "recency" {
		t.Fatalf("unknown value must select the default: %q", got)
	}
}

func TestApply(t *testing.T) {
	resetState(t)
	runGit = func(context.Context, string, ...string) ([]byte, error) { return nil, errors.New("no git") }
	var def store.ContextOptions
	Apply(&def, t.TempDir(), "ignored")
	if def.Ranker != nil || def.Signals.Active() {
		t.Fatalf("default must be upstream's (nil ranker, no signals): %+v", def)
	}
	t.Setenv("QBIT_JAY_CONTEXT_RANKER", "relevance")
	var opts store.ContextOptions
	Apply(&opts, t.TempDir(), "  pagos stripe  ")
	if opts.Ranker == nil || opts.Ranker.Name() != "relevance" || opts.Signals.Query != "pagos stripe" {
		t.Fatalf("relevance mode: ranker=%v signals=%+v", opts.Ranker, opts.Signals)
	}
	long := strings.Repeat("q", 2000)
	Apply(&opts, "", long)
	if len(opts.Signals.Query) != MaxQueryBytes {
		t.Fatalf("query must be capped at %d bytes, got %d", MaxQueryBytes, len(opts.Signals.Query))
	}
	t.Setenv("QBIT_JAY_CONTEXT_RANKER", "recency")
	opts = store.ContextOptions{}
	Apply(&opts, t.TempDir(), "ignored")
	if opts.Ranker != nil || opts.Signals.Active() {
		t.Fatalf("recency mode must leave upstream behavior (nil ranker, no signals): %+v", opts)
	}
}

func TestGitTimeoutFromEnv(t *testing.T) {
	resetState(t)
	for in, want := range map[string]time.Duration{
		"": 50 * time.Millisecond, "250": 250 * time.Millisecond, " 7 ": 7 * time.Millisecond,
		"0": 50 * time.Millisecond, "-5": 50 * time.Millisecond, "abc": 50 * time.Millisecond, "5000": 50 * time.Millisecond,
	} {
		t.Setenv("QBIT_JAY_CONTEXT_GIT_TIMEOUT_MS", in)
		if got := effectiveGitTimeout(); got != want {
			t.Fatalf("QBIT_JAY_CONTEXT_GIT_TIMEOUT_MS=%q -> %v, want %v", in, got, want)
		}
	}
	t.Setenv("QBIT_JAY_CONTEXT_GIT_TIMEOUT_MS", "")
	t.Setenv("ENGRAM_CONTEXT_GIT_TIMEOUT_MS", "120")
	if got := effectiveGitTimeout(); got != 120*time.Millisecond {
		t.Fatalf("ENGRAM_ fallback not honored: %v", got)
	}
}

func TestSignalsFromStatus(t *testing.T) {
	got := SignalsFromStatus("src/payment-webhook", "feat/payment-webhook", []string{"src/payment-webhook/handler.ts"})
	want := store.ContextSignals{
		Branch:        "feat/payment-webhook", // informational, for the report
		SubfolderPath: "src/payment-webhook",  // informational, for the report
		BranchTokens:  []string{"payment", "webhook"},
		BranchSlug:    "payment-webhook",
		Subfolder:     []string{"payment", "webhook"},
		ModifiedFiles: []string{"src/payment-webhook/handler.ts"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	for _, rel := range []string{"", ".", "../x"} {
		if g := SignalsFromStatus(rel, "main", nil); g.Active() {
			t.Fatalf("rel %q on a generic branch must give no signal, got %+v", rel, g)
		}
	}
}

func fakeRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestConcurrentCollectsShareOneGitRun(t *testing.T) {
	resetState(t)
	root := fakeRepo(t)
	gitTimeout = 10 * time.Second // the fake blocks past the 50 ms default
	var calls atomic.Int32
	release := make(chan struct{})
	runGit = func(context.Context, string, ...string) ([]byte, error) {
		calls.Add(1)
		<-release
		return []byte("## feat/website-v2\n M a.go\n"), nil
	}
	const callers = 12
	results := make([]store.ContextSignals, callers)
	var wg sync.WaitGroup
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); results[i] = Collect(root) }()
	}
	time.Sleep(100 * time.Millisecond) // let every caller reach the in-flight run
	close(release)
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("git ran %d times for %d concurrent callers of one directory, want 1", calls.Load(), callers)
	}
	for i, r := range results {
		if r.Branch != "feat/website-v2" || !reflect.DeepEqual(r, results[0]) {
			t.Fatalf("caller %d got %+v", i, r)
		}
	}
	// A different directory is not blocked by, or merged with, that one.
	other := fakeRepo(t)
	runGit = func(context.Context, string, ...string) ([]byte, error) {
		calls.Add(1)
		return []byte("## main\n"), nil
	}
	Collect(other)
	if calls.Load() != 2 {
		t.Fatalf("a second directory must run its own git, calls=%d", calls.Load())
	}
}

func TestConcurrentCollectsShareOneFailure(t *testing.T) {
	resetState(t)
	root := fakeRepo(t)
	gitTimeout = 10 * time.Second // the fake blocks past the 50 ms default
	var calls atomic.Int32
	release := make(chan struct{})
	runGit = func(context.Context, string, ...string) ([]byte, error) {
		calls.Add(1)
		<-release
		return nil, errors.New("slow")
	}
	var wg sync.WaitGroup
	states := make([]string, 6)
	for i := range states {
		wg.Add(1)
		go func() { defer wg.Done(); _, g := CollectStatus(root); states[i] = g.State }()
	}
	time.Sleep(100 * time.Millisecond)
	close(release)
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("a failing git ran %d times, want 1", calls.Load())
	}
	for _, s := range states {
		if s != GitError {
			t.Fatalf("states %v", states)
		}
	}
}

func TestCacheIsBoundedAndEvictsOneEntryNotAll(t *testing.T) {
	resetState(t)
	cacheTTL = time.Hour
	var calls atomic.Int32
	runGit = func(context.Context, string, ...string) ([]byte, error) {
		calls.Add(1)
		return []byte("## main\n"), nil
	}
	dirs := make([]string, maxCacheEntries+10)
	for i := range dirs {
		dirs[i] = fakeRepo(t)
		Collect(dirs[i])
		time.Sleep(time.Millisecond) // distinct timestamps on coarse clocks
	}
	cacheMu.Lock()
	size := len(cache)
	cacheMu.Unlock()
	if size > maxCacheEntries || size < maxCacheEntries-1 {
		t.Fatalf("cache holds %d entries, want it full at %d (bounded eviction, not a wipe)", size, maxCacheEntries)
	}
	before := calls.Load()
	for _, d := range dirs[len(dirs)-10:] {
		Collect(d)
	}
	if calls.Load() != before {
		t.Fatalf("the most recent entries were evicted: git ran %d more times", calls.Load()-before)
	}
	Collect(dirs[0]) // the oldest was the one evicted
	if calls.Load() != before+1 {
		t.Fatalf("the oldest entry should have been evicted and re-read, calls %d -> %d", before, calls.Load())
	}
}

func TestCapQueryKeepsMultibyteTextValid(t *testing.T) {
	// Spanish text: every accented letter is two bytes, so a cut at the byte
	// limit can land inside one.
	unit := "información de sesión, configuración y migración. "
	long := strings.Repeat(unit, 40)
	for _, q := range []string{long, "ñ" + long, strings.Repeat("ñ", MaxQueryBytes), strings.Repeat("é", MaxQueryBytes/2+7), strings.Repeat("🙂", 200)} {
		got := capQuery(q)
		if len(got) > MaxQueryBytes {
			t.Fatalf("capQuery returned %d bytes, over %d", len(got), MaxQueryBytes)
		}
		if !utf8.ValidString(got) || strings.ContainsRune(got, utf8.RuneError) {
			t.Fatalf("capQuery cut a rune in half: %q", got[len(got)-8:])
		}
		if !strings.HasPrefix(strings.TrimSpace(q), got) {
			t.Fatal("capQuery must return a prefix of the query")
		}
	}
	if got := capQuery(strings.Repeat("ñ", MaxQueryBytes/2)); len(got) != MaxQueryBytes {
		t.Fatalf("exactly fitting multibyte text must be kept whole, got %d bytes", len(got))
	}
	if got := capQuery(strings.Repeat("ñ", MaxQueryBytes/2+1)); len(got) != MaxQueryBytes {
		t.Fatalf("an odd cut must step back to the rune boundary, got %d bytes", len(got))
	}
	if got := truncateUTF8("año", 2); got != "a" {
		t.Fatalf("truncateUTF8(año, 2) = %q, want a", got)
	}
	if got := truncateUTF8("año", 3); got != "añ" {
		t.Fatalf("truncateUTF8(año, 3) = %q, want añ", got)
	}
	if got := truncateUTF8("año", 0); got != "" {
		t.Fatalf("truncateUTF8(año, 0) = %q", got)
	}
	if got := truncateUTF8("ab", 5); got != "ab" {
		t.Fatalf("short strings pass through, got %q", got)
	}
}

// Collect and clearCache are test helpers: production code calls
// CollectStatus, and only the eval build needs to clear the cache.
func Collect(dir string) store.ContextSignals {
	sig, _ := CollectStatus(dir)
	return sig
}

func clearCache() {
	cacheMu.Lock()
	cache = map[string]cacheEntry{}
	cacheMu.Unlock()
}
