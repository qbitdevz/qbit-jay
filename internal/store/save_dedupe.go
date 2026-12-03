package store

// Saving without duplicates (M9). Two behaviours, both off with
// QBIT_JAY_SAVE_DEDUPE=off (the store's zero value), in which case a save is
// byte-for-byte what upstream Engram does. They apply only to a save that asks
// for them (AddObservationParams.Dedupe: MCP mem_save, whose response tells
// the agent); the CLI, the HTTP API, imports and sync save as upstream does:
//
//  1. A save with no matching topic_key is merged into a recent memory of the
//     same project, scope, org and type only when no text is lost: its words
//     are the memory's words (same_content), are all inside them (contained),
//     contain all of them (extends), or repeat all of its numbers and add new
//     ones with most words shared (revises, the way "now 14, it was 6" is
//     written). The text that stays is the longer or the newer one, and the
//     replaced text and any other title go to the memory's history. Anything
//     less certain is not merged: the response marks likely duplicates among
//     the candidates and the agent decides.
//  2. A save whose topic_key matches updates that memory in place, as always,
//     and the result says when the new text is mostly different words from the
//     text it replaced (or its title and part of its text changed), so the
//     agent can tell an update from another memory. The replaced text is in the
//     history (upstream already captures it).

import (
	"database/sql"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// SaveDedupeMode selects the duplicate handling of a save.
type SaveDedupeMode string

const (
	// SaveDedupeOff (the zero value) is today's behaviour. The library default
	// is off so a store opened in a test behaves as before; qbit-jay's commands
	// select auto (the default) or off through QBIT_JAY_SAVE_DEDUPE.
	SaveDedupeOff SaveDedupeMode = ""
	// SaveDedupeAuto merges provable repeats and reports topic changes.
	SaveDedupeAuto SaveDedupeMode = "auto"
)

// ParseSaveDedupeMode maps the value of QBIT_JAY_SAVE_DEDUPE: "off" (any case,
// also 0, false, no) selects today's behaviour; "", "auto" and anything else
// select auto.
func ParseSaveDedupeMode(v string) SaveDedupeMode {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "off", "0", "false", "no":
		return SaveDedupeOff
	}
	return SaveDedupeAuto
}

// Kinds of merge a save can make.
const (
	// SaveMergeSameContent: the text is the one of an existing memory (the
	// title differs, or the dedupe window passed).
	SaveMergeSameContent = "same_content"
	// SaveMergeContained: the text is a part of an existing memory's text.
	SaveMergeContained = "contained"
	// SaveMergeExtends: the text contains the existing memory's text and adds
	// to it; the memory now holds the longer text.
	SaveMergeExtends = "extends"
	// SaveMergeRevises: the text is the existing memory's text with new
	// numbers in place of old ones and the old ones repeated in it ("it was
	// 6 workers"); the memory now holds the new text and the replaced text is
	// in its history, as after a topic_key update.
	SaveMergeRevises = "revises"
)

// SaveMerge says that a save did not create a memory but joined an existing one.
type SaveMerge struct {
	Kind string `json:"kind"`
	ID   int64  `json:"id"`
}

// TopicChange says that a save with an existing topic_key replaced a text with
// one that shares few words with it. The replaced text is the memory's version
// PreviousVersion.
type TopicChange struct {
	PreviousVersion int     `json:"previous_version"`
	Overlap         float64 `json:"overlap"`
}

const (
	// topicChangeOverlap: a topic_key update whose words overlap the replaced
	// text by less than this is reported. Overlap is the share of the shorter
	// text's words found in the other: a real update, an edit or a note keeps
	// most of them, another memory or a rewrite does not.
	topicChangeOverlap = 0.6
	// topicChangeTitleOverlap and topicChangeTitleCeiling: a memory that keeps
	// its topic keeps its title, so a title that shares less than this with the
	// replaced one, together with a text that changed by more than a tenth of
	// its words, is reported as well.
	topicChangeTitleOverlap = 0.6
	topicChangeTitleCeiling = 0.9
	// mergeMinChars: shorter texts say too little to call a repeat.
	mergeMinChars = 40
	// mergeMinRatio: the shorter text must be at least this share of the longer
	// one; a fragment of a long memory is a note of its own.
	mergeMinRatio = 0.6
	// mergeScanRows and mergeScanSpan bound the lookup: the most recent
	// memories of the project and scope, among the latest inserted rows.
	mergeScanRows = 30
	mergeScanSpan = 150
	// reviseMinOverlap: a text that repeats the old numbers and adds new ones is
	// a revision only when it also shares this much of its words with the old.
	reviseMinOverlap = 0.7
	// reviseMinDigits: a number is a token of at least this many digits.
	reviseMinDigits = 2
)

// numberSet is the numbers (tokens of reviseMinDigits digits or more) of a
// normalized text.
func numberSet(norm string) map[string]struct{} {
	out := map[string]struct{}{}
	for _, w := range strings.Fields(norm) {
		if len(w) >= reviseMinDigits && strings.Trim(w, "0123456789") == "" {
			out[w] = struct{}{}
		}
	}
	return out
}

// revisesNumbers reports whether the new text, whose numbers are nn, carries
// over every number of the old one and adds at least one: the way a value
// change is written ("now 14, it was 6").
func revisesNumbers(oldNorm string, nn map[string]struct{}) bool {
	if len(nn) < 2 {
		return false
	}
	on := numberSet(oldNorm)
	if len(on) == 0 || len(nn) <= len(on) {
		return false
	}
	for w := range on {
		if _, ok := nn[w]; !ok {
			return false
		}
	}
	return true
}

// SaveDedupeEnabled reports whether this store merges repeats and reports topic
// changes (QBIT_JAY_SAVE_DEDUPE is not off).
func (s *Store) SaveDedupeEnabled() bool { return s.cfg.SaveDedupe == SaveDedupeAuto }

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

// normalizeForMerge reduces a text to its words, lower-cased and separated by
// single spaces, with a space at both ends so that a word-aligned containment
// test is a plain substring test. Punctuation and markdown do not count; a
// number does.
func normalizeForMerge(s string) string {
	var b strings.Builder
	b.WriteByte(' ')
	space := true
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			b.WriteRune(unicode.ToLower(r))
			space = false
			continue
		}
		if !space {
			b.WriteByte(' ')
			space = true
		}
	}
	if space {
		return b.String()
	}
	b.WriteByte(' ')
	return b.String()
}

// versionSuffix matches a trailing version marker of a topic_key: -v2, _v3, .v4.
var versionSuffix = regexp.MustCompile(`[-_.]v\d+$`)

// sameTopicFamily reports whether two non-empty topic_keys name one topic: they
// are equal, or equal once a trailing version marker is removed (agents write
// "decision/auth-limit" and later "decision/auth-limit-v2").
func sameTopicFamily(a, b string) bool {
	return a == b || versionSuffix.ReplaceAllString(a, "") == versionSuffix.ReplaceAllString(b, "")
}

type mergeTarget struct {
	id    int64
	kind  string
	title string
	score float64 // longer = better; same_content wins outright
}

// findMergeTargetTx looks for a recent memory of the same project, scope, org
// and type whose text is the save's text, contains it or is contained in it.
// It returns nil when there is none. Nothing is written.
func (s *Store) findMergeTargetTx(tx *sql.Tx, project, scope, org, typ, topicKey, content string) (*mergeTarget, error) {
	norm := normalizeForMerge(content)
	if len(norm) < mergeMinChars {
		return nil, nil
	}
	n := utf8.RuneCountInString(content)
	newNumbers := numberSet(norm)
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
		var title, old, key string
		if err := rows.Scan(&id, &title, &old, &key); err != nil {
			return nil, err
		}
		if key != "" && topicKey != "" && !sameTopicFamily(key, topicKey) {
			continue // two explicit topics are two memories, whatever they say
		}
		// a text over the ordinary limit (a document topic) replaces nothing in a
		// memory that is not that topic; it may still be found contained or equal
		overflow := key == "" && topicKey != "" && s.cfg.MaxObservationLength > 0 && len(content) > s.cfg.MaxObservationLength
		on := normalizeForMerge(old)
		var kind string
		var ratio float64
		switch {
		case on == norm:
			kind, ratio = SaveMergeSameContent, 2
		case !overflow && len(on) >= mergeMinChars && strings.Contains(norm, on) && float64(len(on)) >= mergeMinRatio*float64(len(norm)):
			kind, ratio = SaveMergeExtends, float64(len(on))/float64(len(norm))
		case strings.Contains(on, norm) && float64(len(norm)) >= mergeMinRatio*float64(len(on)):
			kind, ratio = SaveMergeContained, float64(len(norm))/float64(len(on))
		case !overflow && revisesNumbers(on, newNumbers) && ContentOverlap(old, content) >= reviseMinOverlap:
			kind, ratio = SaveMergeRevises, 0.5
		default:
			continue
		}
		if best == nil || ratio > best.score {
			best = &mergeTarget{id: id, kind: kind, title: title, score: ratio}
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

// topicChangeTx reports a topic_key update that replaced a text with an
// unrelated one. It runs after the replaced version was captured, so the
// version number it reports is that capture's.
func (s *Store) topicChangeTx(tx *sql.Tx, prev *Observation, title, content string, dedupe bool) (*TopicChange, error) {
	if !dedupe {
		return nil, nil
	}
	overlap := ContentOverlap(prev.Content, content)
	if overlap >= topicChangeOverlap && !(ContentOverlap(prev.Title, title) < topicChangeTitleOverlap && overlap < topicChangeTitleCeiling) {
		return nil, nil
	}
	var version int
	if err := tx.QueryRow(`SELECT COALESCE(MAX(version), 0) FROM observation_versions WHERE observation_id = ?`, prev.ID).Scan(&version); err != nil {
		return nil, err
	}
	return &TopicChange{PreviousVersion: version, Overlap: overlap}, nil
}

// applyMergeTx joins the save to its target and returns the memory's state for
// the sync mutation.
func (s *Store) applyMergeTx(tx *sql.Tx, t *mergeTarget, title, content, normHash string) (*Observation, error) {
	switch t.kind {
	case SaveMergeExtends, SaveMergeRevises:
		prev, err := s.getObservationTx(tx, t.id)
		if err != nil {
			return nil, err
		}
		if err := s.captureObservationVersionTx(tx, prev); err != nil {
			return nil, err
		}
		if _, err := s.execHook(tx,
			`UPDATE observations
			 SET title = ?, content = ?, normalized_hash = ?,
			     revision_count = revision_count + 1,
			     last_seen_at = datetime('now'), updated_at = ?
			 WHERE id = ?`,
			title, content, normHash, Now(), t.id,
		); err != nil {
			return nil, err
		}
	default:
		if title != t.title {
			// the title this save came with is part of what was said
			if err := s.captureObservationVersionTx(tx, &Observation{ID: t.id, Title: title, Content: content}); err != nil {
				return nil, err
			}
		}
		if _, err := s.execHook(tx,
			`UPDATE observations
			 SET duplicate_count = duplicate_count + 1,
			     last_seen_at = datetime('now'), updated_at = ?
			 WHERE id = ?`,
			Now(), t.id,
		); err != nil {
			return nil, err
		}
	}
	return s.getObservationTx(tx, t.id)
}
