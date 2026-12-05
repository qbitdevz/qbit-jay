package store

import (
	"context"
	"testing"
)

// The append fills free slots with the nearest memories however weak; a
// minimum cosine keeps out hits that are not about the query.
func TestSemanticFloorKeepsOutUnrelatedHits(t *testing.T) {
	e := newSemEnv(t)
	s := e.open(t, SemanticAuto, true)
	addMem(t, s, "proj", "Cache", "cache invalidation")
	addMem(t, s, "proj", "Retry", "retry backoff")
	waitFresh(t, s, e.model)
	waitIndexSize(t, s, 2)
	// The floor is a threshold on the cosine, and a configured one applies.
	s.cfg.SemanticMinCosine = 1.5
	if ids, err := s.sem.neighbors(context.Background(), "cache invalidation", SearchOptions{Project: "proj"}, 5); err != nil || len(ids) != 0 {
		t.Fatalf("floor 1.5 let %v through (%v)", ids, err)
	}
	s.cfg.SemanticMinCosine = -1 // no floor
	if ids, err := s.sem.neighbors(context.Background(), "xkqzvw plorbit", SearchOptions{Project: "proj"}, 5); err != nil || len(ids) == 0 {
		t.Fatalf("with no floor the nearest memories come back: %v %v", ids, err)
	}
}

// The default is a real floor (not "none"): the unset config uses it.
func TestSemanticFloorDefaultIsSet(t *testing.T) {
	if semanticMinCosine <= 0 {
		t.Fatalf("the default minimum cosine is %v", semanticMinCosine)
	}
	if got := (&Store{}).semanticFloor(); got != semanticMinCosine {
		t.Fatalf("unset config floor = %v, want the default %v", got, semanticMinCosine)
	}
}

// The floor applies on the one-shot path too (no worker, no index: the vectors
// are scored straight from the database).
func TestSemanticFloorAppliesToTheOneShotScan(t *testing.T) {
	e := newSemEnv(t)
	server, m := seedSemantic(t, e)
	if err := server.Close(); err != nil {
		t.Fatal(err)
	}
	s := e.open(t, SemanticAuto, false)
	if s.sem == nil || s.sem.background {
		t.Fatal("expected a one-shot runtime")
	}
	s.cfg.SemanticMinCosine = 0.5 // the cache memories are near "invalidar", the rest are not
	got, err := s.SearchContext(context.Background(), "invalidar", SearchOptions{Project: "proj", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	have := map[int64]bool{}
	for _, r := range got {
		have[r.ID] = true
	}
	if !have[m["literal"]] || !have[m["english"]] || !have[m["spanish2"]] {
		t.Fatalf("a hit above the floor is missing: %v", ids(got))
	}
	if have[m["retry"]] || have[m["db"]] {
		t.Fatalf("a hit below the floor was appended: %v", ids(got))
	}
}
