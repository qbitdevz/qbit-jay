//go:build eval

package eval

// M4 spike on E4: twin candidates (what mem_save shows the agent as "the
// memory this save probably repeats") with embeddings against the lexical T4
// twins. The replay is the real MCP handler (replayE4); embeddings are applied
// on its recorded candidates, so everything else in the scorer is unchanged.
// The similarity floor is chosen on the dev stream only.
//
//	QBIT_JAY_M4_MODEL=<dir> go test -tags eval -run TestM4Twins -v ./internal/qbit/eval/

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

type m4VecRow struct {
	project, scope string
	vec            []float32
}

// m4EmbCands returns, for every save, the rows (same project and scope, not
// the row the save landed on) most similar to it, at most n, from cosine >=
// theta, best first. Only rows written by earlier saves are candidates.
func m4EmbCands(enc func(string) []float32, st *E4Stream, recs []e4Rec, n int, theta float32) [][]int64 {
	rows := map[int64]m4VecRow{}
	var order []int64
	out := make([][]int64, len(st.Saves))
	for i, sv := range st.Saves {
		if recs[i].Err != "" {
			continue
		}
		v := enc(m4SaveText(sv))
		type cand struct {
			id  int64
			sim float32
		}
		var cs []cand
		for _, id := range order {
			r := rows[id]
			if id == recs[i].ID || r.project != sv.Project || r.scope != sv.Scope {
				continue
			}
			if s := Dot(v, r.vec); s >= theta {
				cs = append(cs, cand{id, s})
			}
		}
		sort.SliceStable(cs, func(a, b int) bool { return cs[a].sim > cs[b].sim })
		for j := 0; j < len(cs) && j < n; j++ {
			out[i] = append(out[i], cs[j].id)
		}
		if _, ok := rows[recs[i].ID]; !ok {
			order = append(order, recs[i].ID)
		}
		rows[recs[i].ID] = m4VecRow{sv.Project, sv.Scope, v}
	}
	return out
}

// m4SaveText is what a save embeds as: title and content.
func m4SaveText(sv E4Save) string {
	return m4KeySuffix.ReplaceAllString(sv.Title, "") + "\n" + sv.Content
}

// m4E4Streams loads the three streams in the order of the report.
func m4E4Streams(t testing.TB) []*E4Stream {
	h1, _, err := LoadE4Heldout(filepath.Join("testdata", "e4_heldout.json"))
	if err != nil {
		t.Fatal(err)
	}
	h2, _, err := LoadE4Heldout(filepath.Join("testdata", e4Heldout2Path))
	if err != nil {
		t.Fatal(err)
	}
	return []*E4Stream{GenerateE4(DefaultE4Seed, DefaultE4Families), h1, h2}
}

// m4E4Encoder is the static model, or, with QBIT_JAY_M4_E4VECS=<dir> (meta.json
// {"dim":N,"queries":[texts]} and queries.f32 written by an external embedder),
// a lookup of precomputed vectors.
func m4E4Encoder(t testing.TB) func(string) []float32 {
	if dir := os.Getenv("QBIT_JAY_M4_E4VECS"); dir != "" {
		e := m4FromVecsQueriesOnly(t, dir)
		return e
	}
	model := m4LoadModel(t, "f32")
	t.Cleanup(func() { _ = model.Close() })
	return model.Encode
}

// TestM4DumpE4Texts writes the distinct save texts of the three streams for an
// external embedder (QBIT_JAY_M4_E4TEXTS=<file>, JSON list).
func TestM4DumpE4Texts(t *testing.T) {
	path := os.Getenv("QBIT_JAY_M4_E4TEXTS")
	if path == "" {
		t.Skip("set QBIT_JAY_M4_E4TEXTS=<file>")
	}
	seen := map[string]bool{}
	var texts []string
	for _, st := range m4E4Streams(t) {
		for _, sv := range st.Saves {
			if x := m4SaveText(sv); !seen[x] {
				seen[x] = true
				texts = append(texts, x)
			}
		}
	}
	raw, _ := json.Marshal(texts)
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

func m4With(recs []e4Rec, f func(i int, r e4Rec) ([]int64, []bool)) []e4Rec {
	out := make([]e4Rec, len(recs))
	for i, r := range recs {
		out[i] = r
		out[i].Cands, out[i].CandMarks = f(i, r)
	}
	return out
}

func m4Union(a []int64, am []bool, b []int64, maxAdd int) ([]int64, []bool) {
	out := append([]int64(nil), a...)
	marks := append([]bool(nil), am...)
	for len(marks) < len(out) {
		marks = append(marks, false)
	}
	added := 0
	for _, id := range b {
		if added == maxAdd {
			break
		}
		dup := false
		for _, x := range out {
			if x == id {
				dup = true
			}
		}
		if !dup {
			out = append(out, id)
			marks = append(marks, false)
			added++
		}
	}
	return out, marks
}

// m4StrayHits counts the strays (a repeat that landed on a new row) of the
// translated pairs and how many were shown their twin.
func m4StrayHits(st *E4Stream, recs []e4Rec, translated map[int]bool) (transl [2]int) {
	rowsOf := map[int][]int64{}
	has := func(ids []int64, x int64) bool {
		for _, id := range ids {
			if id == x {
				return true
			}
		}
		return false
	}
	for i, sv := range st.Saves {
		r := recs[i]
		if r.Err != "" {
			continue
		}
		prior := rowsOf[sv.Group]
		if len(prior) > 0 && !has(prior, r.ID) && translated[st.Groups[sv.Group].FamilyID] {
			transl[0]++
			for _, c := range r.Cands {
				if has(prior, c) {
					transl[1]++
					break
				}
			}
		}
		if !has(prior, r.ID) {
			rowsOf[sv.Group] = append(prior, r.ID)
		}
	}
	return
}

// m4KindRecall: per kind of the repeat save, the strays and how many were shown
// their twin.
func m4KindRecall(st *E4Stream, recs []e4Rec) map[string][2]int {
	out := map[string][2]int{}
	rowsOf := map[int][]int64{}
	has := func(ids []int64, x int64) bool {
		for _, id := range ids {
			if id == x {
				return true
			}
		}
		return false
	}
	for i, sv := range st.Saves {
		r := recs[i]
		if r.Err != "" {
			continue
		}
		prior := rowsOf[sv.Group]
		if len(prior) > 0 && !has(prior, r.ID) {
			v := out[sv.Kind]
			v[0]++
			for _, c := range r.Cands {
				if has(prior, c) {
					v[1]++
					break
				}
			}
			out[sv.Kind] = v
		}
		if !has(prior, r.ID) {
			rowsOf[sv.Group] = append(prior, r.ID)
		}
	}
	return out
}

func TestM4Twins(t *testing.T) {
	root := e4Env(t)
	enc := m4E4Encoder(t)
	type stream struct {
		st         *E4Stream
		translated map[int]bool
		idx        int
		label      string
	}
	dev := stream{st: GenerateE4(DefaultE4Seed, DefaultE4Families), idx: 0, label: "dev"}
	h1, _, err := LoadE4Heldout(filepath.Join("testdata", "e4_heldout.json"))
	if err != nil {
		t.Fatal(err)
	}
	h2, f2, err := LoadE4Heldout(filepath.Join("testdata", e4Heldout2Path))
	if err != nil {
		t.Fatal(err)
	}
	tr := map[int]bool{}
	for i, p := range f2.Pairs {
		for _, id := range e4Heldout2Translated {
			if p.ID == id {
				tr[i] = true
			}
		}
	}
	streams := []stream{dev, {st: h1, idx: 1, label: "heldout"}, {st: h2, translated: tr, idx: 2, label: "heldout2"}}
	type run struct{ off, cand *e4Replay }
	runs := map[int]run{}
	for si, s := range streams {
		var r run
		for _, mode := range []string{"off", "candidates"} {
			t.Setenv("QBIT_JAY_SAVE_DEDUPE", mode)
			rep, err := replayE4(filepath.Join(root, fmt.Sprintf("%d-%s-%s", si, s.st.Name, mode)), s.st, 2000)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "off" {
				r.off = rep
			} else {
				r.cand = rep
			}
		}
		runs[si] = r
	}
	score := func(s stream, recs []e4Rec, rep *e4Replay) E4Result {
		return ScoreE4(s.st, recs, func(id int64) (string, bool) { c, ok := rep.contents[id]; return c, ok }, func(id int64) []string { return rep.history[id] })
	}
	f1 := func(r E4Result) float64 {
		if r.CandRecall+r.CandPrecision == 0 {
			return 0
		}
		return 2 * r.CandRecall * r.CandPrecision / (r.CandRecall + r.CandPrecision)
	}
	thetas := []float32{0.5, 0.55, 0.6, 0.65, 0.7, 0.75, 0.8, 0.85, 0.9}
	if v := os.Getenv("QBIT_JAY_M4_FLOORS"); v != "" { // another model has another cosine range
		thetas = nil
		for _, f := range strings.Split(v, ",") {
			if x, err := strconv.ParseFloat(f, 32); err == nil {
				thetas = append(thetas, float32(x))
			}
		}
	}
	build := map[string]func(s stream, theta float32) []e4Rec{
		"embeddings only (top 2)": func(s stream, th float32) []e4Rec {
			r := runs[s.idx]
			ec := m4EmbCands(enc, s.st, r.cand.recs, 2, th)
			return m4With(r.cand.recs, func(i int, x e4Rec) ([]int64, []bool) { return ec[i], make([]bool, len(ec[i])) })
		},
		"title candidates + embeddings (top 2)": func(s stream, th float32) []e4Rec {
			r := runs[s.idx]
			ec := m4EmbCands(enc, s.st, r.cand.recs, 2, th)
			return m4With(r.off.recs, func(i int, x e4Rec) ([]int64, []bool) { return m4Union(x.Cands, x.CandMarks, ec[i], 2) })
		},
		"T4 lexical + embeddings (up to 2 more)": func(s stream, th float32) []e4Rec {
			r := runs[s.idx]
			ec := m4EmbCands(enc, s.st, r.cand.recs, 2, th)
			return m4With(r.cand.recs, func(i int, x e4Rec) ([]int64, []bool) { return m4Union(x.Cands, x.CandMarks, ec[i], 2) })
		},
	}
	names := []string{"embeddings only (top 2)", "title candidates + embeddings (top 2)", "T4 lexical + embeddings (up to 2 more)"}
	chosen := map[string]float32{}
	fmt.Println("\n### E4 twin candidates: floor sweep on the DEV stream only (recall, precision, entries on first saves)")
	fmt.Println("\n| system | floor | recall | precision | first-save entries | F1 |\n| --- | --- | --- | --- | --- | --- |")
	for _, n := range names {
		best, bestF := thetas[0], -1.0
		for _, th := range thetas {
			r := score(dev, build[n](dev, th), runs[dev.idx].cand)
			fmt.Printf("| %s | %.2f | %d/%d = %.1f %% | %d/%d = %.1f %% | %d | %.3f |\n", n, th, r.StraysWithHit, r.Strays, 100*r.CandRecall, r.DupSaveCandsHit, r.DupSaveCands, 100*r.CandPrecision, r.FirstSaveCands, f1(r))
			if f1(r) > bestF+1e-9 {
				bestF, best = f1(r), th
			}
		}
		chosen[n] = best
		fmt.Printf("\nchosen floor for %q: %.2f\n\n", n, best)
	}
	fmt.Println("\n### E4 twin candidates, 2,000 background rows, MCP handler (recall = strays shown their twin)")
	for _, s := range streams {
		r := runs[s.idx]
		fmt.Printf("\n#### %s (%d saves)\n\n| system | recall | precision | entries on first saves | saves with candidates | translations shown (heldout2) |\n| --- | --- | --- | --- | --- | --- |\n", s.label, len(s.st.Saves))
		type row struct {
			name string
			recs []e4Rec
			rep  *e4Replay
		}
		rows := []row{{"Engram (title candidates only)", r.off.recs, r.off}, {"T4 lexical twins (shipped default)", r.cand.recs, r.cand}}
		for _, n := range names {
			rows = append(rows, row{fmt.Sprintf("%s, floor %.2f", n, chosen[n]), build[n](s, chosen[n]), r.cand})
		}
		// QBIT_JAY_M4_POSTHOC=0.6,0.7 adds rows at floors nobody chose: a look at what
		// the floor trades, after the numbers above were fixed; not used to select anything.
		for _, f := range strings.Split(os.Getenv("QBIT_JAY_M4_POSTHOC"), ",") {
			if th, err := strconv.ParseFloat(f, 32); err == nil {
				rows = append(rows, row{fmt.Sprintf("post-hoc, T4 lexical + embeddings, floor %.2f", th), build[names[2]](s, float32(th)), r.cand})
			}
		}
		for _, x := range rows {
			res := score(s, x.recs, x.rep)
			trs := "n/a"
			if s.translated != nil {
				tr := m4StrayHits(s.st, x.recs, s.translated)
				trs = fmt.Sprintf("%d/%d", tr[1], tr[0])
			}
			fmt.Printf("| %s | %d/%d = %.1f %% | %d/%d = %.1f %% | %d | %d | %s |\n", x.name, res.StraysWithHit, res.Strays, 100*res.CandRecall, res.DupSaveCandsHit, res.DupSaveCands, 100*res.CandPrecision, res.FirstSaveCands, res.JudgmentSaves, trs)
		}
		kinds := map[string]bool{}
		per := make([]map[string][2]int, len(rows))
		for i, x := range rows {
			per[i] = m4KindRecall(s.st, x.recs)
			for k := range per[i] {
				kinds[k] = true
			}
		}
		var ks []string
		for k := range kinds {
			ks = append(ks, k)
		}
		sort.Strings(ks)
		hdr, sep := "| recall by kind of the repeat |", "| --- |"
		for _, k := range ks {
			hdr += " " + k + " |"
			sep += " --- |"
		}
		fmt.Println()
		fmt.Println(hdr)
		fmt.Println(sep)
		for i, x := range rows {
			line := "| " + x.name + " |"
			for _, k := range ks {
				line += fmt.Sprintf(" %d/%d |", per[i][k][1], per[i][k][0])
			}
			fmt.Println(line)
		}
	}
}
