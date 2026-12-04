//go:build eval

package eval

// M4 T6 (S10): recall on the PRODUCT path, semantic off against auto, with the
// real model installed (`qbit-jay semantic install` into a temporary data dir).
// Nothing here retunes anything: the store, its M4.1 tiers and its append are
// the product's. Measurement code only.
//
//	QBIT_JAY_M11_DB=<root with n10000 built by TestM11Build>
//	QBIT_JAY_M4T6_SEM=<root with n10000 embedded by TestM4T6Embed>
//	QBIT_JAY_SEMANTIC_DIR=<data dir>/semantic
//	go test -count=1 -tags eval -run TestM4T6Recall -v ./internal/qbit/eval/
//
// TestM4T6Real runs the same comparison on private inputs (a database copy and
// a query file outside the repository: QBIT_JAY_M4_REAL_DB, _QUERIES, _WORK) and
// prints aggregates only, never a memory or a query.

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/qbitdevz/qbit-jay/internal/store"
)

// t6Query is one query with its ground truth, by observation id.
type t6Query struct {
	text    string
	group   string
	target  int64
	project string
}

// t6Run holds the result lists of one system for a set of queries, one scope.
type t6Run struct {
	ids      [][]int64
	semantic []int // results marked "semantic" per query
}

func t6Search(t testing.TB, l *Loaded, qs []t6Query, scoped bool) t6Run {
	t.Helper()
	r := t6Run{ids: make([][]int64, len(qs)), semantic: make([]int, len(qs))}
	for i, q := range qs {
		opts := store.SearchOptions{Limit: 10, MatchMode: "all"}
		if scoped {
			opts.Project = q.project
		}
		res, err := l.Store.SearchPreviewsContext(context.Background(), q.text, opts)
		if err != nil {
			t.Fatalf("query %d: search failed (error withheld: it may quote the query)", i)
		}
		for _, x := range res {
			r.ids[i] = append(r.ids[i], x.ID)
		}
		for _, m := range m4MatchOf(res) {
			if m == "semantic" {
				r.semantic[i]++
			}
		}
	}
	return r
}

func t6Rank(ids []int64, target int64) int {
	for i, id := range ids {
		if id == target {
			return i + 1
		}
	}
	return 0
}

type t6Score struct {
	groups map[string]*m4Acc
	hit5   []bool
}

func t6ScoreRun(qs []t6Query, r t6Run) t6Score {
	s := t6Score{groups: map[string]*m4Acc{}}
	for i, q := range qs {
		rank := t6Rank(r.ids[i], q.target)
		for _, g := range []string{q.group, "all"} {
			if s.groups[g] == nil {
				s.groups[g] = &m4Acc{}
			}
			s.groups[g].add(rank, len(r.ids[i]))
		}
		s.hit5 = append(s.hit5, rank > 0 && rank <= 5)
	}
	return s
}

func t6Groups(s t6Score) []string {
	var gs []string
	for g := range s.groups {
		if g != "all" {
			gs = append(gs, g)
		}
	}
	sort.Strings(gs)
	return gs
}

func t6Row(name string, s t6Score, groups []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "| %s |", name)
	for _, g := range groups {
		fmt.Fprintf(&b, " %s |", s.groups[g].cell())
	}
	a := s.groups["all"]
	fmt.Fprintf(&b, " %s | %.1f %% |", a.cell(), 100*float64(a.zero)/float64(a.n))
	return b.String()
}

// t6Compare prints the tables of one set: off, auto, the paired difference, and
// the append invariant (the off results stay a prefix of the auto results).
func t6Compare(t testing.TB, name string, qs []t6Query, off, auto *Loaded) {
	t.Helper()
	for _, scope := range []string{"scoped", "unscoped"} {
		scoped := scope == "scoped"
		ro, ra := t6Search(t, off, qs, scoped), t6Search(t, auto, qs, scoped)
		so, sa := t6ScoreRun(qs, ro), t6ScoreRun(qs, ra)
		groups := t6Groups(so)
		counts := map[string]int{}
		for _, q := range qs {
			counts[q.group]++
		}
		head, sep := "| system |", "| --- |"
		for _, g := range groups {
			head += fmt.Sprintf(" %s (%d) |", g, counts[g])
			sep += " --- |"
		}
		fmt.Printf("\n%s, %s, %d queries (recall@5 / MRR; limit 10, match_mode all)\n\n%s overall | zero results |\n%s --- | --- |\n", name, scope, len(qs), head, sep)
		fmt.Println(t6Row("off (M4.1 tiers)", so, groups))
		fmt.Println(t6Row("auto (append semantic)", sa, groups))
		lost, gained, prefixBroken, withSem, semTotal := 0, 0, 0, 0, 0
		for i := range qs {
			switch {
			case so.hit5[i] && !sa.hit5[i]:
				lost++
			case !so.hit5[i] && sa.hit5[i]:
				gained++
			}
			if len(ra.ids[i]) < len(ro.ids[i]) {
				prefixBroken++
			} else {
				for j, id := range ro.ids[i] {
					if ra.ids[i][j] != id {
						prefixBroken++
						break
					}
				}
			}
			if ra.semantic[i] > 0 {
				withSem++
				semTotal += ra.semantic[i]
			}
		}
		lo, hi := m4Bootstrap(sa.hit5, so.hit5, 20261204)
		diff := 100 * (float64(sa.groups["all"].r5) - float64(so.groups["all"].r5)) / float64(len(qs))
		fmt.Printf("\nauto minus off: %+.1f points (95 %% CI %+.1f to %+.1f), lost top-5 %d, gained top-5 %d; results of off not a prefix of auto: %d; queries with semantic results %d (%d results)\n",
			diff, lo, hi, lost, gained, prefixBroken, withSem, semTotal)
		for _, g := range groups {
			var a, b []bool
			for i, q := range qs {
				if q.group == g {
					a, b = append(a, sa.hit5[i]), append(b, so.hit5[i])
				}
			}
			glo, ghi := m4Bootstrap(a, b, 20261204)
			fmt.Printf("  %s: %+.1f points (%+.1f to %+.1f)\n", g,
				100*(float64(sa.groups[g].r5)-float64(so.groups[g].r5))/float64(len(a)), glo, ghi)
		}
	}
}

// t6Pending counts the live memories whose vector is missing or stale.
func t6Pending(db *sql.DB) (pending, total int, err error) {
	err = db.QueryRow(`SELECT COUNT(*) FROM observations WHERE deleted_at IS NULL`).Scan(&total)
	if err != nil {
		return
	}
	err = db.QueryRow(`SELECT COUNT(*) FROM observations o LEFT JOIN semantic_vectors v ON v.observation_id = o.id
		WHERE o.deleted_at IS NULL AND (v.observation_id IS NULL OR v.source_updated_at IS NOT o.updated_at)`).Scan(&pending)
	if err != nil && strings.Contains(err.Error(), "no such table") {
		pending, err = total, nil // the worker has not created the side table yet
	}
	return
}

// t6WaitEmbedded waits for the worker of l (QBIT_JAY_SEMANTIC=auto) to embed
// every live memory and for the index to answer; it returns the time it took.
func t6WaitEmbedded(t testing.TB, l *Loaded, limit time.Duration) time.Duration {
	t.Helper()
	start := time.Now()
	for time.Since(start) < limit {
		p, total, err := t6Pending(l.RawDB())
		if err != nil {
			t.Fatal(err)
		}
		if total > 0 && p == 0 {
			m4WaitSemantic(t, l)
			return time.Since(start)
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("the worker did not embed every memory in time")
	return 0
}

func t6Env(t *testing.T) {
	t.Helper()
	m4Env(t)
	if os.Getenv("QBIT_JAY_SEMANTIC_DIR") == "" {
		t.Skip("set QBIT_JAY_SEMANTIC_DIR=<data dir>/semantic (the installed model)")
	}
}

// t6Open opens the copy of src with the semantic mode as asked.
func t6Open(t testing.TB, src, label string, auto bool) *Loaded {
	t.Helper()
	dst := filepath.Join(t.TempDir(), label)
	if err := CopyDir(src, dst); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(dst, "DONE"))
	prev, had := os.LookupEnv("QBIT_JAY_SEMANTIC")
	if auto {
		_ = os.Setenv("QBIT_JAY_SEMANTIC", "auto")
	} else {
		_ = os.Unsetenv("QBIT_JAY_SEMANTIC")
	}
	defer func() {
		if had {
			_ = os.Setenv("QBIT_JAY_SEMANTIC", prev)
		} else {
			_ = os.Unsetenv("QBIT_JAY_SEMANTIC")
		}
	}()
	l, err := Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return l
}

// TestM4T6Recall: E2 and both held-out sets on the product path, off against
// auto, scoped to the target's project and unscoped.
func TestM4T6Recall(t *testing.T) {
	t6Env(t)
	offRoot, semRoot := os.Getenv("QBIT_JAY_M11_DB"), os.Getenv("QBIT_JAY_M4T6_SEM")
	if offRoot == "" || semRoot == "" {
		t.Skip("set QBIT_JAY_M11_DB and QBIT_JAY_M4T6_SEM (roots with n10000)")
	}
	off := t6Open(t, filepath.Join(offRoot, "n10000"), "off", false)
	auto := t6Open(t, filepath.Join(semRoot, "n10000"), "auto", true)
	took := t6WaitEmbedded(t, auto, 5*time.Minute)
	fmt.Printf("\nauto store ready (all vectors present, index answering) %.1f s after open\n", took.Seconds())

	c, sets := m4Sets(t)
	byTitle := map[string]int64{}
	rows, err := off.RawDB().Query(`SELECT id, title FROM observations WHERE deleted_at IS NULL`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id int64
		var title string
		if err := rows.Scan(&id, &title); err != nil {
			t.Fatal(err)
		}
		byTitle[title] = id
	}
	_ = rows.Close()
	byKey := map[string]Memory{}
	for _, m := range c.Memories {
		byKey[m.Key] = m
	}
	for _, s := range sets {
		var qs []t6Query
		for _, q := range s.f.Queries {
			m := byKey[q.Mem]
			id, ok := byTitle[m.Title]
			if !ok {
				t.Fatalf("memory %s is not in the database", m.Key)
			}
			qs = append(qs, t6Query{text: q.Query, group: q.Lang + "→" + m.Lang, target: id, project: m.Project})
		}
		t6Compare(t, s.name, qs, off, auto)
	}
}

// t6RealQuery is one entry of the private query file (real_queries2.json); the
// file has more fields (lang, kind) that are not used.
type t6RealQuery struct {
	Query         string `json:"query"`
	ObservationID int64  `json:"observation_id"`
	Group         string `json:"group"`
}

func t6RealQueries(t testing.TB) []t6RealQuery {
	path := os.Getenv("QBIT_JAY_M4_REAL_QUERIES")
	if path == "" {
		t.Skip("set QBIT_JAY_M4_REAL_QUERIES=<private query file>")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal("cannot read the query file")
	}
	var f struct {
		Queries []t6RealQuery `json:"queries"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal("cannot parse the query file")
	}
	return f.Queries
}

// TestM4T6Real: the same comparison on the private real-memory set. Aggregates
// only. The database copy is embedded by the product's worker first.
func TestM4T6Real(t *testing.T) {
	t6Env(t)
	qs0 := t6RealQueries(t)
	build := func(label string, auto bool) *Loaded {
		dir := m4RealCopy(t, label)
		prev, had := os.LookupEnv("QBIT_JAY_SEMANTIC")
		if auto {
			_ = os.Setenv("QBIT_JAY_SEMANTIC", "auto")
		} else {
			_ = os.Unsetenv("QBIT_JAY_SEMANTIC")
		}
		l, err := Open(dir)
		if had {
			_ = os.Setenv("QBIT_JAY_SEMANTIC", prev)
		} else {
			_ = os.Unsetenv("QBIT_JAY_SEMANTIC")
		}
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = l.Close() })
		return l
	}
	off := build("t6off", false)
	auto := build("t6auto", true)
	took := t6WaitEmbedded(t, auto, 10*time.Minute)
	_, total, _ := t6Pending(auto.RawDB())
	fmt.Printf("\nreal copy: %d live memories embedded, ready %.1f s after open\n", total, took.Seconds())
	qs := make([]t6Query, 0, len(qs0))
	for _, q := range qs0 {
		var project string
		if err := off.RawDB().QueryRow(`SELECT project FROM observations WHERE id = ?`, q.ObservationID).Scan(&project); err != nil {
			t.Fatal("target memory missing")
		}
		qs = append(qs, t6Query{text: q.Query, group: q.Group, target: q.ObservationID, project: project})
	}
	t6Compare(t, "real memories", qs, off, auto)
}

// TestM4T6Standin checks TestM4T6Real's mechanics without private data: it
// writes the E2 queries of the synthetic 10,000-memory database in the format
// of the real query file, to QBIT_JAY_M4T6_STANDIN (a path outside the repo).
// Run TestM4T6Real with QBIT_JAY_M4_REAL_DB=<n10000/engram.db copy> and
// QBIT_JAY_M4_REAL_QUERIES=<that file>; its scoped numbers must equal the E2
// ones of TestM4T6Recall.
func TestM4T6Standin(t *testing.T) {
	out := os.Getenv("QBIT_JAY_M4T6_STANDIN")
	root := os.Getenv("QBIT_JAY_M11_DB")
	if out == "" || root == "" {
		t.Skip("set QBIT_JAY_M4T6_STANDIN=<file> and QBIT_JAY_M11_DB")
	}
	l := t6Open(t, filepath.Join(root, "n10000"), "standin", false)
	c, sets := m4Sets(t)
	byTitle := map[string]int64{}
	rows, err := l.RawDB().Query(`SELECT id, title FROM observations`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id int64
		var title string
		if err := rows.Scan(&id, &title); err != nil {
			t.Fatal(err)
		}
		byTitle[title] = id
	}
	_ = rows.Close()
	byKey := map[string]Memory{}
	for _, m := range c.Memories {
		byKey[m.Key] = m
	}
	var f struct {
		Queries []t6RealQuery `json:"queries"`
	}
	for _, q := range sets[0].f.Queries {
		m := byKey[q.Mem]
		f.Queries = append(f.Queries, t6RealQuery{Query: q.Query, ObservationID: byTitle[m.Title], Group: q.Lang + "→" + m.Lang})
	}
	raw, _ := json.Marshal(f)
	if err := os.WriteFile(out, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}
