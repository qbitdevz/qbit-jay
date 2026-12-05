//go:build eval

package eval

// L11: the sweep that chooses the minimum cosine of an appended semantic hit.
// It reads the E2 set only (the dev set); the held-out sets and the real
// memories are never used to choose, only to measure once the floor is fixed.
//
//	QBIT_JAY_M4_FLOORS=0.0,0.2,... QBIT_JAY_M11_DB=... QBIT_JAY_M4T6_SEM=... QBIT_JAY_SEMANTIC_DIR=...
//	go test -count=1 -tags eval -run TestM4T6FloorSweep -v ./internal/qbit/eval/

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/qbitdevz/qbit-jay/internal/store"
)

func TestM4T6FloorSweep(t *testing.T) {
	t6Env(t)
	offRoot, semRoot := os.Getenv("QBIT_JAY_M11_DB"), os.Getenv("QBIT_JAY_M4T6_SEM")
	floors := strings.Split(os.Getenv("QBIT_JAY_M4_FLOORS"), ",")
	if offRoot == "" || semRoot == "" || floors[0] == "" {
		t.Skip("set QBIT_JAY_M11_DB, QBIT_JAY_M4T6_SEM and QBIT_JAY_M4_FLOORS")
	}
	off := t6Open(t, filepath.Join(offRoot, "n10000"), "off", false)
	c, sets := m4Sets(t)
	var e2 m4Set
	for _, s := range sets {
		if s.name == "e2" {
			e2 = s
		}
	}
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
	var qs []t6Query
	for _, q := range e2.f.Queries {
		m := byKey[q.Mem]
		qs = append(qs, t6Query{text: q.Query, group: q.Lang + "→" + m.Lang, target: byTitle[m.Title], project: m.Project})
	}
	junk := []string{"!!!", "日本語", "???", "xkqzvw plorbit", "zzqx", "1234567", "ñññ", "🙂🙂", "the", "asdf qwer zxcv"}
	fmt.Printf("\nE2 (dev set), %d queries; floor sweep\n\n| floor | scoped r@5 | lost | gained | semantic results (scoped) | unscoped r@5 | lost | gained | junk answered (of %d, per project) |\n| --- | --- | --- | --- | --- | --- | --- | --- | --- |\n", len(qs), 2*len(junk))
	ro := map[bool]t6Run{true: t6Search(t, off, qs, true), false: t6Search(t, off, qs, false)}
	for _, fl := range floors {
		if _, err := strconv.ParseFloat(fl, 64); err != nil {
			t.Fatal(err)
		}
		_ = os.Setenv("QBIT_JAY_M4_FLOOR", fl)
		auto := t6Open(t, filepath.Join(semRoot, "n10000"), "auto-"+fl, true)
		t6WaitEmbedded(t, auto, 5*time.Minute)
		cells := ""
		semScoped := 0
		for _, scoped := range []bool{true, false} {
			ra := t6Search(t, auto, qs, scoped)
			so, sa := t6ScoreRun(qs, ro[scoped]), t6ScoreRun(qs, ra)
			lost, gained := 0, 0
			for i := range qs {
				switch {
				case so.hit5[i] && !sa.hit5[i]:
					lost++
				case !so.hit5[i] && sa.hit5[i]:
					gained++
				}
				if scoped {
					semScoped += ra.semantic[i]
				}
			}
			cells += fmt.Sprintf(" %.1f %% | %d | %d |", 100*float64(sa.groups["all"].r5)/float64(len(qs)), lost, gained)
			if scoped {
				cells += fmt.Sprintf(" %d |", semScoped)
			}
		}
		answered := 0
		for _, q := range junk {
			for _, p := range []string{"", qs[0].project} {
				res, err := auto.Store.SearchPreviewsContext(context.Background(), q, store.SearchOptions{Project: p, Limit: 10, MatchMode: "all"})
				if err != nil {
					t.Fatal(err)
				}
				for _, m := range m4MatchOf(res) {
					if m == "semantic" {
						answered++
						break
					}
				}
			}
		}
		fmt.Printf("| %s |%s %d of %d |\n", fl, cells, answered, 2*len(junk))
		_ = auto.Close()
	}
}

// A floor that does not parse fails the evaluation instead of being ignored.
func TestM4FloorValueMustParse(t *testing.T) {
	t.Setenv("QBIT_JAY_SEMANTIC", "auto")
	t.Setenv("QBIT_JAY_M4_FLOOR", "0,45")
	var cfg store.Config
	err := m4SetSemantic(&cfg)
	if err == nil || !strings.Contains(err.Error(), "0,45") {
		t.Fatalf("m4SetSemantic = %v, want an error naming the value", err)
	}
	t.Setenv("QBIT_JAY_M4_FLOOR", "0.45")
	if err := m4SetSemantic(&cfg); err != nil || cfg.SemanticMinCosine != 0.45 {
		t.Fatalf("0.45: %v %v", err, cfg.SemanticMinCosine)
	}
}
