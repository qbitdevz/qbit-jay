//go:build eval

package eval

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/qbitdevz/qbit-jay/internal/qbit/env"
	"github.com/qbitdevz/qbit-jay/internal/store"
)

// TestM41Product measures the product search (Store.SearchPreviewsContext,
// with the expansion the environment selects: QBIT_JAY_SEARCH_EXPAND, default
// auto) on the E2 fixture and the held-out set at 10,000 memories, per
// direction: recall@5, MRR, zero-result rate and the share of the returned
// results that carry each marker.
func TestM41Product(t *testing.T) {
	if os.Getenv("QBIT_JAY_M41_PRODUCT") == "" {
		t.Skip("set QBIT_JAY_M41_PRODUCT=1")
	}
	e := flat(t, 10000)
	e2, err := LoadFixture(Generate(DefaultSeed, e2Memories))
	if err != nil {
		t.Fatal(err)
	}
	fmt.Printf("\n### product search, QBIT_JAY_SEARCH_EXPAND=%q (empty = auto), 10,000 memories\n", env.Get("SEARCH_EXPAND"))
	fmt.Println("\n| set | mode | group | queries | recall@5 | MRR | zero results | expanded | approximate |")
	fmt.Println("| --- | --- | --- | --- | --- | --- | --- | --- | --- |")
	byKey := map[string]Memory{}
	for _, m := range e.c.Memories {
		byKey[m.Key] = m
	}
	for _, set := range []struct {
		name string
		f    *Fixture
	}{{"e2", e2}, {"heldout", loadHeldout(t)}, {"heldout2", loadHeldout2(t)}} {
		for _, mode := range []string{"all", "any"} {
			type acc struct {
				n, r5, zero, exp, appx, total int
				rr                            float64
			}
			groups := map[string]*acc{}
			for _, q := range set.f.Queries {
				m := byKey[q.Mem]
				res, err := e.l.Store.SearchPreviewsContext(context.Background(), q.Query, store.SearchOptions{Project: m.Project, Limit: 10, MatchMode: mode})
				if err != nil {
					t.Fatal(err)
				}
				g := q.Lang + "→" + m.Lang
				for _, key := range []string{g, "all"} {
					a := groups[key]
					if a == nil {
						a = &acc{}
						groups[key] = a
					}
					a.n++
					if len(res) == 0 {
						a.zero++
					}
					for i, r := range res {
						a.total++
						switch r.Match {
						case store.MatchExpanded:
							a.exp++
						case store.MatchApproximate:
							a.appx++
						}
						if r.ID == e.l.IDs[m.Index] {
							a.rr += 1 / float64(i+1)
							if i < 5 {
								a.r5++
							}
						}
					}
				}
			}
			for _, k := range SortedKeys(groups) {
				a := groups[k]
				n, tot := float64(a.n), float64(max(a.total, 1))
				fmt.Printf("| %s | %s | %s | %d | %.1f %% | %.3f | %.1f %% | %.1f %% | %.1f %% |\n", set.name, mode, k, a.n,
					100*float64(a.r5)/n, a.rr/n, 100*float64(a.zero)/n, 100*float64(a.exp)/tot, 100*float64(a.appx)/tot)
			}
		}
	}
}
