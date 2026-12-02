//go:build eval && m11trace

package eval

import "github.com/qbitdevz/qbit-jay/internal/store"

// TracedStat is the cost of one SQL statement text, as recorded by the scratch
// tracing shim (build tag m11trace, see scripts/qbit/m11-profile.sh).
type TracedStat struct {
	SQL     string
	Calls   int64
	TotalMs float64
	Rows    int64
	Sample  []any
}

const traceAvailable = true

func traceReset() { store.M11TraceReset() }

func traceSnapshot() []TracedStat {
	var out []TracedStat
	for _, s := range store.M11TraceSnapshot() {
		out = append(out, TracedStat{SQL: s.SQL, Calls: s.Calls, TotalMs: float64(s.Total.Microseconds()) / 1000, Rows: s.Rows, Sample: s.Sample})
	}
	return out
}
