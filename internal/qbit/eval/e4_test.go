//go:build eval

package eval

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func e4Env(tb testing.TB) string {
	tb.Helper()
	root := tb.TempDir()
	e4Isolate(tb.Setenv, filepath.Join(root, "env"))
	return root
}

func e4IntEnv(name string, def int) int {
	if n, err := strconv.Atoi(os.Getenv(name)); err == nil && n >= 0 {
		return n
	}
	return def
}

func TestE4GeneratorIsDeterministic(t *testing.T) {
	a, b := GenerateE4(DefaultE4Seed, 30), GenerateE4(DefaultE4Seed, 30)
	if a.Fingerprint() != b.Fingerprint() {
		t.Fatal("the same seed produced two streams")
	}
	if GenerateE4(DefaultE4Seed+1, 30).Fingerprint() == a.Fingerprint() {
		t.Fatal("another seed produced the same stream")
	}
}

// The ground truth must be internally consistent, or the metrics measure the
// generator and not the product.
func TestE4GroundTruth(t *testing.T) {
	st := GenerateE4(DefaultE4Seed, DefaultE4Families)
	kinds, looks, modes := map[string]int{}, map[string]int{}, map[string]int{}
	langs, projects, scopes := map[string]bool{}, map[string]bool{}, map[string]bool{}
	first := map[int]int{}
	for i, s := range st.Saves {
		if s.Seq != i {
			t.Fatalf("save %d has seq %d", i, s.Seq)
		}
		kinds[s.Kind]++
		g := st.Groups[s.Group]
		if _, seen := first[s.Group]; !seen {
			first[s.Group] = i
			if s.Kind != KindNew {
				t.Fatalf("group %d starts with kind %q", s.Group, s.Kind)
			}
		} else if s.Kind == KindNew {
			t.Fatalf("group %d has a second new save", s.Group)
		}
		if s.Project != g.Project || s.Scope != g.Scope {
			t.Fatalf("save %d leaves its group's project/scope", i)
		}
		for _, f := range s.Facts {
			if !strings.Contains(s.Content, f) {
				t.Fatalf("save %d (%s): fact %q is not in its content %q", i, s.Kind, f, s.Content)
			}
		}
		if strings.TrimSpace(s.Title) == "" || strings.TrimSpace(s.Content) == "" {
			t.Fatalf("save %d is empty", i)
		}
	}
	for _, g := range st.Groups {
		looks[g.Look]++
		modes[g.KeyMode]++
		langs[g.Lang] = true
		projects[g.Project] = true
		scopes[g.Scope] = true
		if len(g.Final) == 0 {
			t.Fatalf("group %d has no final facts", g.ID)
		}
	}
	for _, k := range []string{KindNew, KindExact, KindRetitle, KindParaphrase, KindEdit, KindUpdate, KindTranslate} {
		if kinds[k] == 0 {
			t.Errorf("no %s saves", k)
		}
	}
	for _, l := range []string{"", LookAspect, LookSubject, LookCause, LookCollide, LookTwinScope, LookTwinProject} {
		if looks[l] == 0 {
			t.Errorf("no %q groups", l)
		}
	}
	for _, m := range []string{KeyAll, KeyNone, KeyLate, KeyFirstOnly, KeyDrift} {
		if modes[m] == 0 {
			t.Errorf("no %s groups", m)
		}
	}
	if !langs["en"] || !langs["es"] || len(projects) < 4 || len(scopes) < 2 {
		t.Errorf("the stream must span both languages, several projects and scopes: %v %v %v", langs, projects, scopes)
	}
	// Different memories of one component must differ in their facts, or "lost content" cannot tell them apart.
	byProjScope := map[string]map[string]int{}
	for _, g := range st.Groups {
		k := g.Project + "|" + g.Scope + "|" + g.Comp
		if byProjScope[k] == nil {
			byProjScope[k] = map[string]int{}
		}
		if g.Look == LookTwinScope || g.Look == LookTwinProject {
			continue
		}
		fk := strings.Join(g.Final, "|")
		if other, dup := byProjScope[k][fk]; dup {
			t.Errorf("groups %d and %d in %s share their final facts", other, g.ID, k)
		}
		byProjScope[k][fk] = g.ID
	}
	t.Logf("%d saves, %d memories, %d possible merges; kinds %v; looks %v; key modes %v", len(st.Saves), len(st.Groups), st.Possible(), kinds, looks, modes)
}

func TestScoreE4(t *testing.T) {
	// Group 0 saved four times, group 1 twice, group 2 a lookalike of group 1.
	st := &E4Stream{Name: "t", Groups: []E4Group{
		{ID: 0, Final: []string{"A2"}, FamilyID: 0}, {ID: 1, Final: []string{"B"}, FamilyID: 1}, {ID: 2, Final: []string{"C"}, FamilyID: 1, Look: LookAspect},
	}, Saves: []E4Save{
		{Group: 0, Kind: KindNew}, {Group: 1, Kind: KindNew}, {Group: 0, Kind: KindExact}, {Group: 2, Kind: KindNew}, {Group: 0, Kind: KindUpdate}, {Group: 1, Kind: KindRetitle},
	}}
	rows := func(m map[int64]string) func(int64) (string, bool) {
		return func(id int64) (string, bool) { c, ok := m[id]; return c, ok }
	}

	perfect := ScoreE4(st, []e4Rec{
		{ID: 10}, {ID: 11}, {ID: 10}, {ID: 12, Cands: []int64{11}}, {ID: 10}, {ID: 11},
	}, rows(map[int64]string{10: "A2", 11: "B", 12: "C"}), nil)
	if perfect.DuplicatesLeft != 0 || perfect.WrongMerges != 0 || perfect.LostGroups != 0 || perfect.Stored != 3 {
		t.Errorf("perfect run: %+v", perfect)
	}
	if perfect.FirstSaveCands != 1 || perfect.FirstToSibling != 1 {
		t.Errorf("a lookalike candidate on a first save: %+v", perfect)
	}

	// group 0 stored as 10, 13, 14 (2 left), group 1 as 11, 15 (1 left)
	strays := ScoreE4(st, []e4Rec{
		{ID: 10}, {ID: 11}, {ID: 13, Cands: []int64{10, 11}}, {ID: 12}, {ID: 14}, {ID: 15, Cands: []int64{11}},
	}, rows(map[int64]string{10: "A1", 11: "B", 12: "C", 13: "A1", 14: "A2", 15: "B"}), nil)
	if strays.DuplicatesLeft != 3 || strays.Strays != 3 || strays.StraysWithHit != 2 || strays.WrongMerges != 0 || strays.LostGroups != 0 {
		t.Errorf("strays: %+v", strays)
	}
	if strays.DupSaveCands != 3 || strays.DupSaveCandsHit != 2 {
		t.Errorf("candidate precision counts: %+v", strays)
	}
	if strays.LeftByKind[KindExact] != 1 || strays.LeftByKind[KindUpdate] != 1 || strays.LeftByKind[KindRetitle] != 1 {
		t.Errorf("left by kind: %v", strays.LeftByKind)
	}

	// The lookalike (group 2) overwrote group 1's row: one wrong merge, and group 1 lost its facts.
	wrong := ScoreE4(st, []e4Rec{
		{ID: 10}, {ID: 11}, {ID: 10}, {ID: 11}, {ID: 10}, {ID: 11},
	}, rows(map[int64]string{10: "A2", 11: "C"}), nil)
	if wrong.WrongMerges != 1 || wrong.WrongByLook[LookAspect] != 1 || wrong.LostGroups != 1 || wrong.LostByLook[""] != 1 {
		t.Errorf("wrong merge: %+v", wrong)
	}

	failed := ScoreE4(st, []e4Rec{{Err: "boom"}, {ID: 11}, {ID: 10}, {ID: 12}, {ID: 10}, {ID: 11}},
		rows(map[int64]string{10: "A2", 11: "B", 12: "C"}), nil)
	if failed.Errors != 1 {
		t.Errorf("errors: %+v", failed)
	}
}

// A same-topic_key save that replaces another memory's text and says so (the
// previous version kept) is a warned overwrite, not lost data; the same save
// without the warning is a silent wrong merge.
func TestScoreE4Warned(t *testing.T) {
	st := &E4Stream{Name: "t", Groups: []E4Group{
		{ID: 0, Final: []string{"A"}, FamilyID: 0}, {ID: 1, Final: []string{"B"}, FamilyID: 0, Look: LookCollide},
	}, Saves: []E4Save{
		{Group: 0, Kind: KindNew}, {Group: 1, Kind: KindNew}, {Group: 1, Kind: KindExact},
	}}
	content := func(id int64) (string, bool) { return map[int64]string{10: "B"}[id], id == 10 }
	history := func(id int64) []string {
		if id == 10 {
			return []string{"A"}
		}
		return nil
	}
	warned := ScoreE4(st, []e4Rec{{ID: 10}, {ID: 10, Warned: true}, {ID: 10}}, content, history)
	if warned.WrongMerges != 1 || warned.ForeignLandings != 1 || warned.ForeignWarned != 1 || warned.ForeignSilent != 0 ||
		warned.Displaced != 1 || warned.JoinWarned != 1 || warned.JoinSilent != 0 || warned.LostGroups != 0 || warned.Warnings != 1 || warned.FalseWarnings != 0 {
		t.Errorf("warned overwrite: %+v", warned)
	}
	silent := ScoreE4(st, []e4Rec{{ID: 10}, {ID: 10}, {ID: 10}}, content, history)
	if silent.JoinSilent != 1 || silent.ForeignSilent != 1 || silent.ForeignWarned != 0 || silent.Displaced != 1 || silent.LostGroups != 1 {
		t.Errorf("silent overwrite: %+v", silent)
	}
	// a warning on a save that stayed on its own memory is a false warning
	falseWarn := ScoreE4(st, []e4Rec{{ID: 10}, {ID: 11}, {ID: 11, Warned: true}}, content, history)
	if falseWarn.FalseWarnings != 1 || falseWarn.ForeignLandings != 0 || falseWarn.Warnings != 1 {
		t.Errorf("false warning: %+v", falseWarn)
	}
}

func TestE4ParseSave(t *testing.T) {
	ok := `{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"{\"id\":7,\"judgment_required\":true,\"candidates\":[{\"id\":3},{\"id\":4}]}"}]}}`
	var r e4Rec
	e4ParseSave([]byte(ok), &r)
	if r.Err != "" || r.ID != 7 || !r.Judgment || len(r.Cands) != 2 || r.Cands[1] != 4 {
		t.Errorf("ok response: %+v", r)
	}
	marked := `{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"{\"id\":7,\"merged\":{\"id\":7,\"kind\":\"extends\"},\"topic_changed\":{\"previous_version\":2},\"candidates\":[{\"id\":3,\"likely_duplicate\":true},{\"id\":4}]}"}]}}`
	var m e4Rec
	e4ParseSave([]byte(marked), &m)
	if m.Err != "" || !m.Merged || !m.Warned || len(m.CandMarks) != 2 || !m.CandMarks[0] || m.CandMarks[1] {
		t.Errorf("marked response: %+v", m)
	}
	for name, body := range map[string]string{
		"tool error": `{"result":{"isError":true,"content":[{"text":"boom"}]}}`,
		"rpc error":  `{"error":{"message":"no"}}`,
		"no id":      `{"result":{"content":[{"text":"{\"result\":\"saved\"}"}]}}`,
		"no result":  `{"id":1}`,
		"garbage":    `nope`,
	} {
		var r e4Rec
		e4ParseSave([]byte(body), &r)
		if r.Err == "" {
			t.Errorf("%s was accepted: %+v", name, r)
		}
	}
}

// The replay goes through the real handler: a small stream, no background
// rows. It asserts only what holds on every tree (upstream included).
func TestE4Replay(t *testing.T) {
	root := e4Env(t)
	st := GenerateE4(DefaultE4Seed, 8)
	res, err := RunE4(st, root, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Errors != 0 {
		t.Fatalf("%d saves failed, first: %s", res.Errors, res.FirstError)
	}
	if res.Stored == 0 || res.Stored > res.Saves || res.DuplicatesLeft > res.Possible {
		t.Errorf("implausible result: %+v", res)
	}
	if res.Latency.N != res.Saves {
		t.Errorf("timed %d of %d saves", res.Latency.N, res.Saves)
	}
	res.Print(os.Stderr)
}

// TestE4 prints the E4 report for the dev stream (and the held-out set when it
// has pairs). Opt in with QBIT_JAY_E4=1; the baseline script sets it.
// Environment: QBIT_JAY_E4_ROUNDS (default 3), QBIT_JAY_E4_BACKGROUND (default
// 2000), QBIT_JAY_E4_FAMILIES, QBIT_JAY_E4_JSON, QBIT_JAY_EVAL_LABEL/COMMIT.
func TestE4(t *testing.T) {
	if os.Getenv("QBIT_JAY_E4") != "1" {
		t.Skip("set QBIT_JAY_E4=1 to run the E4 report")
	}
	root := e4Env(t)
	rounds, bg := e4IntEnv("QBIT_JAY_E4_ROUNDS", 3), e4IntEnv("QBIT_JAY_E4_BACKGROUND", 2000)
	label, commit := os.Getenv("QBIT_JAY_EVAL_LABEL"), os.Getenv("QBIT_JAY_EVAL_COMMIT")
	var out []E4Result
	streams := []*E4Stream{GenerateE4(DefaultE4Seed, e4IntEnv("QBIT_JAY_E4_FAMILIES", DefaultE4Families))}
	// QBIT_JAY_E4_STREAMS=dev replays the dev stream only: the held-out set is
	// run once at the end of a design, never while tuning one (S4).
	if os.Getenv("QBIT_JAY_E4_STREAMS") != "dev" {
		h, _, err := LoadE4Heldout(filepath.Join("testdata", "e4_heldout.json"))
		if err != nil {
			t.Fatal(err)
		}
		if h != nil {
			streams = append(streams, h)
		}
	}
	for _, st := range streams {
		res, err := RunE4(st, filepath.Join(root, st.Name), rounds, bg)
		if err != nil {
			t.Fatal(err)
		}
		res.Label, res.Commit = label, commit
		res.Print(os.Stdout)
		out = append(out, res)
	}
	if path := os.Getenv("QBIT_JAY_E4_JSON"); path != "" {
		if err := WriteE4JSON(path, out); err != nil {
			t.Fatal(err)
		}
	}
}

// TestE4Dump writes the dev stream and its ground truth as JSON for review:
// QBIT_JAY_E4_DUMP=/tmp/e4.json go test -tags eval -run TestE4Dump
func TestE4Dump(t *testing.T) {
	path := os.Getenv("QBIT_JAY_E4_DUMP")
	if path == "" {
		t.Skip("set QBIT_JAY_E4_DUMP=<file>")
	}
	data, err := json.MarshalIndent(GenerateE4(DefaultE4Seed, e4IntEnv("QBIT_JAY_E4_FAMILIES", DefaultE4Families)), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestE4Trace writes what every save of the dev stream did (row, merge,
// warning, candidates) and the stored texts, for review of the misses:
// QBIT_JAY_E4_TRACE=/tmp/trace.json go test -tags eval -run TestE4Trace
func TestE4Trace(t *testing.T) {
	path := os.Getenv("QBIT_JAY_E4_TRACE")
	if path == "" {
		t.Skip("set QBIT_JAY_E4_TRACE=<file>")
	}
	root := e4Env(t)
	st := GenerateE4(DefaultE4Seed, e4IntEnv("QBIT_JAY_E4_FAMILIES", DefaultE4Families))
	rep, err := replayE4(filepath.Join(root, "trace"), st, e4IntEnv("QBIT_JAY_E4_BACKGROUND", 0))
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		Seq    int     `json:"seq"`
		ID     int64   `json:"id"`
		Merged bool    `json:"merged"`
		Kind   string  `json:"merged_kind,omitempty"`
		Warned bool    `json:"warned"`
		Cands  []int64 `json:"cands"`
		Marks  []bool  `json:"marks"`
	}
	var out struct {
		Saves    []row            `json:"saves"`
		Contents map[int64]string `json:"contents"`
	}
	for i, r := range rep.recs {
		out.Saves = append(out.Saves, row{Seq: i, ID: r.ID, Merged: r.Merged, Kind: r.MergedKind, Warned: r.Warned, Cands: r.Cands, Marks: r.CandMarks})
	}
	out.Contents = rep.contents
	data, err := json.MarshalIndent(out, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}
