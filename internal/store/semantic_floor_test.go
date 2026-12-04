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
