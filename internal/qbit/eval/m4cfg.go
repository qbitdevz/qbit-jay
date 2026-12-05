//go:build eval

package eval

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/qbitdevz/qbit-jay/internal/store"
)

// M4 T6 (S10): the eval stores open with the product's semantic search when
// QBIT_JAY_SEMANTIC=auto and QBIT_JAY_SEMANTIC_DIR names the installed model
// directory (<data dir>/semantic after `qbit-jay semantic install`). The
// background worker is on, as in `mcp` and `serve`. These helpers use
// reflection and no fork-only symbol, so the file also compiles on the upstream
// tree (where they do nothing).

// m4SemanticOn reports whether the environment asks for the semantic mode.
func m4SemanticOn() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("QBIT_JAY_SEMANTIC")), "auto")
}

// m4SetSemantic applies QBIT_JAY_SEMANTIC to the store config when the tree has it.
func m4SetSemantic(cfg *store.Config) error {
	if !m4SemanticOn() {
		return nil
	}
	v := reflect.ValueOf(cfg).Elem()
	mode := v.FieldByName("Semantic")
	if !mode.IsValid() {
		return nil
	}
	mode.SetString("auto")
	v.FieldByName("SemanticDir").SetString(os.Getenv("QBIT_JAY_SEMANTIC_DIR"))
	v.FieldByName("SemanticBackground").SetBool(true)
	// QBIT_JAY_M4_FLOOR sets the minimum cosine of an appended hit (the sweep that
	// chose the floor, on E2 dev only); unset leaves the product's default.
	if raw := strings.TrimSpace(os.Getenv("QBIT_JAY_M4_FLOOR")); raw != "" {
		if f := v.FieldByName("SemanticMinCosine"); f.IsValid() {
			x, err := strconv.ParseFloat(raw, 64)
			if err != nil {
				return fmt.Errorf("QBIT_JAY_M4_FLOOR=%q is not a number", raw)
			}
			f.SetFloat(x)
		}
	}
	return nil
}

// m4MatchOf reads the Match marker of a search result (fork only; "" upstream).
func m4MatchOf(res any) []string {
	rv := reflect.ValueOf(res)
	if rv.Kind() != reflect.Slice {
		return nil
	}
	out := make([]string, rv.Len())
	for i := range out {
		if f := rv.Index(i).FieldByName("Match"); f.IsValid() {
			out[i] = f.String()
		}
	}
	return out
}

// m4WaitSemantic, with the semantic mode on, waits until the model is loaded and
// the in-memory index answers: a query that matches nothing lexically comes
// back filled with semantic hits. Without the mode it returns at once.
func m4WaitSemantic(tb testing.TB, l *Loaded) time.Duration {
	tb.Helper()
	if !m4SemanticOn() {
		return 0
	}
	start := time.Now()
	// With a floor, a query about nothing is no longer answered by the append, so
	// the probe is a set of queries; if none is answered by semantic hits within
	// 20 s the index is taken as ready (the caller has waited for every vector).
	probes := []string{"xkqzvw plorbit", "cache invalidation bug", "configuracion de la base de datos"}
	for time.Since(start) < 3*time.Minute {
		for _, q := range probes {
			res, err := l.Store.SearchPreviewsContext(context.Background(), q, store.SearchOptions{Limit: 10, MatchMode: "all"})
			if err == nil {
				for _, m := range m4MatchOf(res) {
					if m == "semantic" {
						return time.Since(start)
					}
				}
			}
		}
		if time.Since(start) > 20*time.Second {
			return time.Since(start)
		}
		time.Sleep(50 * time.Millisecond)
	}
	tb.Fatal("the semantic index never answered (model not installed or not loaded?)")
	return 0
}

// m4ProcMem returns the resident set and its peak, in kB, from /proc/self/status
// (Linux; zeros elsewhere).
func m4ProcMem() (rss, hwm float64) {
	raw, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0, 0
	}
	for _, line := range strings.Split(string(raw), "\n") {
		var dst *float64
		switch {
		case strings.HasPrefix(line, "VmRSS:"):
			dst = &rss
		case strings.HasPrefix(line, "VmHWM:"):
			dst = &hwm
		default:
			continue
		}
		f := strings.Fields(line)
		if len(f) >= 2 {
			var n float64
			for _, c := range f[1] {
				n = n*10 + float64(c-'0')
			}
			*dst = n
		}
	}
	return rss, hwm
}
