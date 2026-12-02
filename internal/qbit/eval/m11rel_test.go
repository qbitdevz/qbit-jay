//go:build eval

package eval

// Fork-only: the relevance ranker (M3) does not exist upstream, so
// scripts/qbit/m11-profile.sh leaves this file, e1rank*.go and e3rank.go out of
// the upstream copy.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// relSignalPool is the per-project pool of injected signals RunRankLatency
// uses (realistic world, audited sessions).
func relSignalPool(c *Corpus) map[string][]SessionSignals {
	by := map[string][]SessionSignals{}
	for _, p := range Plan(c) {
		if p.Ended && len(p.Prompts) > 0 && len(p.Revises) > 0 {
			by[p.Project] = append(by[p.Project], SignalsFor(c, p, SignalWorlds[0]))
		}
	}
	return by
}

// TestM11Relevance times mem_context at the store level for the four M3
// strategies (recency, relevance with signals removed, with injected git
// signals, with git signals and a query), interleaved call by call, on a copy
// of the built database. Set QBIT_JAY_M11_DDL to add scratch indexes to the
// copy (the covering-index experiment of M3 L12). With the tracing shim it also
// prints the statements of the relevance path by time.
func TestM11Relevance(t *testing.T) {
	root := m11DB(t)
	calls, rounds := 100, 3
	if v := os.Getenv("QBIT_JAY_M11_REL"); v != "" {
		parts := strings.Split(v, ",")
		if len(parts) == 2 {
			calls, _ = strconv.Atoi(parts[0])
			rounds, _ = strconv.Atoi(parts[1])
		}
	}
	label := os.Getenv("QBIT_JAY_EVAL_LABEL")
	if label == "" {
		label = "unlabelled"
	}
	for _, size := range sizesFromEnv(t) {
		l, c, openMs, prepMs := m11Copy(t, root, size)
		res, err := RunRankLatency(l, c, calls, rounds)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Printf("\n%s n=%d relevance latency (calls=%d rounds=%d, ddl=%q, analyze=%q, prepare %.0f ms, open %.0f ms)\n",
			label, size, calls, rounds, os.Getenv("QBIT_JAY_M11_DDL"), os.Getenv("QBIT_JAY_M11_ANALYZE"), prepMs, openMs)
		fmt.Printf("%-52s %9s %9s %10s  %s\n", "strategy", "p50 ms", "p95 ms", "mean bytes", "round p95 ms")
		for _, name := range LatencyNames {
			fmt.Printf("%-52s %9.2f %9.2f %10.0f  %v\n", name, res.P50[name], res.P95[name], res.Bytes[name], res.RoundP95[name])
		}
		if out := os.Getenv("QBIT_JAY_M11_OUT"); out != "" {
			ext := filepath.Ext(out)
			path := strings.TrimSuffix(out, ext) + fmt.Sprintf("-rel-n%d", size) + ext
			data, _ := json.MarshalIndent(map[string]any{"label": label, "size": size, "ddl": os.Getenv("QBIT_JAY_M11_DDL"),
				"analyze": os.Getenv("QBIT_JAY_M11_ANALYZE"), "latency": res}, "", "  ")
			if err := os.WriteFile(path, append(data, '\n'), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if !traceAvailable {
			continue
		}
		pool := relSignalPool(c)
		const traced = 40
		for _, name := range []string{LatRecency, LatSignals, LatSigQuery} {
			traceReset()
			for i := 0; i < traced; i++ {
				proj := projects[i%len(projects)].name
				var ss SessionSignals
				if p := pool[proj]; len(p) > 0 {
					ss = p[(i/len(projects))%len(p)]
				}
				if _, err := l.Store.FormatContextWithOptions(proj, "", latencyOptions(name, ss)); err != nil {
					t.Fatal(err)
				}
			}
			fmt.Printf("\n--- statements by time, %s, %d calls ---\n", name, traced)
			var total float64
			stats := traceSnapshot()
			for _, s := range stats {
				total += s.TotalMs
			}
			fmt.Printf("sum of statements: %.3f ms per call\n", total/traced)
			for i, s := range stats {
				if i >= 7 {
					break
				}
				fmt.Printf("%7.3f ms/call  %5.1f stmts/call  %8.1f rows/call  %s\n", s.TotalMs/traced, float64(s.Calls)/traced, float64(s.Rows)/traced, short(s.SQL, 200))
				if name == LatSigQuery && i < 4 {
					fmt.Print(explain(l.RawDB(), s))
				}
			}
		}
	}
}
