//go:build eval

package eval

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// R3-001: a failure must be found in the encoded response whatever Go type the
// handler used for the result.
func TestCallErrorReadsTheEncodedResponse(t *testing.T) {
	for _, c := range []struct {
		name, body, want string
	}{
		{"ok", `{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"fine"}]}}`, ""},
		{"tool error", `{"jsonrpc":"2.0","id":1,"result":{"isError":true,"content":[{"type":"text","text":"boom"}]}}`, "tool error: boom"},
		{"rpc error", `{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"no such tool"}}`, "rpc error: no such tool"},
		{"neither", `{"jsonrpc":"2.0","id":1}`, "neither result nor error"},
		{"garbage", `not json`, "undecodable"},
	} {
		err := callError([]byte(c.body))
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: unexpected error %v", c.name, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: error %v, want it to contain %q", c.name, err, c.want)
		}
	}
}

func TestM11HandlerCountsFailedCalls(t *testing.T) {
	l, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	c := Generate(seedFromEnv(), 600) // above the loader's ANALYZE point
	if err := l.LoadFlat(c); err != nil {
		t.Fatal(err)
	}
	h := newM11Handler(l.Store)
	if _, err := h.call(m11Request(1, "mem_context", map[string]any{"project": c.Memories[0].Project})); err != nil {
		t.Fatalf("a valid call failed: %v", err)
	}
	if _, err := h.call(m11Request(2, "no_such_tool", map[string]any{})); err == nil {
		t.Error("an unknown tool was timed as a success")
	}
	if _, err := h.call(m11Request(3, "mem_context", map[string]any{"project": "no-such-project"})); err == nil {
		t.Error("a tool error (unknown project) was timed as a success")
	}
}

// R3-002: partial results reach the file.
func TestWriteM11ResultKeepsPartialResults(t *testing.T) {
	out := filepath.Join(t.TempDir(), "m11-x-r1.json")
	res := M11Result{Label: "x", Size: 10000, Ops: map[M11Op]OpStats{OpMCPSearch: {N: 3, Errors: 2}}}
	if err := writeM11Result(out, res); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(out), "m11-x-r1-n10000.json"))
	if err != nil {
		t.Fatal(err)
	}
	var back M11Result
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	if back.Ops[OpMCPSearch].Errors != 2 || back.Size != 10000 {
		t.Fatalf("round trip lost the partial result: %+v", back)
	}
}

// R3-003: inputs that would leave a profiler with nothing to stop.
func TestParseM11Samples(t *testing.T) {
	good, err := parseM11Samples("500,240,200,30")
	if err != nil || good != DefaultM11Sizes {
		t.Fatalf("defaults: %+v, %v", good, err)
	}
	if got, err := parseM11Samples("5,5,5,0"); err != nil || got.Warmup != 0 {
		t.Fatalf("zero warm-up must be accepted: %+v, %v", got, err)
	}
	for _, bad := range []string{"", "1,2,3", "0,5,5,1", "5,0,5,1", "5,5,0,1", "5,5,5,x", "5,5,5,-1"} {
		if _, err := parseM11Samples(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestProfilerStopWithoutStartDoesNotPanic(t *testing.T) {
	p := profiler(t, t.TempDir(), "x")
	p(OpMCPSearch, false)
}

func TestRunM11StopsProfilingOnlyWhatStarted(t *testing.T) {
	l, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	c := Generate(seedFromEnv(), 600)
	if err := l.LoadFlat(c); err != nil {
		t.Fatal(err)
	}
	starts, stops := 0, 0
	// Warm-up larger than the sample count: the first timed call is still
	// reached, so every start has its stop.
	_, err = RunM11(l, c, M11Sizes{Searches: 2, Contexts: 2, Saves: 2, Warmup: 5}, func(op M11Op, start bool) {
		if start {
			starts++
		} else {
			stops++
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if starts != stops || starts != len(M11Ops) {
		t.Fatalf("starts %d, stops %d, want %d each", starts, stops, len(M11Ops))
	}
}
