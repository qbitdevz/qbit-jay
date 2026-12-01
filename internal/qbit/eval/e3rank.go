//go:build eval

package eval

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"time"

	"github.com/qbitdevz/qbit-jay/internal/qbit/ctxrank"
	"github.com/qbitdevz/qbit-jay/internal/store"
)

// RankLatency is the context latency of the strategies over the same loaded
// corpus, interleaved call by call so machine drift hits all of them alike.
type RankLatency struct {
	Size   int                `json:"size"`
	Calls  int                `json:"calls_per_strategy_per_round"`
	Rounds int                `json:"rounds"`
	P50    map[string]float64 `json:"p50_ms"`
	P95    map[string]float64 `json:"p95_ms"`
	// RoundP95 is the p95 of each round, to show the run-to-run spread.
	RoundP95 map[string][]float64 `json:"round_p95_ms"`
	Bytes    map[string]float64   `json:"mean_bytes"`
}

// Latency strategy names.
const (
	LatRecency  = "recency"
	LatNone     = "relevance, signals removed"
	LatSignals  = "relevance, git signals (injected, no git)"
	LatSigQuery = "relevance, git signals + query (injected, no git)"
)

// LatencyNames lists the latency strategies in report order.
var LatencyNames = []string{LatRecency, LatNone, LatSignals, LatSigQuery}

// RunRankLatency times FormatContextWithOptions (what mem_context calls) at
// the 16384-byte default budget on a flat corpus. Signals come from the audited
// sessions of the "realistic" world, cycled per project; they are injected, so
// this is the ranker's own cost and does not include git. Each iteration runs
// every strategy once, rotating the order.
func RunRankLatency(l *Loaded, c *Corpus, calls, rounds int) (RankLatency, error) {
	byProject := map[string][]SessionSignals{}
	for _, p := range Plan(c) {
		if p.Ended && len(p.Prompts) > 0 && len(p.Revises) > 0 {
			byProject[p.Project] = append(byProject[p.Project], SignalsFor(c, p, SignalWorlds[0]))
		}
	}
	res := RankLatency{Size: len(c.Memories), Calls: calls, Rounds: rounds,
		P50: map[string]float64{}, P95: map[string]float64{}, RoundP95: map[string][]float64{}, Bytes: map[string]float64{}}
	all := map[string][]time.Duration{}
	bytesSum := map[string]int{}
	const warmup = 20
	for round := range rounds {
		per := map[string][]time.Duration{}
		for i := -warmup; i < calls; i++ {
			j := i + warmup
			proj := projects[j%len(projects)].name
			var ss SessionSignals
			if pool := byProject[proj]; len(pool) > 0 {
				ss = pool[(j/len(projects)+round*7)%len(pool)]
			}
			for k := range LatencyNames {
				name := LatencyNames[(k+j)%len(LatencyNames)]
				t := time.Now()
				text, err := l.Store.FormatContextWithOptions(proj, "", latencyOptions(name, ss))
				d := time.Since(t)
				if err != nil {
					return res, fmt.Errorf("context %s %s: %w", proj, name, err)
				}
				if i >= 0 {
					per[name] = append(per[name], d)
					all[name] = append(all[name], d)
					bytesSum[name] += len(text)
				}
			}
		}
		for _, name := range LatencyNames {
			res.RoundP95[name] = append(res.RoundP95[name], percentile(per[name], 0.95))
		}
	}
	for _, name := range LatencyNames {
		res.P50[name], res.P95[name] = percentile(all[name], 0.50), percentile(all[name], 0.95)
		if len(all[name]) > 0 {
			res.Bytes[name] = float64(bytesSum[name]) / float64(len(all[name]))
		}
	}
	return res, nil
}

// GitCost is the cost of the git signal (ctxrank.Collect with a cold cache)
// against a temporary repository on this machine.
type GitCost struct {
	Files     int     `json:"tracked_files"`
	TimeoutMS int     `json:"timeout_ms"`
	Calls     int     `json:"calls"`
	Succeeded int     `json:"succeeded"`
	P50ms     float64 `json:"p50_ms"`
	P95ms     float64 `json:"p95_ms"`
	// OKP50ms is the median over the calls that returned signals.
	OKP50ms     float64 `json:"succeeded_p50_ms"`
	CachedP50ms float64 `json:"cached_call_p50_ms"`
}

func runGitCmd(dir string, args ...string) error {
	full := append([]string{"-C", dir, "-c", "user.email=eval@example.com", "-c", "user.name=eval", "-c", "commit.gpgsign=false"}, args...)
	if out, err := exec.Command("git", full...).CombinedOutput(); err != nil {
		return fmt.Errorf("git %v: %v\n%s", args, err, out)
	}
	return nil
}

// RunGitCost builds a repository of `files` tracked files under root (a fresh
// temporary directory), modifies a few, and times ctxrank.Collect cold for each
// timeout in timeoutsMS (0 = the shipping default, no override). The
// environment variable is restored afterwards.
func RunGitCost(root string, files, calls int, timeoutsMS []int) ([]GitCost, error) {
	repo := filepath.Join(root, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		return nil, err
	}
	if err := runGitCmd(repo, "init", "-q", "-b", "feat/website-v2"); err != nil {
		return nil, err
	}
	for i := range files {
		dir := filepath.Join(repo, "src", fmt.Sprintf("pkg%02d", i%20))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("file%03d.ts", i)), []byte(fmt.Sprintf("export const v%d = %d\n", i, i)), 0o644); err != nil {
			return nil, err
		}
	}
	if err := runGitCmd(repo, "add", "-A"); err != nil {
		return nil, err
	}
	if err := runGitCmd(repo, "commit", "-q", "-m", "init"); err != nil {
		return nil, err
	}
	for i := range 5 {
		p := filepath.Join(repo, "src", fmt.Sprintf("pkg%02d", i), fmt.Sprintf("file%03d.ts", i))
		if err := os.WriteFile(p, []byte("export const changed = true\n"), 0o644); err != nil {
			return nil, err
		}
	}
	if err := os.WriteFile(filepath.Join(repo, "src", "new.ts"), []byte("new\n"), 0o644); err != nil {
		return nil, err
	}

	const envName = "QBIT_JAY_CONTEXT_GIT_TIMEOUT_MS"
	prev, had := os.LookupEnv(envName)
	defer func() {
		if had {
			_ = os.Setenv(envName, prev)
		} else {
			_ = os.Unsetenv(envName)
		}
		ctxrank.ClearCache()
	}()
	var out []GitCost
	for _, ms := range timeoutsMS {
		eff := 50
		if ms > 0 {
			_ = os.Setenv(envName, fmt.Sprint(ms))
			eff = ms
		} else {
			_ = os.Unsetenv(envName)
		}
		gc := GitCost{Files: files, TimeoutMS: eff, Calls: calls}
		var all, ok, cached []time.Duration
		for range calls {
			ctxrank.ClearCache()
			t := time.Now()
			sig, _ := ctxrank.CollectStatus(repo)
			d := time.Since(t)
			all = append(all, d)
			if len(sig.ModifiedFiles) > 0 && len(sig.BranchTokens) > 0 {
				gc.Succeeded++
				ok = append(ok, d)
			}
			t = time.Now()
			_, _ = ctxrank.CollectStatus(repo)
			cached = append(cached, time.Since(t))
		}
		gc.P50ms, gc.P95ms = percentile(all, 0.5), percentile(all, 0.95)
		gc.OKP50ms = percentile(ok, 0.5)
		gc.CachedP50ms = percentile(cached, 0.5)
		out = append(out, gc)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].TimeoutMS < out[j].TimeoutMS })
	return out, nil
}

// latencyOptions builds the options of one latency strategy.
func latencyOptions(name string, ss SessionSignals) store.ContextOptions {
	o := store.ContextOptions{MaxBytes: 16384, Pinned: 20}
	if name != LatRecency {
		o.Ranker = store.RelevanceContextRanker{}
	}
	switch name {
	case LatSignals:
		o.Signals = ss.Signals(partGit)
	case LatSigQuery:
		o.Signals = ss.Signals(partGit | partQuery)
	}
	return o
}
