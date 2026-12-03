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
// vocabulary pairs with them), prepared once when the row is first read. The
// store keeps the prepared rows of the latest twinLookback ids, of every project
// and scope together, and on a save reads only the rows of its own project and
// scope added since the last one, so comparing with the window costs about a
// millisecond whatever the size of the database or the number of projects (a
// cache per project, dropped when more projects were in use than it held, read
// the same rows again and again: BASELINE, "M9 T4 speed"). The first save of a
// process reads the window once. Only those rows are looked at: a repeat is
// usually saved soon after the memory it repeats, and an older one is still
// found by the title lookup when the titles share words. A second full-text
// query over the whole database would cost as much as the first (BASELINE, "M11:
// FindCandidates cost"). The kept words can be out of date for a memory edited
// or deleted after they were read, so the memories that are offered are read
// again first and dropped if they are gone or no longer similar.

import (
	"fmt"
	"io"
	"os"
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

// twinLogOut receives the one-line notes of FindTwins; twinReadFault is a test
// seam that makes the re-read of the memories to offer fail.
var (
	twinLogOut    io.Writer = os.Stderr
	twinReadFault func() error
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
	// Saved is the memory just saved when the caller has it already (the MCP
	// handler read it to build its answer): FindTwins then does not read it
	// again. It is used only with Project and Scope given.
	Saved *TwinSaved
}

// TwinSaved is what FindTwins needs of the saved memory.
type TwinSaved struct {
	Title, Content, SyncID string
	// Org is the org the saved memory is stored with (empty: none).
	Org string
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

// twinText is a text ready to be compared: its words, every form a word of
// another text may match it by, and the weight of each word. It is built once
// per memory.
type twinText struct {
	words   []queryexpand.Word
	forms   map[string]struct{}
	weights []float64
	total   float64 // sum of the weights
}

func newTwinText(words []queryexpand.Word) twinText {
	t := twinText{words: words, forms: make(map[string]struct{}, len(words)*2), weights: make([]float64, len(words))}
	for i, w := range words {
		for _, f := range w.Forms {
			t.forms[f] = struct{}{}
		}
		t.weights[i] = twinWeight(w)
		t.total += t.weights[i]
	}
	return t
}

// twinSimilarity is the Dice coefficient of two texts over their words, where a
// word counts as present in the other text when the text has it or one of its
// translations (identifiers weigh double): 2 * common / (words of a + words of b).
func twinSimilarity(a, b *twinText) float64 {
	if len(a.words) == 0 || len(b.words) == 0 {
		return 0
	}
	found := func(t, other *twinText) (f float64) {
		for i, w := range t.words {
			if twinHas(w, other.forms) {
				f += t.weights[i]
			}
		}
		return f
	}
	return (found(a, b) + found(b, a)) / (a.total + b.total)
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
	id    int64
	owner twinKey // the project and scope it belongs to
	twinText
}

// twinCache holds the prepared rows of the latest twinLookback ids, of every
// project and scope together, and how far each project and scope has been read.
// A row belongs to one project and scope, so the memory it takes is that of one
// window (about 9 MB for 500 rows, BASELINE, M9 T4) however many projects are in
// use.
type twinCache struct {
	mu   sync.Mutex
	rows map[int64]*twinRow // live rows by id; ids at or below the last low mark are dropped
	seen map[twinKey]int64  // per project and scope: every row with a lower id has been looked at
	read int64              // rows read from the database, for tests and profiles
}

type twinKey struct{ project, scope string }

// twinSeenKeys bounds the project and scope pairs remembered (a few bytes each).
const twinSeenKeys = 4096

// FindTwins looks for memories of the saved one's project and scope that say
// the same thing in other words or in the other language, among the latest
// twinLookback rows, and returns up to TwinMaxExtra of them that the agent
// does not already see, with a pending relation each.
func (s *Store) FindTwins(savedID int64, opts TwinOptions) (TwinResult, error) {
	res := TwinResult{Similarity: map[int64]float64{}}
	var title, content, syncID, project, scope string
	if opts.Saved != nil && opts.Project != "" && opts.Scope != "" {
		title, content, syncID = opts.Saved.Title, opts.Saved.Content, opts.Saved.SyncID
	} else if err := s.db.QueryRow(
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
	saved := newTwinText(words)
	rows, err := s.twinWindow(savedID, twinKey{project, scope}, &saved)
	if err != nil {
		return res, err
	}
	shown := map[int64]bool{}
	for _, id := range opts.Shown {
		shown[id] = true
	}
	inWindow := map[int64]*twinRow{}
	if len(shown) > 0 {
		for _, r := range rows {
			if shown[r.id] {
				inWindow[r.id] = r
			}
		}
	}
	var unread []any
	for _, id := range opts.Shown {
		if r, ok := inWindow[id]; ok {
			res.Similarity[id] = twinSimilarity(&saved, &r.twinText)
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
					other := newTwinText(twinWordsOf(t, c))
					res.Similarity[id] = twinSimilarity(&saved, &other)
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
	for _, row := range rows {
		if shown[row.id] || row.id >= savedID {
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
		if sim := twinSimilarity(&saved, &row.twinText); sim >= TwinMinSimilarity {
			hits = append(hits, hit{row.id, sim})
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
	if len(hits) == 0 {
		return res, nil
	}
	// the kept words may be older than the memory: read the ones to offer again, in one query
	type current struct {
		title, content, typ, syncID string
		topic                       *string
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(hits)), ",")
	ids := make([]any, len(hits))
	for i, h := range hits {
		ids[i] = h.id
	}
	fresh := map[int64]current{}
	if rs, err := s.db.Query(
		`SELECT id, title, content, type, ifnull(sync_id,''), topic_key FROM observations WHERE id IN (`+marks+`) AND deleted_at IS NULL`, ids...,
	); err == nil {
		for rs.Next() {
			var id int64
			var c current
			if rs.Scan(&id, &c.title, &c.content, &c.typ, &c.syncID, &c.topic) == nil {
				fresh[id] = c
			}
		}
		_ = rs.Close()
	}
	for _, h := range hits {
		if len(res.Extra) >= TwinMaxExtra {
			break
		}
		cur, ok := fresh[h.id]
		if !ok {
			continue // deleted since
		}
		again := newTwinText(twinWordsOf(cur.title, cur.content))
		sim := twinSimilarity(&saved, &again)
		if sim < TwinMinSimilarity {
			continue
		}
		h.sim = sim
		added, err := s.insertPendingCandidates(syncID, []rawCandidate{{
			id: h.id, syncID: cur.syncID, title: cur.title, obsType: cur.typ, topicKey: cur.topic,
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
// twinLookback rows before savedID (and any later ones kept from another save),
// reading only those of this project and scope added since the last call. A save
// that landed on a row already kept (a topic_key update) brings that row's words
// as they are now (saved), so the kept ones are not older than the save.
func (s *Store) twinWindow(savedID int64, key twinKey, saved *twinText) ([]*twinRow, error) {
	c := &s.twins
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.rows == nil {
		c.rows = map[int64]*twinRow{}
		c.seen = map[twinKey]int64{}
	}
	low := savedID - twinLookback
	for id := range c.rows {
		if id <= low {
			delete(c.rows, id)
		}
	}
	if r, ok := c.rows[savedID]; ok {
		c.rows[savedID] = &twinRow{id: savedID, owner: r.owner, twinText: *saved}
	}
	from := max(c.seen[key], low)
	rs, err := s.db.Query(
		`SELECT id, title, content
		 FROM observations
		 WHERE id > ? AND id < ? AND ifnull(project,'') = ifnull(?,'') AND +scope = ? AND deleted_at IS NULL`,
		from, savedID, nullableString(key.project), key.scope)
	if err != nil {
		return nil, fmt.Errorf("FindTwins: window: %w", err)
	}
	for rs.Next() {
		var id int64
		var title, content string
		if err := rs.Scan(&id, &title, &content); err != nil {
			_ = rs.Close()
			return nil, fmt.Errorf("FindTwins: window: %w", err)
		}
		if _, ok := c.rows[id]; ok {
			continue
		}
		c.rows[id] = &twinRow{id: id, owner: key, twinText: newTwinText(twinWordsOf(title, content))}
		c.read++
	}
	if err := rs.Err(); err != nil {
		_ = rs.Close()
		return nil, fmt.Errorf("FindTwins: window: %w", err)
	}
	if err := rs.Close(); err != nil {
		return nil, fmt.Errorf("FindTwins: window: %w", err)
	}
	if len(c.seen) >= twinSeenKeys { // a rare crowd of projects: start over (the rows stay, none is read twice)
		c.seen = map[twinKey]int64{}
	}
	c.seen[key] = max(c.seen[key], savedID-1)
	var out []*twinRow
	for _, r := range c.rows {
		if r.owner == key {
			out = append(out, r)
		}
	}
	return out, nil
}
