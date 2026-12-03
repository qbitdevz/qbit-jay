//go:build eval

package eval

// Per-pair report of the E4 held-out set (M9 S3/S4, T2 held-out validation).
// It replays the pinned set through the MCP mem_save handler exactly as
// TestE4Heldout does (RunE4 / replayE4, same scorer definitions) and writes, for
// every pair, what each save did and how the pair ended. scripts/qbit/
// e4-heldout-report.py joins the files of several trees. Measurement only: no
// threshold, rule or pair is touched here. Imports the store, the MCP package
// and the standard library only, so the file also compiles on upstream.
//
//	QBIT_JAY_E4_HELDOUT_PAIRS=<file.json> [QBIT_JAY_E4_BACKGROUND=2000] \
//	  go test -tags eval -count=1 -run TestE4HeldoutPairs -v ./internal/qbit/eval/

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// E4PairSaveReport is what one save of a pair did.
type E4PairSaveReport struct {
	Row        int64   `json:"row"`
	Merged     bool    `json:"merged"`
	MergedKind string  `json:"merged_kind,omitempty"`
	Warned     bool    `json:"topic_changed"`
	Cands      []int64 `json:"candidates,omitempty"`
	Marks      []bool  `json:"marks,omitempty"`
	MarksRight int     `json:"marks_same_memory"`
	MarksWrong int     `json:"marks_other_memory"`
	Response   string  `json:"response"`
}

// E4PairReport is one pair, scored.
type E4PairReport struct {
	ID       string `json:"id"`
	Relation string `json:"relation"`
	Sub      string `json:"sub"`      // see e4PairSub
	KeyMode  string `json:"key_mode"` // none, same_key, other_key, first_only, second_only
	Project  string `json:"project"`
	Scope    string `json:"scope"`
	Lang     string `json:"lang"`

	First  E4PairSaveReport `json:"first"`
	Second E4PairSaveReport `json:"second"`

	// DupLeft: same/update pair stored as two rows (1) or one (0); 0 for different.
	DupLeft int `json:"dup_left"`
	// Wrong: rows of this pair's memories that also hold another memory, by the
	// memory that arrived later (as ScoreE4 counts them). For a different pair
	// landing on its own sibling's row this is 1.
	Wrong int `json:"wrong_merges"`
	// Lost: memories of the pair whose latest keep facts are stored nowhere
	// (history of a warned row counts); Displaced: not in any row's current text.
	Lost      int `json:"lost"`
	Displaced int `json:"displaced"`
	// WarnRight: the second save carried topic_changed and landed on a row last
	// written by another memory; WarnFalse: on a row the same memory last wrote.
	WarnRight int `json:"warn_right"`
	WarnFalse int `json:"warn_false"`
	// TwinInCands: a stray's twin row was among the second save's candidates.
	TwinInCands bool `json:"twin_in_candidates"`
	// SilentForeign: a save landed on another memory's row without a warning.
	SilentForeign int `json:"silent_foreign"`
}

// E4PairsReport is the file the test writes.
type E4PairsReport struct {
	Label       string         `json:"label"`
	Commit      string         `json:"commit"`
	SaveDedupe  string         `json:"save_dedupe"`
	Order       string         `json:"order"` // pinned (all firsts, then all seconds) or blocks:N (diagnostic)
	Background  int            `json:"background_rows"`
	Compaction  string         `json:"fts_compaction"`
	Fingerprint string         `json:"fingerprint"`
	Total       E4Result       `json:"total"` // ScoreE4 over the whole stream
	Pairs       []E4PairReport `json:"pairs"`
}

// The author's own list of translations (testdata/README.md, Authorship): the
// fixture has no sub-kind field. Everything else is classified by e4PairSub.
var e4HeldoutTranslations = map[string]bool{
	"h003": true, "h010": true, "h013": true, "h020": true, "h022": true, "h030": true,
	"h035": true, "h038": true, "h042": true, "h047": true, "h054": true,
}

// e4IsHeldout2Translation: the author's list of the second set (e4_heldout2_test.go).
func e4IsHeldout2Translation(id string) bool {
	for _, x := range e4Heldout2Translated {
		if x == id {
			return true
		}
	}
	return false
}

var e4WordRe = regexp.MustCompile(`[\p{L}\p{N}]+`)

func e4Jaccard(a, b string) float64 {
	wa, wb := map[string]bool{}, map[string]bool{}
	for _, w := range e4WordRe.FindAllString(strings.ToLower(a), -1) {
		wa[w] = true
	}
	for _, w := range e4WordRe.FindAllString(strings.ToLower(b), -1) {
		wb[w] = true
	}
	in := 0
	for w := range wa {
		if wb[w] {
			in++
		}
	}
	if len(wa)+len(wb)-in == 0 {
		return 1
	}
	return float64(in) / float64(len(wa)+len(wb)-in)
}

// e4PairSub names the sub-kind of a pair. same: translation (the README list),
// retitle (bodies share at least 0.7 of their words, Jaccard) or paraphrase
// (below 0.7). update: update. different: cross_project_twin (h134-h137, the
// first save reuses the title of a memory of another project), personal
// (scope personal), two_keys (each save has its own topic_key), lookalike.
// This is an after-the-fact reading of the pinned pairs, not part of the pin.
func e4PairSub(p E4Pair) string {
	switch p.Relation {
	case PairSame:
		if e4HeldoutTranslations[p.ID] || e4IsHeldout2Translation(p.ID) {
			return "translation"
		}
		if e4Jaccard(p.First.Content, p.Second.Content) >= 0.7 {
			return "retitle"
		}
		return "paraphrase"
	case PairUpdate:
		return "update"
	}
	switch {
	case p.ID >= "h134" && p.ID <= "h137":
		return "cross_project_twin"
	case p.Scope == "personal":
		return "personal"
	case p.First.TopicKey != "" && p.Second.TopicKey != "":
		return "two_keys"
	}
	return "lookalike"
}

func e4KeyMode(p E4Pair) string {
	a, b := p.First.TopicKey, p.Second.TopicKey
	switch {
	case a == "" && b == "":
		return "none"
	case a != "" && a == b:
		return "same_key"
	case a != "" && b != "":
		return "other_key"
	case a != "":
		return "first_only"
	}
	return "second_only"
}

// e4PairReports scores every pair of a replayed held-out stream with the
// definitions of ScoreE4 (duplicates left, wrong merges, lost facts, warnings,
// marked candidates), one pair at a time.
func e4PairReports(f *E4HeldoutFile, st *E4Stream, rep *e4Replay, pos [][2]int) []E4PairReport {
	n := len(f.Pairs)
	has := func(ids []int64, id int64) bool {
		for _, x := range ids {
			if x == id {
				return true
			}
		}
		return false
	}
	// Replay the stream order once for the row bookkeeping ScoreE4 does.
	lastGroup := map[int64]int{}
	idGroups := map[int64][]int{}
	groupRows := make([][]int64, len(st.Groups))
	warnedRow := map[int64]bool{}
	type landing struct{ right, falseW, silent int }
	land := make([]landing, len(st.Groups))
	saveRep := make([]E4PairSaveReport, len(st.Saves))
	for i, sv := range st.Saves {
		r := rep.recs[i]
		g := sv.Group
		sr := E4PairSaveReport{Row: r.ID, Merged: r.Merged, MergedKind: r.MergedKind, Warned: r.Warned, Cands: r.Cands, Marks: r.CandMarks, Response: r.Text}
		for k, c := range r.Cands {
			if k < len(r.CandMarks) && r.CandMarks[k] {
				if has(groupRows[g], c) {
					sr.MarksRight++
				} else {
					sr.MarksWrong++
				}
			}
		}
		saveRep[i] = sr
		if lw, seen := lastGroup[r.ID]; seen && lw != g {
			if r.Warned {
				land[g].right++
			} else {
				land[g].silent++
			}
		} else if seen && r.Warned {
			land[g].falseW++
		}
		if r.Warned {
			warnedRow[r.ID] = true
		}
		lastGroup[r.ID] = g
		if !has(groupRows[g], r.ID) {
			groupRows[g] = append(groupRows[g], r.ID)
		}
		if !e4Has(idGroups[r.ID], g) {
			idGroups[r.ID] = append(idGroups[r.ID], g)
		}
	}
	lostOf := func(g int) (displaced, lost bool) {
		var all, kept strings.Builder
		for _, id := range groupRows[g] {
			all.WriteString(rep.contents[id])
			all.WriteString("\n")
			if warnedRow[id] {
				for _, h := range rep.history[id] {
					kept.WriteString(h)
					kept.WriteString("\n")
				}
			}
		}
		for _, fact := range st.Groups[g].Final {
			if len(groupRows[g]) == 0 || !strings.Contains(all.String(), fact) {
				displaced = true
				if len(groupRows[g]) == 0 || !strings.Contains(kept.String(), fact) {
					lost = true
				}
			}
		}
		return
	}
	wrongOf := func(g int) int {
		w := 0
		for _, gs := range idGroups {
			for i, x := range gs {
				if x == g && i > 0 {
					w++
				}
			}
		}
		return w
	}
	out := make([]E4PairReport, 0, n)
	g := 0
	for i, p := range f.Pairs {
		pr := E4PairReport{ID: p.ID, Relation: p.Relation, Sub: e4PairSub(p), KeyMode: e4KeyMode(p), Project: p.Project, Scope: e4Scope(p.Scope), Lang: p.Lang,
			First: saveRep[pos[i][0]], Second: saveRep[pos[i][1]]}
		groups := []int{g}
		if p.Relation == PairDifferent {
			groups = []int{g, g + 1}
		}
		g += len(groups)
		for _, gg := range groups {
			d, l := lostOf(gg)
			if d {
				pr.Displaced++
			}
			if l {
				pr.Lost++
			}
			pr.Wrong += wrongOf(gg)
			pr.WarnRight += land[gg].right
			pr.WarnFalse += land[gg].falseW
			pr.SilentForeign += land[gg].silent
		}
		if p.Relation != PairDifferent {
			rows := groupRows[groups[0]]
			pr.DupLeft = len(rows) - 1
			r1, r2 := rep.recs[pos[i][0]], rep.recs[pos[i][1]]
			for _, c := range r2.Cands {
				if c == r1.ID && r1.ID != r2.ID {
					pr.TwinInCands = true
				}
			}
		}
		out = append(out, pr)
	}
	return out
}

func TestE4HeldoutPairs(t *testing.T) {
	path := os.Getenv("QBIT_JAY_E4_HELDOUT_PAIRS")
	if path == "" {
		t.Skip("set QBIT_JAY_E4_HELDOUT_PAIRS=<file.json>")
	}
	// QBIT_JAY_E4_HELDOUT_FILE names the fixture under testdata (default: the first set).
	file := os.Getenv("QBIT_JAY_E4_HELDOUT_FILE")
	if file == "" {
		file = "e4_heldout.json"
	}
	st, f, err := LoadE4Heldout(filepath.Join("testdata", filepath.Base(file)))
	if err != nil {
		t.Fatal(err)
	}
	if st == nil {
		t.Fatal("held-out set is empty")
	}
	root := e4Env(t)
	bg := e4IntEnv("QBIT_JAY_E4_BACKGROUND", 2000)
	// The pinned order (every first save, then every second one) is the loader's.
	// QBIT_JAY_E4_HELDOUT_BLOCK=N is a diagnostic: the pairs in blocks of N, the
	// firsts of a block and then its seconds, so a second save comes about N
	// saves after its first instead of 150.
	n := len(f.Pairs)
	pos := make([][2]int, n)
	for i := range pos {
		pos[i] = [2]int{i, n + i}
	}
	if blk := e4IntEnv("QBIT_JAY_E4_HELDOUT_BLOCK", 0); blk > 0 {
		var saves []E4Save
		for lo := 0; lo < n; lo += blk {
			hi := min(lo+blk, n)
			for i := lo; i < hi; i++ {
				pos[i][0] = len(saves)
				saves = append(saves, st.Saves[i])
			}
			for i := lo; i < hi; i++ {
				pos[i][1] = len(saves)
				saves = append(saves, st.Saves[n+i])
			}
		}
		for i := range saves {
			saves[i].Seq = i
		}
		st.Saves = saves
	}
	var first []byte
	var report E4PairsReport
	rounds := e4IntEnv("QBIT_JAY_E4_HELDOUT_ROUNDS", 1)
	for round := 1; round <= rounds; round++ { // with 2 or more fresh databases the outcome must not depend on the run
		rep, err := replayE4(filepath.Join(root, fmt.Sprintf("round-%d", round)), st, bg)
		if err != nil {
			t.Fatal(err)
		}
		total := ScoreE4(st, rep.recs, func(id int64) (string, bool) { c, ok := rep.contents[id]; return c, ok },
			func(id int64) []string { return rep.history[id] })
		if total.Errors != 0 {
			t.Fatalf("%d saves failed, first: %s", total.Errors, total.FirstError)
		}
		pairs := e4PairReports(f, st, rep, pos)
		// The per-pair figures must add up to the scorer's.
		var dup, wrong, lost, disp, wr, wf, silent int
		for _, p := range pairs {
			dup += p.DupLeft
			wrong += p.Wrong
			lost += p.Lost
			disp += p.Displaced
			wr += p.WarnRight
			wf += p.WarnFalse
			silent += p.SilentForeign
		}
		if dup != total.DuplicatesLeft || wrong != total.WrongMerges || lost != total.LostGroups || disp != total.Displaced ||
			wr != total.ForeignWarned || wf != total.FalseWarnings || silent != total.ForeignSilent {
			t.Fatalf("per-pair sums differ from ScoreE4: dup %d/%d wrong %d/%d lost %d/%d displaced %d/%d warnRight %d/%d warnFalse %d/%d silent %d/%d",
				dup, total.DuplicatesLeft, wrong, total.WrongMerges, lost, total.LostGroups, disp, total.Displaced, wr, total.ForeignWarned, wf, total.FalseWarnings, silent, total.ForeignSilent)
		}
		total.Label, total.Commit = os.Getenv("QBIT_JAY_EVAL_LABEL"), os.Getenv("QBIT_JAY_EVAL_COMMIT")
		total.Background, total.Rounds, total.Compaction, total.SaveDedupe = bg, 1, rep.compaction, rep.dedupe
		order := "pinned"
		if blk := e4IntEnv("QBIT_JAY_E4_HELDOUT_BLOCK", 0); blk > 0 {
			order = fmt.Sprintf("blocks:%d", blk)
		}
		report = E4PairsReport{Order: order, Label: total.Label, Commit: total.Commit, SaveDedupe: rep.dedupe, Background: bg, Compaction: rep.compaction,
			Fingerprint: f.Fingerprint, Total: total, Pairs: pairs}
		// Compare outcomes only: latency and the response text (sync ids, judgment ids and review dates are random) differ between runs, the rows must not.
		cmp := report
		cmp.Total.Latency = E4Latency{}
		cmp.Pairs = append([]E4PairReport(nil), pairs...)
		for i := range cmp.Pairs {
			cmp.Pairs[i].First.Response, cmp.Pairs[i].Second.Response = "", ""
		}
		b, _ := json.Marshal(cmp)
		if round == 1 {
			first = b
		} else if !reflect.DeepEqual(first, b) {
			t.Fatal("the second replay differs from the first: the outcome is not deterministic")
		}
	}
	report.Total.Print(os.Stdout)
	data, err := json.MarshalIndent(report, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}
