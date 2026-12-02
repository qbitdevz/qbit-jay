//go:build eval

package eval

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// TestM41DumpRanks writes, for every E2 and held-out query, the rank of the
// target memory (0 = not in the first 10) through the product search, in both
// match modes, one line each: "set|mode|index|rank". Run it on two trees and
// compare the files to find queries that lost their top-5 result.
//
//	QBIT_JAY_M41_RANKS=<file> go test -tags eval -run TestM41DumpRanks ./internal/qbit/eval/
func TestM41DumpRanks(t *testing.T) {
	out := os.Getenv("QBIT_JAY_M41_RANKS")
	if out == "" {
		t.Skip("set QBIT_JAY_M41_RANKS to an output file")
	}
	e := flat(t, 10000)
	f, err := LoadFixture(Generate(DefaultSeed, e2Memories))
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, set := range []struct {
		name string
		f    *Fixture
	}{{"e2", f}, {"heldout", loadHeldout(t)}, {"heldout2", loadHeldout2(t)}} {
		if only := os.Getenv("QBIT_JAY_M41_RANKS_ONLY"); only != "" && only != set.name {
			continue
		}
		for _, mode := range []string{"all", "any"} {
			r, err := RunM41(e.l, e.c, set.f, Variant{Name: "product", Search: StoreSearch}, mode)
			if err != nil {
				t.Fatal(err)
			}
			for i, rank := range r.Ranks {
				fmt.Fprintf(&b, "%s|%s|%d|%d\n", set.name, mode, i, rank)
			}
		}
	}
	if err := os.WriteFile(out, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}
