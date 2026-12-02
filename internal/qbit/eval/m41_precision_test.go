//go:build eval

package eval

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/qbitdevz/qbit-jay/internal/store"
)

// TestM41Precision is a PROXY for the precision of the results the expansion
// appends. The generator knows each memory's topic (Memory.Topic). For every
// query whose results include an appended (marked) result, it counts how many
// appended results share the target memory's topic, and compares that with a
// random baseline: the share of memories of the same project (the search is
// project-scoped) that have the target's topic, excluding the target itself.
// A same-topic result is not necessarily relevant to the query and a
// different-topic one is not necessarily wrong; the number only shows whether
// the appended results are better than a random pick of the project.
//
//	QBIT_JAY_M41_PRECISION=1 go test -tags eval -run TestM41Precision ./internal/qbit/eval/
func TestM41Precision(t *testing.T) {
	if os.Getenv("QBIT_JAY_M41_PRECISION") == "" {
		t.Skip("set QBIT_JAY_M41_PRECISION=1")
	}
	e := flat(t, 10000)
	e2, err := LoadFixture(Generate(DefaultSeed, e2Memories))
	if err != nil {
		t.Fatal(err)
	}
	byKey := map[string]Memory{}
	byID := map[int64]Memory{}
	for _, m := range e.c.Memories {
		byKey[m.Key] = m
		byID[e.l.IDs[m.Index]] = m
	}
	// Per project and topic: how many memories.
	type pt struct {
		project string
		topic   int
	}
	perTopic := map[pt]int{}
	perProject := map[string]int{}
	for _, m := range e.c.Memories {
		perTopic[pt{m.Project, m.Topic}]++
		perProject[m.Project]++
	}
	fmt.Println("\n### precision proxy: appended results sharing the target's topic (proxy, see the test comment)")
	fmt.Println("\n| set | tier | queries with appended results | appended results | same topic as target | random baseline (same project) | lift |")
	fmt.Println("| --- | --- | --- | --- | --- | --- | --- |")
	for _, set := range []struct {
		name string
		f    *Fixture
	}{{"e2", e2}, {"heldout", loadHeldout(t)}, {"heldout2", loadHeldout2(t)}} {
		type acc struct {
			queries, appended, same int
			base                    float64
		}
		tiers := map[string]*acc{store.MatchExpanded: {}, store.MatchApproximate: {}}
		for _, q := range set.f.Queries {
			target := byKey[q.Mem]
			res, err := e.l.Store.SearchPreviewsContext(context.Background(), q.Query, store.SearchOptions{Project: target.Project, Limit: 10})
			if err != nil {
				t.Fatal(err)
			}
			seenTier := map[string]bool{}
			for _, r := range res {
				if r.Match == "" {
					continue
				}
				a := tiers[r.Match]
				if !seenTier[r.Match] {
					seenTier[r.Match] = true
					a.queries++
				}
				a.appended++
				if byID[r.ID].Topic == target.Topic {
					a.same++
				}
				// Baseline for this result: P(random other memory of the project has the topic).
				a.base += float64(perTopic[pt{target.Project, target.Topic}]-1) / float64(perProject[target.Project]-1)
			}
		}
		for _, tier := range []string{store.MatchExpanded, store.MatchApproximate} {
			a := tiers[tier]
			if a.appended == 0 {
				fmt.Printf("| %s | %s | 0 | 0 | | | |\n", set.name, tier)
				continue
			}
			share := float64(a.same) / float64(a.appended)
			base := a.base / float64(a.appended)
			fmt.Printf("| %s | %s | %d | %d | %.1f %% | %.1f %% | %.1fx |\n", set.name, tier, a.queries, a.appended, 100*share, 100*base, share/base)
		}
	}
}
