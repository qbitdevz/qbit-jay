package store

import (
	"context"
	"errors"
	"fmt"
	"log"
	"regexp"
	"strings"
	"sync"
	"time"
)

// A failing expansion tier does not fail the search (the original results are a
// complete answer), so the caller never sees it. It is logged here, bounded:
//
//   - by class, a small fixed set derived from the error, never the message,
//     so the state cannot grow and holds no query text;
//   - at most once per class per tierLogInterval, with the number of failures
//     suppressed since the last line, so a later outage of the same kind is
//     logged again and a loop of searches does not flood the log;
//   - with the error sanitized (quoted text removed, truncated).
//
// The state belongs to the Store, so stores (and tests) do not share it.

const tierLogInterval = 10 * time.Minute

// Failure classes of an expansion tier.
const (
	tierClassBusy    = "busy"       // database locked or busy
	tierClassIO      = "io"         // disk, I/O, full or read-only database
	tierClassFTS     = "fts-syntax" // the FTS5 expression was rejected
	tierClassTimeout = "timeout"    // deadline exceeded
	tierClassOther   = "other"
)

// classifyTierError maps an error to one of the fixed classes. Only the class
// leaves this function; the message is read, not kept.
func classifyTierError(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return tierClassTimeout
	}
	msg := strings.ToLower(err.Error())
	has := func(parts ...string) bool {
		for _, p := range parts {
			if strings.Contains(msg, p) {
				return true
			}
		}
		return false
	}
	switch {
	case has("timeout", "deadline"):
		return tierClassTimeout
	case has("locked", "busy"):
		return tierClassBusy
	case has("i/o", "disk", "no space", "read-only", "readonly"):
		return tierClassIO
	case has("fts5", "syntax error", "malformed match", "unterminated", "parse error"):
		return tierClassFTS
	}
	return tierClassOther
}

var quotedText = regexp.MustCompile("\"[^\"]*\"|'[^']*'|`[^`]*`")

// sanitizeTierError is the error text that may be logged: quoted segments (an
// FTS5 error quotes the offending part of the query) are replaced, whitespace
// collapsed and the result truncated to 120 runes.
func sanitizeTierError(err error) string {
	msg := quotedText.ReplaceAllString(err.Error(), "…")
	msg = strings.Join(strings.Fields(msg), " ")
	if r := []rune(msg); len(r) > 120 {
		msg = string(r[:120]) + "…"
	}
	return msg
}

type tierClassState struct {
	last       time.Time
	suppressed int
}

type tierFailureLog struct {
	mu    sync.Mutex
	now   func() time.Time // nil: time.Now; tests inject a clock
	state map[string]*tierClassState
}

// record logs err unless its class was logged less than tierLogInterval ago.
func (l *tierFailureLog) record(err error) { l.recordAs("search expansion tier", err) }

// recordAs is record for another source of search-side failures (the semantic
// worker and append), named by label: the same bounded log, one line per label
// and class per interval.
func (l *tierFailureLog) recordAs(label string, err error) {
	class := classifyTierError(err)
	if label != "search expansion tier" {
		class = label + "/" + class
	}
	l.mu.Lock()
	now := time.Now()
	if l.now != nil {
		now = l.now()
	}
	if l.state == nil {
		l.state = map[string]*tierClassState{}
	}
	st := l.state[class]
	if st == nil {
		st = &tierClassState{}
		l.state[class] = st
	} else if now.Sub(st.last) < tierLogInterval {
		st.suppressed++
		l.mu.Unlock()
		return
	}
	suppressed := st.suppressed
	st.last, st.suppressed = now, 0
	l.mu.Unlock()

	extra := ""
	if suppressed > 0 {
		extra = fmt.Sprintf("; %d similar failures suppressed since the last line", suppressed)
	}
	log.Printf("[store] %s failed (class %s%s): %s", label, class, extra, sanitizeTierError(err))
}
