//go:build eval

package eval

import (
	"testing"
	"time"

	"github.com/qbitdevz/qbit-jay/internal/store"
)

// TestM11FindCandidatesStages splits the candidate lookup of an MCP save at
// 10,000 memories (M11, T5): the whole call with the pending-relation inserts,
// the lookup alone with the relevance function, and the lookup with no
// function at all (its results differ; it is an upper bound on what any change
// to that function could save). QBIT_JAY_M11_COMPACT=1 measures the compacted
// state. Fork only: it needs store.CandidateTimings.
func TestM11FindCandidatesStages(t *testing.T) {
	root := m11DB(t)
	l, c, _, _ := m11Copy(t, root, 10000)
	const warmup, calls = 20, 300
	for _, p := range projects {
		if err := l.Store.CreateSession("flat-"+p.name, p.name, "/synthetic/"+p.name); err != nil {
			t.Fatal(err)
		}
	}
	saves := ExtraSaves(c.Seed, len(c.Memories), calls)
	ids := make([]int64, len(saves))
	var whole, lookup, inserts latency
	rows := 0
	for i, m := range saves {
		id, err := l.Store.AddObservation(obsParams(m, "flat-"+m.Project, m.Content))
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = id
		var tm store.CandidateTimings
		started := time.Now()
		_, err = l.Store.FindCandidates(id, store.CandidateOptions{Project: m.Project, Scope: "project", RequireSaveRelevance: true, Timings: &tm})
		if err != nil {
			t.Fatal(err)
		}
		if i >= warmup {
			whole.add(time.Since(started))
			lookup.add(tm.Lookup)
			inserts.add(tm.Inserts)
			rows += tm.RowsRead
		}
	}
	t.Logf("insert mode, as the MCP save runs it: whole %s | lookup %s | inserts %s | candidates per call %.1f",
		whole.summary(), lookup.summary(), inserts.summary(), float64(rows)/float64(calls-warmup))
	for _, v := range []struct {
		name string
		opts store.CandidateOptions
	}{
		{"skip-insert, relevance function", store.CandidateOptions{Scope: "project", RequireSaveRelevance: true, SkipInsert: true}},
		{"skip-insert, no function (results differ)", store.CandidateOptions{Scope: "project", SkipInsert: true}},
	} {
		var lat latency
		for i := warmup; i < len(saves); i++ {
			o := v.opts
			o.Project = saves[i].Project
			started := time.Now()
			if _, err := l.Store.FindCandidates(ids[i], o); err != nil {
				t.Fatal(err)
			}
			lat.add(time.Since(started))
		}
		t.Logf("%s: %s", v.name, lat.summary())
	}
}
