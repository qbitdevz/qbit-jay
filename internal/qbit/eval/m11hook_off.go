//go:build eval && !m11trace

package eval

// TracedStat is the cost of one SQL statement text, as recorded by the scratch
// tracing shim (build tag m11trace, see scripts/qbit/m11-profile.sh).
type TracedStat struct {
	SQL     string
	Calls   int64
	TotalMs float64
	Rows    int64
	Sample  []any
}

const traceAvailable = false

func traceReset()                 {}
func traceSnapshot() []TracedStat { return nil }
