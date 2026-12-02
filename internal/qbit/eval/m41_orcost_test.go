//go:build eval

package eval

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/qbitdevz/qbit-jay/internal/qbit/queryexpand"
	"github.com/qbitdevz/qbit-jay/internal/store"
)

// TestM41OrCost compares ways to run the loose OR tier on the M11 queries
// that return fewer than five results.
func TestM41OrCost(t *testing.T) {
	if os.Getenv("QBIT_JAY_M41_ORCOST") == "" {
		t.Skip("set QBIT_JAY_M41_ORCOST=1")
	}
	e := flat(t, 10000)
	compactToCompletion(t, e.l.Store)
	type item struct{ q, project string }
	var items []item
	for _, s := range SearchWorkload(e.c, 300) {
		if s.Mode != "all" {
			continue
		}
		ids, err := StoreSearch(context.Background(), e.l, s.Query, s.Project, "all")
		if err != nil {
			t.Fatal(err)
		}
		if len(ids) < 5 {
			items = append(items, item{s.Query, s.Project})
		}
	}
	variants := map[string]string{
		"composite (as shipped)":   m41SQL(),
		"bm25 only":                `SELECT o.id FROM observations_fts fts CROSS JOIN observations o ON o.id = fts.rowid WHERE observations_fts MATCH ? AND o.deleted_at IS NULL AND LOWER(o.project) = ? ORDER BY bm25(observations_fts, 5.0, 1.0, 0.0, 0.0, 0.0, 3.0) ASC LIMIT ?`,
		"rank column":              `SELECT o.id FROM observations_fts fts CROSS JOIN observations o ON o.id = fts.rowid WHERE observations_fts MATCH ? AND o.deleted_at IS NULL AND LOWER(o.project) = ? ORDER BY fts.rank LIMIT ?`,
		"fts first, no join order": `SELECT o.id FROM observations_fts fts JOIN observations o ON o.id = fts.rowid WHERE observations_fts MATCH ? AND o.deleted_at IS NULL AND LOWER(o.project) = ? ORDER BY bm25(observations_fts, 5.0, 1.0, 0.0, 0.0, 0.0, 3.0) ASC LIMIT ?`,
	}
	for name, sqlQ := range variants {
		var ds []time.Duration
		for round := 0; round < 3; round++ {
			for _, it := range items {
				p, ok := queryexpand.Expand(it.q)
				if !ok {
					continue
				}
				proj, _ := store.NormalizeProject(it.project)
				st := time.Now()
				rows, err := e.l.RawDB().QueryContext(context.Background(), sqlQ, p.Any(), proj, 10)
				if err != nil {
					t.Fatal(err)
				}
				for rows.Next() {
				}
				_ = rows.Close()
				ds = append(ds, time.Since(st))
			}
		}
		fmt.Printf("%-26s n=%d p50 %.2f p95 %.2f ms\n", name, len(ds)/3, percentile(ds, .5), percentile(ds, .95))
	}
}
