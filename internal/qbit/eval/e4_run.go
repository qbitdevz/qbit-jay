//go:build eval

package eval

// E4 (saving) runner and scorer. A stream is replayed through the MCP
// mem_save handler of the process (the path agents use, with the arguments
// they send), then scored against its ground truth. Imports only the store,
// the MCP package and the standard library, like the other e4*.go files.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/qbitdevz/qbit-jay/internal/mcp"
	"github.com/qbitdevz/qbit-jay/internal/store"
)

// e4Rec is what one mem_save call returned.
type e4Rec struct {
	ID       int64
	Cands    []int64
	Err      string
	Judgment bool // judgment_required in the response
	Dur      time.Duration
	// Merged: the response says the save joined an existing memory (M9).
	Merged bool
	// Warned: the response says a topic_key update replaced the text with an
	// unrelated one, the previous version kept (M9).
	Warned bool
	// CandMarks: candidates[i] carried likely_duplicate=true (M9).
	CandMarks []bool
	// MergedKind: the rule the response names for a merge (same_content,
	// extends); Text: the response envelope as sent. Both
	// serve the per-pair held-out report, not the scorer.
	MergedKind string
	Text       string
}

// E4Latency summarizes mem_save latency over every timed call.
type E4Latency struct {
	N      int     `json:"n"`
	P50ms  float64 `json:"p50_ms"`
	P95ms  float64 `json:"p95_ms"`
	MeanMs float64 `json:"mean_ms"`
	MaxMs  float64 `json:"max_ms"`
}

// E4Result is the outcome of one stream on one tree.
type E4Result struct {
	Label  string `json:"label"`
	Commit string `json:"commit"`
	Stream string `json:"stream"`
	Seed   uint64 `json:"seed"`
	Rounds int    `json:"rounds"`

	Saves      int `json:"saves"`
	Groups     int `json:"groups"`
	Possible   int `json:"possible_merges"` // saves - groups
	Background int `json:"background_rows"`
	// Compaction says what happened to the FTS5 index between the background
	// load and the stream: runs of CompactFTS, or "not available" (upstream).
	Compaction string `json:"fts_compaction"`
	Errors     int    `json:"errors"`
	FirstError string `json:"first_error,omitempty"`
	// SaveDedupe is the mode of the store (M9): auto, off, or "not available".
	SaveDedupe string `json:"save_dedupe"`

	// Duplicates: memories that ground truth says are one but are stored as
	// several. Left = sum over groups of (stored rows - 1).
	Stored         int            `json:"stored_rows"`
	DuplicatesLeft int            `json:"duplicates_left"`
	DuplicateRate  float64        `json:"duplicate_rate"` // left / possible
	LeftByKind     map[string]int `json:"left_by_kind"`
	LeftByKeyMode  map[string]int `json:"left_by_key_mode"`
	MergedByKind   map[string]int `json:"merged_by_kind"`

	// Wrong merges: a row that holds saves of two ground-truth memories, and
	// memories whose latest facts are no longer stored anywhere (lost content).
	WrongMerges int            `json:"wrong_merges"`
	WrongByLook map[string]int `json:"wrong_merges_by_look"`
	LostGroups  int            `json:"lost_groups"`
	LostByLook  map[string]int `json:"lost_by_look"`
	// Displaced: memories whose latest facts are not in the current text of
	// their rows (the old "lost"); LostGroups is the part of them that is not
	// in the history of a row whose overwrite was warned either.
	Displaced int `json:"displaced_groups"`
	// ForeignLandings: saves that landed on a row whose last writer was another
	// memory (an overwrite, or a merge into another memory). Warned: the
	// response said so; Silent: it did not (the figure that must be 0).
	ForeignLandings int            `json:"foreign_landings"`
	ForeignWarned   int            `json:"foreign_warned"`
	ForeignSilent   int            `json:"foreign_silent"`
	SilentByLook    map[string]int `json:"foreign_silent_by_look"`
	// Warnings: saves whose response carried the topic change warning;
	// FalseWarnings: those on a row the same memory last wrote.
	Warnings        int            `json:"warnings"`
	FalseWarnings   int            `json:"false_warnings"`
	FalseWarnByKind map[string]int `json:"false_warnings_by_kind"`
	// Marked candidates (likely_duplicate): entries on repeat saves and how many
	// of them are the same memory; strays whose twin was marked.
	MarkedCands     int `json:"marked_candidates"`
	MarkedCandsHit  int `json:"marked_candidates_same_memory"`
	MarkedCandsWrng int `json:"marked_candidates_other_memory"`
	StraysMarked    int `json:"strays_with_marked_twin"`
	// JoinWarned / JoinSilent split WrongMerges by whether the response of the
	// save that put the second memory on the row carried the warning.
	JoinWarned int `json:"wrong_merges_warned"`
	JoinSilent int `json:"wrong_merges_silent"`
	// MergedSaves: saves the response said joined an existing memory.
	MergedSaves int `json:"merged_saves"`

	// Candidates the agent was shown (judgment_required with candidates[]).
	Strays          int     `json:"strays"` // repeats that left an extra row
	StraysWithHit   int     `json:"strays_with_hit"`
	CandRecall      float64 `json:"candidate_recall"`
	DupSaveCands    int     `json:"dup_save_candidates"` // entries returned on repeat saves
	DupSaveCandsHit int     `json:"dup_save_candidates_same_memory"`
	CandPrecision   float64 `json:"candidate_precision"`
	FirstSaveCands  int     `json:"first_save_candidates"` // entries on the first save of a memory
	FirstToSibling  int     `json:"first_save_candidates_to_lookalike"`
	FirstToOther    int     `json:"first_save_candidates_to_other"`
	JudgmentSaves   int     `json:"saves_with_candidates"`

	Latency E4Latency `json:"latency"`
}

func e4Pct(d []time.Duration, p float64) float64 {
	if len(d) == 0 {
		return 0
	}
	s := append([]time.Duration(nil), d...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	return float64(s[int(float64(len(s)-1)*p)].Microseconds()) / 1000
}

func e4Latency(d []time.Duration) E4Latency {
	l := E4Latency{N: len(d), P50ms: e4Pct(d, 0.50), P95ms: e4Pct(d, 0.95)}
	var sum, mx time.Duration
	for _, x := range d {
		sum += x
		if x > mx {
			mx = x
		}
	}
	if len(d) > 0 {
		l.MeanMs = float64(sum.Microseconds()) / 1000 / float64(len(d))
	}
	l.MaxMs = float64(mx.Microseconds()) / 1000
	return l
}

// ScoreE4 scores the recorded calls of a stream. content returns the stored
// content of a row. It is a pure function so the metrics can be unit tested.
//
// history returns the earlier texts kept for a row (its versions); it may be
// nil. They count as stored only for a row where a save was warned: a
// preserved-and-warned overwrite is no data lost, an unannounced one is.
func ScoreE4(st *E4Stream, recs []e4Rec, content func(id int64) (string, bool), history func(id int64) []string) E4Result {
	res := E4Result{
		Stream: st.Name, Seed: st.Seed, Saves: len(st.Saves), Groups: len(st.Groups), Possible: st.Possible(),
		LeftByKind: map[string]int{}, LeftByKeyMode: map[string]int{}, MergedByKind: map[string]int{},
		WrongByLook: map[string]int{}, LostByLook: map[string]int{}, SilentByLook: map[string]int{}, FalseWarnByKind: map[string]int{},
	}
	lastGroup := map[int64]int{} // row -> the memory that wrote it last
	warnedRow := map[int64]bool{}
	groupIDs := make([][]int64, len(st.Groups)) // distinct rows per group, in order
	idGroups := map[int64][]int{}               // row -> groups, in order
	has := func(ids []int64, id int64) bool {
		for _, x := range ids {
			if x == id {
				return true
			}
		}
		return false
	}
	for i, sv := range st.Saves {
		r := recs[i]
		if r.Err != "" {
			res.Errors++
			if res.FirstError == "" {
				res.FirstError = r.Err
			}
			continue
		}
		g := sv.Group
		if r.Merged {
			res.MergedSaves++
		}
		if lw, seen := lastGroup[r.ID]; seen && lw != g {
			res.ForeignLandings++
			if r.Warned {
				res.ForeignWarned++
			} else {
				res.ForeignSilent++
				res.SilentByLook[st.Groups[g].Look]++
			}
		} else if seen && r.Warned {
			res.FalseWarnings++
			res.FalseWarnByKind[sv.Kind]++
		}
		if r.Warned {
			res.Warnings++
			warnedRow[r.ID] = true
		}
		lastGroup[r.ID] = g
		prior := append([]int64(nil), groupIDs[g]...)
		if len(prior) > 0 {
			if has(prior, r.ID) {
				res.MergedByKind[sv.Kind]++
			} else {
				res.Strays++
				res.LeftByKind[sv.Kind]++
				res.LeftByKeyMode[st.Groups[g].KeyMode]++
				hit := false
				for _, c := range r.Cands {
					if has(prior, c) {
						hit = true
					}
				}
				if hit {
					res.StraysWithHit++
				}
			}
			strayMarked := false
			for i, c := range r.Cands {
				res.DupSaveCands++
				same := has(groupIDs[g], c)
				if same {
					res.DupSaveCandsHit++
				}
				if i < len(r.CandMarks) && r.CandMarks[i] {
					res.MarkedCands++
					if same {
						res.MarkedCandsHit++
						strayMarked = strayMarked || has(prior, c)
					} else {
						res.MarkedCandsWrng++
					}
				}
			}
			if strayMarked && !has(prior, r.ID) {
				res.StraysMarked++
			}
		} else {
			for _, c := range r.Cands {
				res.FirstSaveCands++
				fam := false
				for _, og := range idGroups[c] {
					if og != g && st.Groups[og].FamilyID == st.Groups[g].FamilyID {
						fam = true
					}
				}
				if fam {
					res.FirstToSibling++
				} else {
					res.FirstToOther++
				}
			}
		}
		if len(r.Cands) > 0 {
			res.JudgmentSaves++
		}
		if !has(groupIDs[g], r.ID) {
			groupIDs[g] = append(groupIDs[g], r.ID)
		}
		if !e4Has(idGroups[r.ID], g) {
			if len(idGroups[r.ID]) > 0 {
				if r.Warned {
					res.JoinWarned++
				} else {
					res.JoinSilent++
				}
			}
			idGroups[r.ID] = append(idGroups[r.ID], g)
		}
	}
	rows := map[int64]bool{}
	for g, ids := range groupIDs {
		for _, id := range ids {
			rows[id] = true
		}
		if len(ids) > 1 {
			res.DuplicatesLeft += len(ids) - 1
		}
		var all strings.Builder
		for _, id := range ids {
			c, _ := content(id)
			all.WriteString(c)
			all.WriteString("\n")
		}
		var kept strings.Builder
		for _, id := range ids {
			if warnedRow[id] && history != nil {
				for _, h := range history(id) {
					kept.WriteString(h)
					kept.WriteString("\n")
				}
			}
		}
		displaced, lost := false, false
		for _, f := range st.Groups[g].Final {
			if len(ids) == 0 || !strings.Contains(all.String(), f) {
				displaced = true
				if len(ids) == 0 || !strings.Contains(kept.String(), f) {
					lost = true
				}
			}
		}
		if displaced {
			res.Displaced++
		}
		if lost {
			res.LostGroups++
			res.LostByLook[st.Groups[g].Look]++
		}
	}
	for _, gs := range idGroups {
		if len(gs) > 1 {
			res.WrongMerges += len(gs) - 1
			look := st.Groups[gs[len(gs)-1]].Look // the memory that arrived last, else the one before
			for i := len(gs) - 1; look == "" && i >= 0; i-- {
				look = st.Groups[gs[i]].Look
			}
			res.WrongByLook[look] += len(gs) - 1
		}
	}
	res.Stored = len(rows)
	if res.Possible > 0 {
		res.DuplicateRate = float64(res.DuplicatesLeft) / float64(res.Possible)
	}
	if res.Strays > 0 {
		res.CandRecall = float64(res.StraysWithHit) / float64(res.Strays)
	}
	if res.DupSaveCands > 0 {
		res.CandPrecision = float64(res.DupSaveCandsHit) / float64(res.DupSaveCands)
	}
	var lat []time.Duration
	for _, r := range recs {
		if r.Err == "" {
			lat = append(lat, r.Dur)
		}
	}
	res.Latency = e4Latency(lat)
	return res
}

func e4Has(a []int, x int) bool {
	for _, v := range a {
		if v == x {
			return true
		}
	}
	return false
}

// e4Isolate keeps a test run away from the real data of the user.
func e4Isolate(setenv func(k, v string), root string) {
	for k, v := range map[string]string{
		"HOME": "home", "USERPROFILE": "home", "QBIT_JAY_DATA_DIR": "data", "ENGRAM_DATA_DIR": "data", "PI_CODING_AGENT_DIR": "pi",
	} {
		dir := filepath.Join(root, v)
		_ = os.MkdirAll(dir, 0o755)
		setenv(k, dir)
	}
	setenv("QBIT_JAY_NO_IMPORT", "1")
}

type e4Replay struct {
	recs       []e4Rec
	contents   map[int64]string
	history    map[int64][]string
	compaction string
	dedupe     string
}

// e4SetSaveDedupe selects the save behaviour of M9 on the store config when the
// tree has it (looked up by reflection so these files compile on upstream):
// off unless QBIT_JAY_SAVE_DEDUPE=auto or candidates (off is the product default, L7).
func e4SetSaveDedupe(cfg *store.Config) string {
	f := reflect.ValueOf(cfg).Elem().FieldByName("SaveDedupe")
	if !f.IsValid() {
		return "not available"
	}
	switch v := strings.ToLower(strings.TrimSpace(os.Getenv("QBIT_JAY_SAVE_DEDUPE"))); v {
	case "auto", "candidates":
		f.SetString(v)
		return v
	}
	f.SetString("")
	return "off"
}

// replayE4 replays the stream through the MCP handler on a fresh store in dir,
// after loading background unrelated rows.
func replayE4(dir string, st *E4Stream, background int) (*e4Replay, error) {
	cfg := store.Config{
		DataDir: dir, MaxObservationLength: 50000, MaxContextResults: 20, MaxSearchResults: 20,
		DedupeWindow: 15 * time.Minute,
	}
	dedupe := e4SetSaveDedupe(&cfg)
	s, err := store.New(cfg)
	if err != nil {
		return nil, fmt.Errorf("open store: %w", err)
	}
	defer func() { _ = s.Close() }()
	for _, p := range e4Projects { // the projects exist, as they do for an agent working in them
		if err := s.CreateSession("e4-"+p.name, p.name, "/synthetic/"+p.name); err != nil {
			return nil, fmt.Errorf("create session: %w", err)
		}
	}
	// Projects of a held-out set are not the dev stream's five: the handler
	// refuses a project no session backs, so they exist too, as for an agent.
	known := map[string]bool{}
	for _, p := range e4Projects {
		known[p.name] = true
	}
	for _, sv := range st.Saves {
		if !known[sv.Project] {
			known[sv.Project] = true
			if err := s.CreateSession("e4-"+sv.Project, sv.Project, "/synthetic/"+sv.Project); err != nil {
				return nil, fmt.Errorf("create session: %w", err)
			}
		}
	}
	if err := e4Background(s, background); err != nil {
		return nil, err
	}
	comp, err := e4Compact(s)
	if err != nil {
		return nil, err
	}
	srv := mcp.NewServerWithConfig(s, mcp.MCPConfig{}, mcp.ProfileAgent)
	out := &e4Replay{recs: make([]e4Rec, len(st.Saves)), contents: map[int64]string{}, history: map[int64][]string{}, compaction: comp, dedupe: dedupe}
	for i, sv := range st.Saves {
		args := map[string]any{"title": sv.Title, "content": sv.Content, "type": sv.Type, "scope": sv.Scope, "project": sv.Project}
		if sv.TopicKey != "" {
			args["topic_key"] = sv.TopicKey
		}
		raw, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0", "id": i + 1, "method": "tools/call",
			"params": map[string]any{"name": "mem_save", "arguments": args},
		})
		t := time.Now()
		msg := srv.HandleMessage(context.Background(), raw)
		enc, merr := json.Marshal(msg)
		d := time.Since(t)
		rec := e4Rec{Dur: d}
		if merr != nil {
			rec.Err = merr.Error()
		} else {
			e4ParseSave(enc, &rec)
		}
		out.recs[i] = rec
	}
	for _, r := range out.recs {
		if r.Err != "" {
			continue
		}
		if _, ok := out.contents[r.ID]; ok {
			continue
		}
		o, err := s.GetObservation(r.ID)
		if err != nil {
			return nil, fmt.Errorf("read back #%d: %w", r.ID, err)
		}
		out.contents[r.ID] = o.Content
		vs, err := s.GetObservationVersions(r.ID)
		if err != nil {
			return nil, fmt.Errorf("read versions of #%d: %w", r.ID, err)
		}
		for _, v := range vs {
			out.history[r.ID] = append(out.history[r.ID], v.Title+"\n"+v.Content)
		}
	}
	return out, nil
}

// e4Compact compacts the FTS5 index the way the fork's own idle compaction
// does, before the stream, when the store has CompactFTS (M11; upstream has
// not). It is looked up by reflection so these files compile on both trees. A
// product that runs for a while has compacted by the time an agent saves;
// docs/qbit/BASELINE.md (M11) measures mem_save on a compacted index.
func e4Compact(s *store.Store) (string, error) {
	if os.Getenv("QBIT_JAY_E4_COMPACT") == "off" {
		return "left as loaded (QBIT_JAY_E4_COMPACT=off)", nil
	}
	m := reflect.ValueOf(s).MethodByName("CompactFTS")
	if !m.IsValid() {
		return "not available", nil
	}
	for runs := 1; runs <= 100; runs++ {
		out := m.Call([]reflect.Value{reflect.ValueOf(context.Background())})
		if err, _ := out[1].Interface().(error); err != nil {
			return "", fmt.Errorf("compact fts: %w", err)
		}
		res := out[0]
		if res.FieldByName("Skipped").String() == "contention" {
			time.Sleep(100 * time.Millisecond)
			continue
		}
		if !res.FieldByName("Truncated").Bool() {
			return fmt.Sprintf("%d run(s), segments %d -> %d", runs, res.FieldByName("SegmentsBefore").Int(), res.FieldByName("SegmentsAfter").Int()), nil
		}
	}
	return "", errors.New("compact fts: still truncated after 100 runs")
}

// e4ParseSave reads a JSON-RPC response of mem_save: the envelope the handler
// returns carries id and candidates[].
func e4ParseSave(enc []byte, rec *e4Rec) {
	var resp struct {
		Error  *struct{ Message string } `json:"error"`
		Result *struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal(enc, &resp); err != nil {
		rec.Err = "undecodable response: " + err.Error()
		return
	}
	if resp.Error != nil {
		rec.Err = "rpc error: " + resp.Error.Message
		return
	}
	if resp.Result == nil || len(resp.Result.Content) == 0 {
		rec.Err = "response has no result"
		return
	}
	if resp.Result.IsError {
		rec.Err = "tool error: " + resp.Result.Content[0].Text
		return
	}
	var env struct {
		ID           *int64         `json:"id"`
		Judgment     bool           `json:"judgment_required"`
		Merged       map[string]any `json:"merged"`
		TopicChanged map[string]any `json:"topic_changed"`
		Candidates   []struct {
			ID     int64 `json:"id"`
			Likely bool  `json:"likely_duplicate"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal([]byte(resp.Result.Content[0].Text), &env); err != nil {
		rec.Err = "envelope is not JSON: " + err.Error()
		return
	}
	if env.ID == nil {
		rec.Err = "response carries no id"
		return
	}
	rec.ID, rec.Judgment = *env.ID, env.Judgment
	rec.Merged, rec.Warned = env.Merged != nil, env.TopicChanged != nil
	rec.Text = resp.Result.Content[0].Text
	if k, ok := env.Merged["kind"].(string); ok {
		rec.MergedKind = k
	}
	for _, c := range env.Candidates {
		rec.Cands = append(rec.Cands, c.ID)
		rec.CandMarks = append(rec.CandMarks, c.Likely)
	}
}

// e4Background stores n unrelated rows (pseudo-words that match nothing in the
// stream) so the save runs against a database of a realistic size.
func e4Background(s *store.Store, n int) error {
	if n <= 0 {
		return nil
	}
	rng := rand.New(rand.NewPCG(7, 11))
	syl := []string{"ka", "lo", "mi", "ru", "ve", "zo", "qu", "ta", "ne", "xi", "po", "dra"}
	word := func() string {
		var b strings.Builder
		for i := 0; i < 3+rng.IntN(2); i++ {
			b.WriteString(syl[rng.IntN(len(syl))])
		}
		return b.String()
	}
	for i := 0; i < n; i++ {
		p := e4Projects[i%len(e4Projects)]
		var c strings.Builder
		for j := 0; j < 40; j++ {
			c.WriteString(word())
			c.WriteString(" ")
		}
		if _, err := s.AddObservation(store.AddObservationParams{
			SessionID: "e4-" + p.name, Type: "manual", Title: fmt.Sprintf("%s %s %d", word(), word(), i),
			Content: c.String(), Project: p.name, Scope: "project",
		}); err != nil {
			return fmt.Errorf("background row %d: %w", i, err)
		}
	}
	return nil
}

// RunE4 replays the stream in rounds fresh databases under root. The outcome
// is taken from round 1 (and compared with the others); latency pools every
// round.
func RunE4(st *E4Stream, root string, rounds, background int) (E4Result, error) {
	if rounds < 1 {
		rounds = 1
	}
	var first E4Result
	var lat []time.Duration
	compaction, dedupe := "", ""
	for r := 0; r < rounds; r++ {
		rep, err := replayE4(filepath.Join(root, fmt.Sprintf("round-%d", r+1)), st, background)
		if err != nil {
			return first, err
		}
		compaction, dedupe = rep.compaction, rep.dedupe
		res := ScoreE4(st, rep.recs, func(id int64) (string, bool) { c, ok := rep.contents[id]; return c, ok },
			func(id int64) []string { return rep.history[id] })
		for _, x := range rep.recs {
			if x.Err == "" {
				lat = append(lat, x.Dur)
			}
		}
		if r == 0 {
			first = res
			continue
		}
		if res.DuplicatesLeft != first.DuplicatesLeft || res.WrongMerges != first.WrongMerges || res.Stored != first.Stored || res.StraysWithHit != first.StraysWithHit {
			return first, fmt.Errorf("round %d differs from round 1 (left %d/%d, wrong %d/%d, stored %d/%d): the replay is not deterministic",
				r+1, res.DuplicatesLeft, first.DuplicatesLeft, res.WrongMerges, first.WrongMerges, res.Stored, first.Stored)
		}
	}
	first.Compaction = compaction
	first.SaveDedupe = dedupe
	first.Rounds = rounds
	first.Background = background
	first.Latency = e4Latency(lat)
	return first, nil
}

// Print renders the result as a text table.
func (r E4Result) Print(w io.Writer) {
	_, _ = fmt.Fprintf(w, "\nE4 Saving: %s, stream %q (seed %d), %d saves of %d memories (%d merges possible), %d background rows, %d round(s)\n",
		r.Label, r.Stream, r.Seed, r.Saves, r.Groups, r.Possible, r.Background, r.Rounds)
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	row := func(k string, v any) { _, _ = fmt.Fprintf(tw, "%s\t%v\n", k, v) }
	row("fts5 index before the stream", r.Compaction)
	row("save dedupe (M9)", r.SaveDedupe)
	row("errors", r.Errors)
	row("stored rows", r.Stored)
	row("duplicates left", fmt.Sprintf("%d (%.1f%% of the %d possible)", r.DuplicatesLeft, r.DuplicateRate*100, r.Possible))
	row("  by save kind", e4Map(r.LeftByKind))
	row("  by topic_key behaviour", e4Map(r.LeftByKeyMode))
	row("merged into the right row", e4Map(r.MergedByKind))
	row("wrong merges (must be 0)", fmt.Sprintf("%d %s", r.WrongMerges, e4Map(r.WrongByLook)))
	row("memories whose latest facts are lost", fmt.Sprintf("%d %s (%d not in their row's current text, %d of them kept in a warned row's history)", r.LostGroups, e4Map(r.LostByLook), r.Displaced, r.Displaced-r.LostGroups))
	row("wrong merges, by the save that made them", fmt.Sprintf("%d warned, %d silent", r.JoinWarned, r.JoinSilent))
	row("saves that landed on another memory's row", fmt.Sprintf("%d (%d warned, %d silent %s)", r.ForeignLandings, r.ForeignWarned, r.ForeignSilent, e4Map(r.SilentByLook)))
	row("topic-change warnings (removed in L7, 0 expected)", fmt.Sprintf("%d (%d on a row the same memory last wrote %s)", r.Warnings, r.FalseWarnings, e4Map(r.FalseWarnByKind)))
	row("saves the response says joined a memory", r.MergedSaves)
	row("candidates marked likely_duplicate", fmt.Sprintf("%d (same memory %d, other %d); strays with a marked twin %d", r.MarkedCands, r.MarkedCandsHit, r.MarkedCandsWrng, r.StraysMarked))
	row("candidate recall (strays shown their twin)", fmt.Sprintf("%d/%d = %.1f%%", r.StraysWithHit, r.Strays, r.CandRecall*100))
	row("candidate precision (entries on repeat saves)", fmt.Sprintf("%d/%d = %.1f%%", r.DupSaveCandsHit, r.DupSaveCands, r.CandPrecision*100))
	row("candidates on first saves", fmt.Sprintf("%d (to a lookalike of the family %d, to other memories %d)", r.FirstSaveCands, r.FirstToSibling, r.FirstToOther))
	row("saves with candidates", r.JudgmentSaves)
	row("mem_save p50 / p95 / mean / max (ms)", fmt.Sprintf("%.2f / %.2f / %.2f / %.2f over %d calls", r.Latency.P50ms, r.Latency.P95ms, r.Latency.MeanMs, r.Latency.MaxMs, r.Latency.N))
	_ = tw.Flush()
}

func e4Map(m map[string]int) string {
	if len(m) == 0 {
		return "-"
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		name := k
		if name == "" {
			name = "plain"
		}
		parts = append(parts, fmt.Sprintf("%s=%d", name, m[k]))
	}
	return "[" + strings.Join(parts, " ") + "]"
}

// WriteE4JSON stores results at path.
func WriteE4JSON(path string, res []E4Result) error {
	data, err := json.MarshalIndent(res, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}
