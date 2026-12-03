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
	"hash/fnv"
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
	owner twinKey // the project, scope and org it belonged to when it was read
	hash  uint64  // of the title and the start of the content the words were made from
	twinText
}

// twinSpan is the part of the id range that has been read for one project,
// scope and org: every live row of it with lo < id <= hi is in the cache, unless
// the cache dropped it since (prunedAt is the cache's prune mark at that time).
type twinSpan struct {
	lo, hi   int64
	prunedAt int64
}

// twinCache holds the prepared rows of the latest twinLookback ids, of every
// project, scope and org together, and how far each has been read. A row
// belongs to one of them, so the memory it takes is that of one window (about
// 9 MB for 500 rows, BASELINE, M9 T4) however many projects are in use.
type twinCache struct {
	mu     sync.Mutex
	rows   map[int64]*twinRow // live rows by id
	span   map[twinKey]twinSpan
	pruned int64 // rows with an id at or below it have been dropped, until a span reads them again
	read   int64 // rows read from the database, for tests and profiles
	logged map[string]bool
}

type twinKey struct{ project, scope, org string }

// twinSpanKeys bounds the spans remembered (a few bytes each).
const twinSpanKeys = 4096

// twinCut is the part of a content the words are made of: its first
// twinMaxChars characters (the database cuts the same way; the tokenizer then
// keeps at most the first twinMaxChars bytes of them, which is never more than
// the characters give).
func twinCut(content string) string {
	if len(content) <= twinMaxChars {
		return content
	}
	n := 0
	for i := range content {
		if n == twinMaxChars {
			return content[:i]
		}
		n++
	}
	return content
}

func twinHash(title, cut string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(title))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(cut))
	return h.Sum64()
}

// twinLogOnce says once per kind of failure that the lookup could not read a
// memory again; never the query or the error text.
func (s *Store) twinLogOnce(class string) {
	c := &s.twins
	c.mu.Lock()
	if c.logged == nil {
		c.logged = map[string]bool{}
	}
	seen := c.logged[class]
	c.logged[class] = true
	c.mu.Unlock()
	if !seen {
		_, _ = fmt.Fprintf(twinLogOut, "qbit-jay: FindTwins: %s failed (non-fatal; the save is kept and no twin is offered; logged once)\n", class)
	}
}

// twinFresh is a memory as it is now.
type twinFresh struct {
	title, typ, syncID string
	topic              *string
	at                 twinKey
	text               twinText
}

// FindTwins looks for memories of the saved one's project, scope and org that
// say the same thing in other words or in the other language, among the latest
// twinLookback rows, and returns up to TwinMaxExtra of them that the agent
// does not already see, with a pending relation each. The kept words only
// choose whom to look at: every memory that is offered or scored is read again,
// and counts only if it is still live and still of that project, scope and org.
func (s *Store) FindTwins(savedID int64, opts TwinOptions) (TwinResult, error) {
	res := TwinResult{Similarity: map[int64]float64{}}
	var title, content, syncID, project, scope, org string
	if opts.Saved != nil && opts.Project != "" && opts.Scope != "" {
		title, content, syncID, org = opts.Saved.Title, opts.Saved.Content, opts.Saved.SyncID, opts.Saved.Org
	} else if err := s.db.QueryRow(
		`SELECT title, content, ifnull(sync_id,''), ifnull(project,''), scope, ifnull(org,'') FROM observations WHERE id = ?`, savedID,
	).Scan(&title, &content, &syncID, &project, &scope, &org); err != nil {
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
	where := twinKey{project, scope, org}
	rows, err := s.twinWindow(savedID, where, &saved, twinHash(title, twinCut(content)))
	if err != nil {
		return res, err
	}
	shown := map[int64]bool{}
	for _, sid := range opts.Shown {
		shown[sid] = true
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
	// One read of everything that is scored or offered, as it is now.
	var args []any
	seenID := map[int64]bool{}
	for _, sid := range opts.Shown {
		if !seenID[sid] {
			seenID[sid] = true
			args = append(args, sid)
		}
	}
	for _, h := range hits {
		if !seenID[h.id] {
			seenID[h.id] = true
			args = append(args, h.id)
		}
	}
	if len(args) == 0 {
		return res, nil
	}
	fresh, err := s.twinReread(args)
	if err != nil {
		s.twinLogOnce("re-reading the memories to compare")
		return res, nil
	}
	for _, sid := range opts.Shown {
		// a candidate of another org (or one that moved) is not scored: it cannot be marked
		if f, ok := fresh[sid]; ok && f.at == where {
			res.Similarity[sid] = twinSimilarity(&saved, &f.text)
		}
	}
	var stale []int64 // kept rows that are gone or moved
	for _, h := range hits {
		if f, ok := fresh[h.id]; !ok || f.at != where {
			stale = append(stale, h.id)
		}
	}
	defer s.twinDrop(stale)
	for _, h := range hits {
		if len(res.Extra) >= TwinMaxExtra {
			break
		}
		f, ok := fresh[h.id]
		if !ok || f.at != where {
			continue // deleted or moved since
		}
		sim := twinSimilarity(&saved, &f.text)
		if sim < TwinMinSimilarity {
			continue
		}
		added, err := s.insertPendingCandidates(syncID, []rawCandidate{{
			id: h.id, syncID: f.syncID, title: f.title, obsType: f.typ, topicKey: f.topic,
		}}, false, nil)
		if err != nil {
			return res, err
		}
		for _, c := range added {
			c.Similarity = sim
			res.Extra = append(res.Extra, c)
			res.Similarity[c.ID] = sim
		}
	}
	return res, nil
}

// twinReread reads the live memories with these ids as they are now: only the
// start of the content, and the words of the kept row when the text is the one
// they were made from.
func (s *Store) twinReread(args []any) (map[int64]twinFresh, error) {
	if twinReadFault != nil {
		if err := twinReadFault(); err != nil {
			return nil, err
		}
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(args)), ",")
	rs, err := s.db.Query(
		fmt.Sprintf(`SELECT id, title, substr(content, 1, %d), type, ifnull(sync_id,''), topic_key, ifnull(project,''), scope, ifnull(org,'')
		 FROM observations WHERE deleted_at IS NULL AND id IN (`, twinMaxChars)+marks+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rs.Close() }()
	// Read everything and close the rows before touching the cache: the window
	// holds its lock while it reads, and there is one database connection.
	type reread struct {
		id      int64
		f       twinFresh
		content string
	}
	var got []reread
	for rs.Next() {
		var r reread
		if err := rs.Scan(&r.id, &r.f.title, &r.content, &r.f.typ, &r.f.syncID, &r.f.topic, &r.f.at.project, &r.f.at.scope, &r.f.at.org); err != nil {
			return nil, err
		}
		got = append(got, r)
	}
	if err := rs.Err(); err != nil {
		return nil, err
	}
	_ = rs.Close()
	out := make(map[int64]twinFresh, len(got))
	for _, r := range got {
		if kept := s.twinKept(r.id); kept != nil && kept.hash == twinHash(r.f.title, twinCut(r.content)) {
			r.f.text = kept.twinText
		} else {
			r.f.text = newTwinText(twinWordsOf(r.f.title, r.content))
		}
		out[r.id] = r.f
	}
	return out, nil
}

func (s *Store) twinKept(rid int64) *twinRow {
	c := &s.twins
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.rows[rid]
}

// twinDrop forgets kept rows that turned out to be gone or moved.
func (s *Store) twinDrop(gone []int64) {
	if len(gone) == 0 {
		return
	}
	c := &s.twins
	c.mu.Lock()
	for _, rid := range gone {
		delete(c.rows, rid)
	}
	c.mu.Unlock()
}

// twinWindow returns the kept rows of the project, scope and org among the
// latest twinLookback rows before savedID (and later ones kept from another
// save), reading only what this combination has not read yet: the rows added
// since its last call and, for a save on an older row, the rows between its own
// lower bound and the lowest one read before. A save that landed on a row
// already kept (a topic_key update) brings that row's words as they are now.
func (s *Store) twinWindow(savedID int64, where twinKey, saved *twinText, savedHash uint64) ([]*twinRow, error) {
	c := &s.twins
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.rows == nil {
		c.rows = map[int64]*twinRow{}
		c.span = map[twinKey]twinSpan{}
	}
	low := savedID - twinLookback
	if low > c.pruned {
		for rid := range c.rows {
			if rid <= low {
				delete(c.rows, rid)
			}
		}
		c.pruned = low
	}
	if _, ok := c.rows[savedID]; ok {
		c.rows[savedID] = &twinRow{id: savedID, owner: where, hash: savedHash, twinText: *saved}
	}
	sp, ok := c.span[where]
	if !ok || sp.hi < low {
		sp = twinSpan{lo: low, hi: low, prunedAt: c.pruned}
	}
	if c.pruned > sp.prunedAt { // rows at or below the prune mark are gone from the cache
		sp.lo = max(sp.lo, c.pruned)
		sp.prunedAt = c.pruned
	}
	if len(c.span) >= twinSpanKeys { // a rare crowd of projects: start over (the rows stay, none is read twice)
		c.span = map[twinKey]twinSpan{}
	}
	if low < sp.lo { // a save on an older row: the rows below what was read
		if err := s.twinLoad(where, low, sp.lo); err != nil {
			return nil, err
		}
		sp.lo = low
	}
	if savedID-1 > sp.hi {
		if err := s.twinLoad(where, sp.hi, savedID-1); err != nil {
			return nil, err
		}
		sp.hi = savedID - 1
	}
	c.span[where] = sp
	var out []*twinRow
	for _, r := range c.rows {
		if r.owner == where && r.id > low {
			out = append(out, r)
		}
	}
	return out, nil
}

// twinLoad reads the rows of the project, scope and org with from < id <= to
// into the cache (c.mu held). Only the start of the content is read.
func (s *Store) twinLoad(where twinKey, from, to int64) error {
	c := &s.twins
	rs, err := s.db.Query(
		fmt.Sprintf(`SELECT id, title, substr(content, 1, %d)
		 FROM observations
		 WHERE id > ? AND id <= ? AND ifnull(project,'') = ifnull(?,'') AND +scope = ? AND ifnull(org,'') = ? AND deleted_at IS NULL`, twinMaxChars),
		from, to, nullableString(where.project), where.scope, where.org)
	if err != nil {
		return fmt.Errorf("FindTwins: window: %w", err)
	}
	defer func() { _ = rs.Close() }()
	for rs.Next() {
		var rid int64
		var title, content string
		if err := rs.Scan(&rid, &title, &content); err != nil {
			return fmt.Errorf("FindTwins: window: %w", err)
		}
		if _, ok := c.rows[rid]; ok {
			continue
		}
		c.rows[rid] = &twinRow{id: rid, owner: where, hash: twinHash(title, twinCut(content)), twinText: newTwinText(twinWordsOf(title, content))}
		c.read++
	}
	if err := rs.Err(); err != nil {
		return fmt.Errorf("FindTwins: window: %w", err)
	}
	return nil
}
