package store

// Twin candidates (M9 T4): after a save, the agent is shown the memory it
// probably repeats. The title lookup of FindCandidates cannot see it when the
// repeat has another title (paraphrase, retitle, a language change, an update
// without topic_key), so this looks at what the memories say.
//
// It reads, never writes a memory: the only thing stored is the pending
// relation each candidate gets so that mem_judge can be used on it, exactly as
// the title candidates have. Nothing is merged or hidden on its account.
//
// How it stays cheap. A memory is compared through its words (queryexpand.Words:
// function words dropped, stems, and the English or Spanish words the M4.1
// vocabulary pairs with them). The store keeps the words of the recent memories
// of each project and scope in memory and, on a save, reads only the rows added
// since the last one, so comparing with the latest twinLookback rows costs about
// a millisecond and does not depend on the size of the database; the first save
// of a process reads the window once. Only those rows are looked at: a repeat is
// usually saved soon after the memory it repeats, and an older one is still
// found by the title lookup when the titles share words. A second full-text
// query over the whole database would cost as much as the first (BASELINE, "M11:
// FindCandidates cost"). The kept words can be out of date for a memory edited
// or deleted after they were read, so the memories that are offered are read
// again first and dropped if they are gone or no longer similar.

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/qbitdevz/qbit-jay/internal/qbit/queryexpand"
)

const (
	// TwinMinSimilarity is the least similarity at which a memory is offered
	// as a candidate: 0.4 of the weighted words in common (see twinSimilarity).
	TwinMinSimilarity = 0.4
	// TwinMarkSimilarity is the similarity from which a candidate is marked
	// likely_duplicate.
	TwinMarkSimilarity = 0.7
	// TwinMaxExtra caps the candidates this adds to those of the title lookup.
	TwinMaxExtra = 2

	// twinLookbackRows: how many rows back from the saved one are compared.
	twinLookbackRows = 500
	// twinNeedleConcepts: how many distinctive words of the save select the
	// memories worth a full comparison, and how many of them must be present.
	twinNeedleConcepts = 12
	twinNeedleMatches  = 2
	// twinIdentifierWeight: a word that is not made of letters only (a number, a
	// path, an identifier) counts double in the similarity: it is what two texts
	// about one thing keep when the rest is reworded.
	twinIdentifierWeight = 2.0
	// twinMaxChars: only the start of a long text is compared (a document topic
	// can be 50,000 characters; the first 4,000 say what it is about).
	twinMaxChars = 4000
	// twinTried: how many of the most similar memories are tried for a pending
	// relation, some may have one already.
	twinTried = 2 * TwinMaxExtra
)

// twinLookback is a variable so that a test can shorten it.
var twinLookback int64 = twinLookbackRows

// TwinOptions controls FindTwins.
type TwinOptions struct {
	// Project and Scope restrict the search; empty uses those of the saved memory.
	Project string
	Scope   string
	// Shown are the candidates the agent already gets (the title lookup): they
	// are not offered again, and their similarity is reported.
	Shown []int64
}

// TwinResult is what FindTwins found.
type TwinResult struct {
	// Extra are the memories to add to the candidates, most similar first, each
	// with its pending relation (JudgmentID) and Similarity.
	Extra []Candidate
	// Similarity of the saved memory to every Shown id and every Extra one.
	Similarity map[int64]float64
}

// twinLabels are the labels of the memory format agents are asked to write
// (What, Why, Where, Learned): every memory has them, so they say nothing.
// The first three are function words already.
var twinLabels = map[string]bool{"learn": true}

func twinWordsOf(title, content string) []queryexpand.Word {
	if len(content) > twinMaxChars {
		content = content[:twinMaxChars]
		for !utf8.ValidString(content) {
			content = content[:len(content)-1] // not in the middle of a rune
		}
	}
	all := queryexpand.Words(title + "\n" + content)
	out := all[:0]
	for _, w := range all {
		if !twinLabels[w.Stem] {
			out = append(out, w)
		}
	}
	return out
}

// isIdentifier reports whether a word is not made of letters only.
func isIdentifier(s string) bool {
	for _, r := range s {
		if !unicode.IsLetter(r) {
			return true
		}
	}
	return false
}

func twinWeight(w queryexpand.Word) float64 {
	if isIdentifier(w.Stem) {
		return twinIdentifierWeight
	}
	return 1
}

// twinSimilarity is the Dice coefficient of two texts over their words, where a
// word counts as present in the other text when the text has it or one of its
// translations (identifiers weigh double): 2 * common / (words of a + words of b).
func twinSimilarity(a, b []queryexpand.Word) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	forms := func(ws []queryexpand.Word) map[string]struct{} {
		m := make(map[string]struct{}, len(ws)*2)
		for _, w := range ws {
			for _, f := range w.Forms {
				m[f] = struct{}{}
			}
		}
		return m
	}
	common := func(ws []queryexpand.Word, other map[string]struct{}) (found, total float64) {
		for _, w := range ws {
			wt := twinWeight(w)
			total += wt
			if twinHas(w, other) {
				found += wt
			}
		}
		return found, total
	}
	fa, ta := common(a, forms(b))
	fb, tb := common(b, forms(a))
	return (fa + fb) / (ta + tb)
}

// twinHas reports whether one of the forms of w, or one of its translations, is
// in set.
func twinHas(w queryexpand.Word, set map[string]struct{}) bool {
	for _, f := range w.Forms {
		if _, ok := set[f]; ok {
			return true
		}
	}
	for _, o := range w.Other {
		if _, ok := set[o]; ok {
			return true
		}
	}
	return false
}

// twinNeedles picks the most distinctive words of a save (identifiers first,
// then the longest): a memory has to contain at least twinNeedleMatches of them
// to be compared in full.
func twinNeedles(words []queryexpand.Word) []queryexpand.Word {
	idx := make([]int, len(words))
	for i := range idx {
		idx[i] = i
	}
	rank := func(w queryexpand.Word) int {
		n := utf8.RuneCountInString(w.Stem)
		if isIdentifier(w.Stem) {
			n += 1000
		}
		return n
	}
	sort.SliceStable(idx, func(i, j int) bool { return rank(words[idx[i]]) > rank(words[idx[j]]) })
	if len(idx) > twinNeedleConcepts {
		idx = idx[:twinNeedleConcepts]
	}
	out := make([]queryexpand.Word, len(idx))
	for i, j := range idx {
		out[i] = words[j]
	}
	return out
}

// twinRow is a memory of the window as the store keeps it.
type twinRow struct {
	id     int64
	title  string
	typ    string
	syncID string
	topic  *string
	words  []queryexpand.Word
	forms  map[string]struct{}
}

func newTwinRow(id int64, title, content, typ, syncID string, topic *string) *twinRow {
	r := &twinRow{id: id, title: title, typ: typ, syncID: syncID, topic: topic, words: twinWordsOf(title, content)}
	r.forms = make(map[string]struct{}, len(r.words)*2)
	for _, w := range r.words {
		for _, f := range w.Forms {
			r.forms[f] = struct{}{}
		}
	}
	return r
}

// twinWindowCache is the kept window of one project and scope: the live rows
// below `seen` that belong to it.
type twinWindowCache struct {
	seen int64 // every row with a lower id has been looked at
	rows map[int64]*twinRow
	used int64 // call number of the last use, for eviction
}

// twinCache holds the windows of the projects the process has saved to lately.
type twinCache struct {
	mu    sync.Mutex
	calls int64
	by    map[twinKey]*twinWindowCache
	read  int64 // rows read from the database into a window, for tests and profiles
}

type twinKey struct{ project, scope string }

// twinCacheProjects bounds the windows kept (one per project and scope); a window
// of 500 memories took 9 MB in the measurement (BASELINE, M9 T4).
const twinCacheProjects = 4

// FindTwins looks for memories of the saved one's project and scope that say
// the same thing in other words or in the other language, among the latest
// twinLookback rows, and returns up to TwinMaxExtra of them that the agent
// does not already see, with a pending relation each.
func (s *Store) FindTwins(savedID int64, opts TwinOptions) (TwinResult, error) {
	res := TwinResult{Similarity: map[int64]float64{}}
	var title, content, syncID, project, scope string
	if err := s.db.QueryRow(
		`SELECT title, content, ifnull(sync_id,''), ifnull(project,''), scope FROM observations WHERE id = ?`, savedID,
	).Scan(&title, &content, &syncID, &project, &scope); err != nil {
		return res, fmt.Errorf("FindTwins: read saved memory: %w", err)
	}
	if opts.Project != "" {
		project = opts.Project
	}
	if opts.Scope != "" {
		scope = opts.Scope
	}
	words := twinWordsOf(title, content)
	if len(words) < 3 {
		return res, nil // a few words say too little to compare
	}
	rows, err := s.twinWindow(savedID, project, scope)
	if err != nil {
		return res, err
	}
	shown := map[int64]bool{}
	var unread []any
	for _, id := range opts.Shown {
		shown[id] = true
		if r, ok := rows[id]; ok {
			res.Similarity[id] = twinSimilarity(words, r.words)
		} else {
			unread = append(unread, id)
		}
	}
	if len(unread) > 0 { // shown candidates that are not in the window (the title lookup finds older ones)
		marks := strings.TrimSuffix(strings.Repeat("?,", len(unread)), ",")
		if rs, err := s.db.Query(`SELECT id, title, content FROM observations WHERE id IN (`+marks+`)`, unread...); err == nil {
			for rs.Next() {
				var id int64
				var t, c string
				if rs.Scan(&id, &t, &c) == nil {
					res.Similarity[id] = twinSimilarity(words, twinWordsOf(t, c))
				}
			}
			_ = rs.Close()
		}
	}
	needles := twinNeedles(words)
	type hit struct {
		id  int64
		sim float64
	}
	var hits []hit
	for id, row := range rows {
		if shown[id] || id >= savedID {
			continue // the window also holds rows saved after this one when it was saved again
		}
		n := 0
		for _, nd := range needles {
			if twinHas(nd, row.forms) {
				n++
				if n >= twinNeedleMatches {
					break
				}
			}
		}
		if n < twinNeedleMatches {
			continue
		}
		if sim := twinSimilarity(words, row.words); sim >= TwinMinSimilarity {
			hits = append(hits, hit{id, sim})
		}
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].sim != hits[j].sim {
			return hits[i].sim > hits[j].sim
		}
		return hits[i].id > hits[j].id // the more recent
	})
	if len(hits) > twinTried {
		hits = hits[:twinTried]
	}
	for _, h := range hits {
		if len(res.Extra) >= TwinMaxExtra {
			break
		}
		// the kept words may be older than the memory: read it again
		var t, c, typ, sid string
		var topic *string
		if err := s.db.QueryRow(
			`SELECT title, content, type, ifnull(sync_id,''), topic_key FROM observations WHERE id = ? AND deleted_at IS NULL`, h.id,
		).Scan(&t, &c, &typ, &sid, &topic); err != nil {
			continue // deleted since
		}
		sim := twinSimilarity(words, twinWordsOf(t, c))
		if sim < TwinMinSimilarity {
			continue
		}
		h.sim = sim
		added, err := s.insertPendingCandidates(syncID, []rawCandidate{{
			id: h.id, syncID: sid, title: t, obsType: typ, topicKey: topic,
		}}, false, nil)
		if err != nil {
			return res, err
		}
		for _, c := range added {
			c.Similarity = h.sim
			res.Extra = append(res.Extra, c)
			res.Similarity[c.ID] = h.sim
		}
	}
	return res, nil
}

// twinWindow returns the kept rows of the project and scope among the latest
// twinLookback rows before savedID, reading only those added since the last call.
func (s *Store) twinWindow(savedID int64, project, scope string) (map[int64]*twinRow, error) {
	c := &s.twins
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.by == nil {
		c.by = map[twinKey]*twinWindowCache{}
	}
	c.calls++
	key := twinKey{project, scope}
	w := c.by[key]
	if w == nil {
		if len(c.by) >= twinCacheProjects { // forget the window used longest ago
			var oldest twinKey
			found := false
			for k, v := range c.by {
				if !found || v.used < c.by[oldest].used {
					oldest, found = k, true
				}
			}
			delete(c.by, oldest)
		}
		w = &twinWindowCache{rows: map[int64]*twinRow{}}
		c.by[key] = w
	}
	w.used = c.calls
	low := savedID - twinLookback
	for id := range w.rows {
		if id <= low {
			delete(w.rows, id)
		}
	}
	from := max(w.seen, low)
	rs, err := s.db.Query(
		`SELECT id, title, content, type, ifnull(sync_id,''), topic_key
		 FROM observations
		 WHERE id > ? AND id < ? AND ifnull(project,'') = ifnull(?,'') AND +scope = ? AND deleted_at IS NULL`,
		from, savedID, nullableString(project), scope)
	if err != nil {
		return nil, fmt.Errorf("FindTwins: window: %w", err)
	}
	for rs.Next() {
		var id int64
		var title, content, typ, syncID string
		var topic *string
		if err := rs.Scan(&id, &title, &content, &typ, &syncID, &topic); err != nil {
			_ = rs.Close()
			return nil, fmt.Errorf("FindTwins: window: %w", err)
		}
		w.rows[id] = newTwinRow(id, title, content, typ, syncID, topic)
		c.read++
	}
	if err := rs.Err(); err != nil {
		_ = rs.Close()
		return nil, fmt.Errorf("FindTwins: window: %w", err)
	}
	if err := rs.Close(); err != nil {
		return nil, fmt.Errorf("FindTwins: window: %w", err)
	}
	w.seen = max(w.seen, savedID-1)
	return w.rows, nil
}
