//go:build eval

package eval

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// TestE4SaveTrace writes what every save of one E4 stream returned, one line per
// save, with the random parts masked (sync ids, judgment ids, review dates), so
// two builds can be compared save by save with cmp or diff (M9 T4 speed: a
// faster twin lookup must give the same candidates, marks and text).
//
//	QBIT_JAY_E4_TRACE=<file> QBIT_JAY_E4_TRACE_STREAM=dev|heldout|heldout2 \
//	  [QBIT_JAY_SAVE_DEDUPE=candidates] [QBIT_JAY_E4_BACKGROUND=2000] \
//	  go test -tags eval ./internal/qbit/eval/ -run TestE4SaveTrace -v
func TestE4SaveTrace(t *testing.T) {
	path := os.Getenv("QBIT_JAY_E4_TRACE")
	if path == "" {
		t.Skip("set QBIT_JAY_E4_TRACE=<file>")
	}
	var st *E4Stream
	switch name := os.Getenv("QBIT_JAY_E4_TRACE_STREAM"); name {
	case "dev", "":
		st = GenerateE4(DefaultE4Seed, DefaultE4Families)
	case "heldout", "heldout2":
		file := "e4_heldout.json"
		if name == "heldout2" {
			file = "e4_heldout2.json"
		}
		h, _, err := LoadE4Heldout(filepath.Join("testdata", file))
		if err != nil {
			t.Fatal(err)
		}
		if h == nil {
			t.Fatalf("%s is empty", file)
		}
		st = h
	default:
		t.Fatalf("unknown stream %q", name)
	}
	rep, err := replayE4(filepath.Join(e4Env(t), "trace"), st, e4IntEnv("QBIT_JAY_E4_BACKGROUND", 2000))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	for i, r := range rep.recs {
		if r.Err != "" {
			t.Fatalf("save %d failed: %s", i, r.Err)
		}
		var env any
		if err := json.Unmarshal([]byte(r.Text), &env); err != nil {
			t.Fatalf("save %d: %v", i, err)
		}
		line, err := json.Marshal(maskRandom(env))
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&out, "%d %s\n", i, line)
	}
	if err := os.WriteFile(path, out.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("%d saves written to %s (%s)", len(rep.recs), path, rep.dedupe)
}

// maskRandom blanks the fields that differ from run to run.
func maskRandom(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			switch k {
			case "sync_id", "judgment_id", "review_after":
				x[k] = "-"
			default:
				x[k] = maskRandom(e)
			}
		}
		return x
	case []any:
		for i, e := range x {
			x[i] = maskRandom(e)
		}
		return x
	}
	return v
}
