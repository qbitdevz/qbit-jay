//go:build eval

package eval

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/qbitdevz/qbit-jay/internal/qbit/queryexpand"
)

// TestM41TierCost times each tier of the product expansion separately, through
// the experiment SQL, on the M11 workload and the E2 queries (10,000 memories).
//
//	QBIT_JAY_M41_TIERCOST=1 go test -tags eval -run TestM41TierCost ./internal/qbit/eval/
func TestM41TierCost(t *testing.T) {
	if os.Getenv("QBIT_JAY_M41_TIERCOST") == "" {
		t.Skip("set QBIT_JAY_M41_TIERCOST=1")
	}
	e := flat(t, 10000)
	compactToCompletion(t, e.l.Store)
	f, err := LoadFixture(e.c)
	if err != nil {
		t.Fatal(err)
	}
	byKey := map[string]Memory{}
	for _, m := range e.c.Memories[:f.Memories] {
		byKey[m.Key] = m
	}
	type item struct{ q, project string }
	var m11, e2 []item
	for _, s := range SearchWorkload(e.c, 300) {
		if s.Mode == "all" {
			m11 = append(m11, item{s.Query, s.Project})
		}
	}
	for _, q := range f.Queries {
		e2 = append(e2, item{q.Query, byKey[q.Mem].Project})
	}
	hist := map[int]int{}
	for _, it := range m11 {
		ids, err := StoreSearch(context.Background(), e.l, it.q, it.project, "all")
		if err != nil {
			t.Fatal(err)
		}
		hist[len(ids)]++
	}
	fmt.Printf("M11 workload (match_mode all part, %d queries): original result counts %v\n", len(m11), hist)
	for _, w := range []struct {
		name  string
		items []item
	}{{"m11 (match_mode all part)", m11}, {"e2", e2}} {
		var orig, and, or, andP, orP []time.Duration
		var andRows, orRows int
		for round := 0; round < 3; round++ {
			for _, it := range w.items {
				p, ok := queryexpand.Expand(it.q)
				if !ok {
					continue
				}
				st := time.Now()
				if _, err := StoreSearch(context.Background(), e.l, it.q, it.project, "all"); err != nil {
					t.Fatal(err)
				}
				orig = append(orig, time.Since(st))
				st = time.Now()
				ids, err := rawIDs(context.Background(), e.l, p.All(), it.project, 10)
				if err != nil {
					t.Fatal(err)
				}
				and = append(and, time.Since(st))
				andRows += len(ids)
				st = time.Now()
				ids, err = rawIDs(context.Background(), e.l, p.Any(), it.project, 10)
				if err != nil {
					t.Fatal(err)
				}
				or = append(or, time.Since(st))
				orRows += len(ids)
				prune := " AND project:" + quote(it.project)
				st = time.Now()
				idsP, err := rawIDs(context.Background(), e.l, "("+p.All()+")"+prune, it.project, 10)
				_ = idsP
				if err != nil {
					t.Fatal(err)
				}
				andP = append(andP, time.Since(st))
				st = time.Now()
				_, err = rawIDs(context.Background(), e.l, "("+p.Any()+")"+prune, it.project, 10)
				if err != nil {
					t.Fatal(err)
				}
				orP = append(orP, time.Since(st))
			}
		}
		fmt.Printf("pruned by project column: AND %.2f/%.2f ms, OR %.2f/%.2f ms\n", percentile(andP, .5), percentile(andP, .95), percentile(orP, .5), percentile(orP, .95))
		fmt.Printf("%s: %d expandable queries x3 rounds: original p50/p95 %.2f/%.2f ms, AND tier %.2f/%.2f ms, OR tier %.2f/%.2f ms\n", w.name, len(orig)/3,
			percentile(orig, .5), percentile(orig, .95), percentile(and, .5), percentile(and, .95), percentile(or, .5), percentile(or, .95))
	}
}
