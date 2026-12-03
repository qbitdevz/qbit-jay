package store

// Saving without duplicates (M9), opt-in (L7): QBIT_JAY_SAVE_DEDUPE=auto turns
// it on; the default, off (the store's zero value), is byte-for-byte what
// upstream Engram does. It applies only to a save that asks for it
// (AddObservationParams.Dedupe: MCP mem_save, whose response tells the agent);
// the CLI, the HTTP API, imports and sync save as upstream does. A save with a
// matching topic_key always updates that memory in place and keeps the replaced
// text in its history (upstream), with no warning of any kind. Under auto:
//
// A save with no matching topic_key is merged into a recent memory of the same
// project, scope, org and type only when it says the same thing, which is
// decided on the text exactly as written, with whitespace as the only thing
// that is ignored (L9: punctuation, symbols, signs and case are words; "a == b"
// and "a != b", "> 5" and "< 5", C++ and C# are different texts):
//
//  1. same_content: the same words in the same order. The memory keeps its
//     text; the title and text of this save go to its history when either
//     differs by a byte.
//  2. extends: the new text starts with the memory's text and continues it
//     (after whitespace, or a sentence stop), so it says what the memory says
//     and more. The memory now holds the new text; the old one is in its history.
//
// A shorter text that is found inside a memory is not a repeat of it ("Never
// deploy on friday unless..." contains "deploy on friday unless..."), and a
// guess from shared numbers is not a revision: both are saved as new memories
// and the response marks likely duplicates among the candidates for the agent
// to decide. A keyed save that joins a memory with no topic_key gives it the
// key; a memory that has another topic_key is never joined. Nothing is lost
// whichever way a merge goes: both texts, byte for byte, stay in the memory or
// in its history.

import (
	"database/sql"
	"log"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// SaveDedupeMode selects the duplicate handling of a save.
type SaveDedupeMode string

const (
	// SaveDedupeOff (the zero value, and the default of qbit-jay's commands) is
	// today's behaviour; QBIT_JAY_SAVE_DEDUPE=auto selects auto.
	SaveDedupeOff SaveDedupeMode = ""
	// SaveDedupeCandidates only shows: the response of a save lists the memory
	// it probably repeats (FindTwins) and marks it likely_duplicate. Nothing is
	// merged and no memory is written differently.
	SaveDedupeCandidates SaveDedupeMode = "candidates"
	// SaveDedupeAuto merges provable repeats and marks likely duplicates; it
	// shows the candidates of SaveDedupeCandidates too.
	SaveDedupeAuto SaveDedupeMode = "auto"
)

// ParseSaveDedupeMode maps the value of QBIT_JAY_SAVE_DEDUPE: "auto", "on",
// "true", "1" and "yes" (any case) opt in to merging and candidates;
// "candidates" to the candidates alone; "", "off", "false", "0" and "no"
// select today's behaviour. Any other value selects it too, with known false:
// whoever set it deserves a warning, not a silent no-op.
func ParseSaveDedupeMode(v string) (mode SaveDedupeMode, known bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "auto", "on", "true", "1", "yes":
		return SaveDedupeAuto, true
	case "candidates":
		return SaveDedupeCandidates, true
	case "", "off", "false", "0", "no":
		return SaveDedupeOff, true
	}
	return SaveDedupeOff, false
}

// Kinds of merge a save can make.
const (
	// SaveMergeSameContent: the text is the one of an existing memory, up to
	// whitespace (the title differs, or the dedupe window passed).
	SaveMergeSameContent = "same_content"
	// SaveMergeExtends: the text starts with the existing memory's text and
	// adds to it; the memory now holds the longer text.
	SaveMergeExtends = "extends"
)

// SaveMerge says that a save did not create a memory but joined an existing one.
type SaveMerge struct {
	Kind string `json:"kind"`
	ID   int64  `json:"id"`
}

const (
	// mergeMinChars: shorter texts say too little to call a repeat.
	mergeMinChars = 40
	// mergeMinRatio: the shorter text must be at least this share of the longer
	// one; a fragment of a long memory is a note of its own.
	mergeMinRatio = 0.6
	// mergeScanRows and mergeScanSpan bound the lookup: the most recent
	// memories of the project and scope, among the latest inserted rows.
	mergeScanRows = 30
	mergeScanSpan = 150
)

// SaveDedupeEnabled reports whether this store merges repeats and marks likely
// duplicates (QBIT_JAY_SAVE_DEDUPE=auto).
func (s *Store) SaveDedupeEnabled() bool { return s.cfg.SaveDedupe == SaveDedupeAuto }

// SaveCandidatesEnabled reports whether a save shows the twin memories it
// probably repeats (QBIT_JAY_SAVE_DEDUPE=candidates, or auto).
func (s *Store) SaveCandidatesEnabled() bool {
	return s.cfg.SaveDedupe == SaveDedupeCandidates || s.cfg.SaveDedupe == SaveDedupeAuto
}

// ContentOverlap is the share of the words of the shorter text that the other
// text has: 1 when one text's words are all in the other, 0 when they share
// none or either has no words. Words are lower-cased runs of letters and
// digits; single letters are ignored.
func ContentOverlap(a, b string) float64 {
	wa, wb := wordSet(a), wordSet(b)
	small, big := wa, wb
	if len(small) > len(big) {
		small, big = big, small
	}
	if len(small) == 0 {
		return 0
	}
	n := 0
	for w := range small {
		if _, ok := big[w]; ok {
			n++
		}
	}
	return float64(n) / float64(len(small))
}

func wordSet(s string) map[string]struct{} {
	out := map[string]struct{}{}
	var b strings.Builder
	digits := true
	flush := func() {
		if b.Len() > 0 {
			if w := b.String(); digits || utf8.RuneCountInString(w) > 1 {
				out[w] = struct{}{}
			}
		}
		b.Reset()
		digits = true
	}
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			if !unicode.IsDigit(r) {
				digits = false
			}
			b.WriteRune(unicode.ToLower(r))
			continue
		}
		flush()
	}
	flush()
	return out
}

// normalizeSpace collapses every run of whitespace to one space and trims the
// ends. It is the only normalization an equality or a continuation is decided
// on: punctuation, symbols, signs and case change what a text says.
func normalizeSpace(s string) string { return strings.Join(strings.Fields(s), " ") }

// continues reports whether newNorm starts with oldNorm and goes on from there
// as a sentence would: after a space, or after a stop that ends a sentence
// (". ", ", ", "。"), never glued to the last word ("C" and "C++", "5" and
// "5%", "5" and "5.5"). Both are whitespace-normalized.
func continues(newNorm, oldNorm string) bool {
	if len(newNorm) <= len(oldNorm) || !strings.HasPrefix(newNorm, oldNorm) {
		return false
	}
	r, size := utf8.DecodeRuneInString(newNorm[len(oldNorm):])
	switch r {
	case ' ', '。', '！', '？', '，', '；', '：':
		return true
	case '.', ',', ';', ':', '!', '?':
		rest := newNorm[len(oldNorm)+size:]
		return rest == "" || rest[0] == ' '
	}
	return false
}

// findMergeTargetFn is the duplicate lookup of a save; tests replace it to
// make the lookup fail.
var findMergeTargetFn = (*Store).findMergeTargetTx

// saveDedupeLogf and saveDedupeLookupOnce report a failing lookup, once.
var (
	saveDedupeLogf       = log.Printf
	saveDedupeLookupOnce sync.Once
)

type mergeTarget struct {
	id      int64
	kind    string
	title   string
	content string
	ownKey  string  // the memory's topic_key, "" when it has none
	score   float64 // longer = better; same_content wins outright
}

// findMergeTargetTx looks for a recent memory of the same project, scope, org
// and type whose text is the save's text or that the save's text continues. It
// returns nil when there is none. Nothing is written.
func (s *Store) findMergeTargetTx(tx *sql.Tx, project, scope, org, typ, topicKey, content string) (*mergeTarget, error) {
	norm := normalizeSpace(content)
	if len(norm) < mergeMinChars {
		return nil, nil
	}
	n := utf8.RuneCountInString(content)
	// +scope keeps SQLite on the type index (type, rowid): most rows share a scope, few share a type
	rows, err := tx.Query(
		`SELECT id, title, content, ifnull(topic_key, '')
		 FROM observations
		 WHERE id > (SELECT COALESCE(MAX(id), 0) FROM observations) - ?
		   AND ifnull(project, '') = ifnull(?, '')
		   AND +scope = ?
		   AND ifnull(org, '') = ifnull(?, '')
		   AND type = ?
		   AND deleted_at IS NULL
		   AND length(content) BETWEEN ? AND ?
		 ORDER BY id DESC
		 LIMIT ?`,
		mergeScanSpan, nullableString(project), scope, nullableString(org), typ, n/2-1, n*2+1, mergeScanRows,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var best *mergeTarget
	for rows.Next() {
		var id int64
		var title, old, ownKey string
		if err := rows.Scan(&id, &title, &old, &ownKey); err != nil {
			return nil, err
		}
		if ownKey != "" && topicKey != "" {
			continue // two explicit topics are two memories, whatever they say
		}
		// a text over the ordinary limit (a document topic) replaces nothing in a
		// memory that is not that topic; it may still be found equal
		overflow := ownKey == "" && topicKey != "" && s.cfg.MaxObservationLength > 0 && len(content) > s.cfg.MaxObservationLength
		on := normalizeSpace(old)
		var kind string
		var ratio float64
		switch {
		case on == norm:
			kind, ratio = SaveMergeSameContent, 2
		case !overflow && len(on) >= mergeMinChars && continues(norm, on) && float64(len(on)) >= mergeMinRatio*float64(len(norm)):
			kind, ratio = SaveMergeExtends, float64(len(on))/float64(len(norm))
		default:
			continue
		}
		if best == nil || ratio > best.score {
			best = &mergeTarget{id: id, kind: kind, title: title, content: old, ownKey: ownKey, score: ratio}
		}
		if kind == SaveMergeSameContent {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return best, nil
}

// applyMergeTx joins the save to its target and returns the memory's state for
// the sync mutation. Nothing of either text is dropped: an extension keeps the
// old text in the history, a repeat that differs by a byte or a title keeps
// this save's. A keyed save gives its topic_key to a memory that has none.
func (s *Store) applyMergeTx(tx *sql.Tx, t *mergeTarget, title, content, normHash, topicKey string) (*Observation, error) {
	keySet, keyArgs := "", []any(nil)
	if t.ownKey == "" && topicKey != "" {
		keySet, keyArgs = ", topic_key = ?", []any{topicKey}
	}
	switch t.kind {
	case SaveMergeExtends:
		prev, err := s.getObservationTx(tx, t.id)
		if err != nil {
			return nil, err
		}
		if err := s.captureObservationVersionTx(tx, prev); err != nil {
			return nil, err
		}
		args := append([]any{title, content, normHash}, keyArgs...)
		if _, err := s.execHook(tx,
			`UPDATE observations
			 SET title = ?, content = ?, normalized_hash = ?`+keySet+`,
			     revision_count = revision_count + 1,
			     last_seen_at = datetime('now'), updated_at = ?
			 WHERE id = ?`,
			append(args, Now(), t.id)...,
		); err != nil {
			return nil, err
		}
	default:
		if title != t.title || content != t.content {
			// the title and the bytes this save came with are part of what was said
			if err := s.captureObservationVersionTx(tx, &Observation{ID: t.id, Title: title, Content: content}); err != nil {
				return nil, err
			}
		}
		if _, err := s.execHook(tx,
			`UPDATE observations
			 SET duplicate_count = duplicate_count + 1`+keySet+`,
			     last_seen_at = datetime('now'), updated_at = ?
			 WHERE id = ?`,
			append(keyArgs, Now(), t.id)...,
		); err != nil {
			return nil, err
		}
	}
	return s.getObservationTx(tx, t.id)
}
