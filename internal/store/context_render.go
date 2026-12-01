package store

import (
	"fmt"
	"strings"

	"github.com/qbitdevz/qbit-jay/internal/timeutil"
)

// sessionBullet renders one "### Recent Sessions" bullet.
func sessionBullet(sess SessionSummary) string {
	summary := ""
	if sess.Summary != nil {
		summary = fmt.Sprintf(": %s", truncate(*sess.Summary, 200))
	}
	return fmt.Sprintf("- **%s** (%s)%s [%d observations]\n",
		sess.Project, timeutil.FormatLocal(sess.StartedAt), summary, sess.ObservationCount)
}

// dropEmptySessions removes sessions with no observations and no summary (H13)
// and returns how many rendered bytes that frees, including the section header
// when nothing is left.
func dropEmptySessions(sessions []SessionSummary) ([]SessionSummary, int) {
	kept := sessions[:0:0]
	freed := 0
	for _, sess := range sessions {
		if sess.ObservationCount == 0 && (sess.Summary == nil || strings.TrimSpace(*sess.Summary) == "") {
			freed += len(sessionBullet(sess))
			continue
		}
		kept = append(kept, sess)
	}
	if len(kept) == 0 && freed > 0 {
		freed += len("### Recent Sessions\n") + len("\n")
	}
	return kept, freed
}

// contextKeepOffset is how much of the pre-truncation text survives the byte
// budget (0 = none).
func contextKeepOffset(text string, maxBytes int) int {
	keep := len(text)
	if maxBytes > 0 && len(text) > maxBytes {
		if maxBytes < len(contextTruncationMarker) {
			keep = len(truncateUTF8Prefix(text, maxBytes))
		} else {
			keep = len(truncateUTF8Prefix(text, maxBytes-len(contextTruncationMarker)))
		}
	}
	return keep
}

// presentBulletBytes sums the observation bullets that end within keep.
func presentBulletBytes(starts, ends []int, keep int) int {
	total := 0
	for i := range ends {
		if i < len(starts) && ends[i] <= keep {
			total += ends[i] - starts[i]
		}
	}
	return total
}

// rankedReportItems lists the ranked observations that are present in the
// final text. bulletEnds[i] is the offset in text where bullet i ends; text is
// the pre-truncation context and maxBytes the budget applied to it (0 = none).
func rankedReportItems(ranked []RankedObservation, bulletEnds []int, text string, maxBytes int) []ContextItem {
	keep := contextKeepOffset(text, maxBytes)
	var items []ContextItem
	hasReason := false
	for i, r := range ranked {
		if i >= len(bulletEnds) || bulletEnds[i] > keep {
			break
		}
		if r.Reason != "" {
			hasReason = true
		}
		items = append(items, ContextItem{ID: r.ID, SyncID: r.SyncID, Type: r.Type, Title: r.Title, Reason: r.Reason})
	}
	if !hasReason {
		return nil
	}
	return items
}
