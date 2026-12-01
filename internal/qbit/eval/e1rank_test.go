//go:build eval

package eval

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strings"
	"testing"
	"text/tabwriter"
	"time"
)

func auditedPlans(c *Corpus) []SessionPlan {
	var out []SessionPlan
	for _, p := range Plan(c) {
		if p.Ended && len(p.Prompts) > 0 && len(p.Revises) > 0 {
			out = append(out, p)
		}
	}
	return out
}

func TestSignalsForIsDeterministicAndDoesNotLeakTheAnswer(t *testing.T) {
	c := Generate(DefaultSeed, 1200)
	plans := auditedPlans(c)
	if len(plans) < 20 {
		t.Fatalf("only %d sessions", len(plans))
	}
	empty := SignalWorld{Name: "none"}
	for _, p := range plans {
		a, b := SignalsFor(c, p, SignalWorlds[0]), SignalsFor(c, p, SignalWorlds[0])
		if fmt.Sprint(a) != fmt.Sprint(b) {
			t.Fatalf("%s: not deterministic: %+v vs %+v", p.ID, a, b)
		}
		all := fmt.Sprintf("%+v", SignalsFor(c, p, SignalWorlds[1]))
		for _, rv := range p.Revises {
			m := c.Memories[rv.Mem]
			if strings.Contains(all, m.Key) || strings.Contains(all, m.Title) || strings.Contains(all, m.TopicKey) && m.TopicKey != "" {
				t.Fatalf("%s: signals leak the needed memory %s: %s", p.ID, m.Key, all)
			}
		}
		if z := SignalsFor(c, p, empty); z.Branch != "" || z.Rel != "" || len(z.Files) > 0 {
			t.Fatalf("%s: a world with Share 0 still has git signals: %+v", p.ID, z)
		}
		// The ideal world names the component the session works on.
		ideal := SignalsFor(c, p, SignalWorlds[1])
		comp := c.Memories[p.Revises[0].Mem].Comp
		if want := "src/" + slug(components[comp].en); ideal.Rel != want {
			t.Fatalf("%s: ideal subfolder %q, want %q", p.ID, ideal.Rel, want)
		}
	}
}

func TestRankStrategiesOnASmallCorpus(t *testing.T) {
	c := Generate(DefaultSeed, 1200)
	res, err := RunE1Rank(c, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	base, err := RunE1(c, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if res.Sessions != base.Sessions || res.Sessions < 20 {
		t.Fatalf("sessions %d, E1 %d", res.Sessions, base.Sessions)
	}
	// The recency strategy is E1's own measurement.
	for _, r := range base.Rows {
		got, ok := res.Row(stratRecency, r.Budget)
		if !ok || got.Hit != r.Hit || got.Recall != r.Recall || got.MeanBytes != r.MeanBytes {
			t.Fatalf("recency at %d: %+v, E1 says %+v", r.Budget, got, r)
		}
	}
	for _, r := range res.Rows {
		// Same byte budget: relevance never injects more than recency.
		if r.BytesOver != 0 {
			t.Errorf("%s at %d: %d sessions larger than recency", r.Strategy, r.Budget, r.BytesOver)
		}
		rec, _ := res.Row(stratRecency, r.Budget)
		if r.MeanBytes > rec.MeanBytes+1e-9 {
			t.Errorf("%s at %d: mean bytes %.0f > recency %.0f", r.Strategy, r.Budget, r.MeanBytes, rec.MeanBytes)
		}
	}
	// With the signals removed the ranker is recency: same observations in
	// every session, same hit rate (only empty sessions are omitted).
	for _, b := range E1Budgets {
		none, _ := res.Row(stratNone, b)
		rec, _ := res.Row(stratRecency, b)
		if none.ObsDiffer != 0 || none.Hit != rec.Hit || none.Recall != rec.Recall {
			t.Errorf("fallback at %d differs from recency: %+v vs %+v", b, none, rec)
		}
	}
	// Good signals do something: the ideal world with git signals and a query
	// changes at least some contexts.
	row, ok := res.Row("relevance, ideal, git signals + query", 16384)
	if !ok || row.ObsDiffer == 0 {
		t.Errorf("ideal signals changed no context: %+v", row)
	}
}

// TestEvalM3 measures S8 (spec M3 acceptance): hit rate, injected bytes and
// context latency of the relevance ranker against recency, and the cost of the
// git signal. Sizes: QBIT_JAY_EVAL_SIZES (default 1000,10000). Set
// QBIT_JAY_EVAL_M3=1 to run it (it replays the corpus again and takes minutes
// at 10,000), QBIT_JAY_EVAL_M3_JSON to write the numbers.
func TestEvalM3(t *testing.T) {
	if os.Getenv("QBIT_JAY_EVAL_M3") != "1" {
		t.Skip("set QBIT_JAY_EVAL_M3=1 to run the M3 evaluation")
	}
	type out struct {
		E1      []RankResult  `json:"e1_with_signals"`
		Latency []RankLatency `json:"context_latency"`
		Git     []GitCost     `json:"git_signal_cost"`
	}
	var o out
	for _, size := range sizesFromEnv(t) {
		if size > 10000 {
			t.Fatalf("size %d: E1 replay is only run up to 10000", size)
		}
		start := time.Now()
		res, err := RunE1Rank(Generate(seedFromEnv(), size), t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("E1 with signals, %d memories: %.0f s", size, time.Since(start).Seconds())
		o.E1 = append(o.E1, res)
		e := flat(t, size)
		lat, err := RunRankLatency(e.l, e.c, 200, 3)
		if err != nil {
			t.Fatal(err)
		}
		o.Latency = append(o.Latency, lat)
	}
	g, err := RunGitCost(t.TempDir(), 300, 30, []int{0, 2000})
	if err != nil {
		t.Fatal(err)
	}
	o.Git = g

	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Println("\nM3 E1 with signals (hit rate = sessions with >=1 needed memory in the context)")
	fmt.Fprintln(tw, "size\tsessions\tstrategy\tbudget\thit rate\tvs recency\trecall\tmean bytes\tbytes>recency\tobs differ")
	for _, r := range o.E1 {
		for _, row := range r.Rows {
			rec, _ := r.Row(stratRecency, row.Budget)
			b := fmt.Sprint(row.Budget)
			if row.Budget == 0 {
				b = "unbounded"
			}
			fmt.Fprintf(tw, "%d\t%d\t%s\t%s\t%s\t%+.1f pts\t%s\t%.0f\t%d\t%d\n", r.Size, r.Sessions, row.Strategy, b,
				pct(row.Hit), (row.Hit-rec.Hit)*100, pct(row.Recall), row.MeanBytes, row.BytesOver, row.ObsDiffer)
		}
		for _, w := range r.Worlds {
			cv := r.SignalCoverage[w.Name]
			fmt.Fprintf(tw, "%d\t\tworld %s: share %.2f noise %.2f\t\t\t\t\t\tbranch %s files %s subfolder %s\t\n", r.Size, w.Name, w.Share, w.Noise, pct(cv[0]), pct(cv[1]), pct(cv[2]))
		}
	}
	_ = tw.Flush()
	fmt.Println("\nM3 context latency (FormatContextWithOptions, 16384 bytes, interleaved)")
	fmt.Fprintln(tw, "size\tstrategy\tp50 ms\tp95 ms\tp95 vs recency\tround p95 ms\tmean bytes")
	for _, l := range o.Latency {
		for _, n := range LatencyNames {
			fmt.Fprintf(tw, "%d\t%s\t%.2f\t%.2f\t%+.1f%%\t%v\t%.0f\n", l.Size, n, l.P50[n], l.P95[n], (l.P95[n]/l.P95[LatRecency]-1)*100, roundAll(l.RoundP95[n]), l.Bytes[n])
		}
	}
	_ = tw.Flush()
	fmt.Println("\nM3 git signal cost (ctxrank.Collect, cold cache, temporary repository)")
	fmt.Fprintln(tw, "tracked files\ttimeout ms\tcalls\tsucceeded\tp50 ms\tp95 ms\tsucceeded p50 ms\tcached call p50 ms")
	for _, g := range o.Git {
		fmt.Fprintf(tw, "%d\t%d\t%d\t%d\t%.1f\t%.1f\t%.1f\t%.3f\n", g.Files, g.TimeoutMS, g.Calls, g.Succeeded, g.P50ms, g.P95ms, g.OKP50ms, g.CachedP50ms)
	}
	_ = tw.Flush()
	if path := os.Getenv("QBIT_JAY_EVAL_M3_JSON"); path != "" {
		data, err := json.MarshalIndent(o, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(data, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func roundAll(v []float64) []float64 {
	out := make([]float64, len(v))
	for i, x := range v {
		out[i] = math.Round(x*100) / 100
	}
	return out
}

// BenchmarkContextRank times the context strategies on a flat corpus (10,000
// memories, 100,000 with QBIT_JAY_EVAL_100K=1), signals injected. Use
// -cpuprofile with -bench 'ContextRank/.../relevance' to see where it goes.
func BenchmarkContextRank(b *testing.B) {
	for _, size := range benchSizes(b) {
		e := flat(b, size)
		byProject := map[string][]SessionSignals{}
		for _, p := range auditedPlans(e.c) {
			byProject[p.Project] = append(byProject[p.Project], SignalsFor(e.c, p, SignalWorlds[0]))
		}
		for _, name := range LatencyNames {
			b.Run(fmt.Sprintf("n=%d/%s", size, strings.NewReplacer(", ", "-", " ", "-", "(", "", ")", "").Replace(name)), func(b *testing.B) {
				for i := 0; i < b.N; i++ {
					proj := projects[i%len(projects)].name
					var ss SessionSignals
					if pool := byProject[proj]; len(pool) > 0 {
						ss = pool[(i/len(projects))%len(pool)]
					}
					if _, err := e.l.Store.FormatContextWithOptions(proj, "", latencyOptions(name, ss)); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
