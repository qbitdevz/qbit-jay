package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	"github.com/qbitdevz/qbit-jay/internal/qbit/env"
	"github.com/qbitdevz/qbit-jay/internal/store"
)

// saveDedupeWarnOut receives the one-time warning about an unrecognized value.
var saveDedupeWarnOut io.Writer = os.Stderr

var saveDedupeWarnOnce sync.Once

// applySaveDedupeEnv applies QBIT_JAY_SAVE_DEDUPE (ENGRAM_SAVE_DEDUPE as the
// upstream-name fallback):
//
//   - unset or empty: "candidates" (M9 T4). MCP mem_save also lists, among its
//     candidates, the memory the save probably repeats when it says the same
//     thing under another title, in other words or in the other language, and
//     marks it likely_duplicate. Additive fields; nothing is merged, no stored
//     memory is written differently.
//   - "auto" (also "on", "true", "1", "yes"): the candidates, and merging a
//     save into a memory that already says exactly the same (L7, opt-in).
//   - "off" (also "false", "0", "no"): mem_save answers and stores exactly as
//     upstream Engram does.
//
// Any other value is off too and says so once on stderr, so a typo is not
// mistaken for an opt-in that silently did nothing.
func applySaveDedupeEnv(cfg store.Config) store.Config {
	v := env.Get("SAVE_DEDUPE")
	if strings.TrimSpace(v) == "" {
		cfg.SaveDedupe = store.SaveDedupeCandidates
		return cfg
	}
	mode, known := store.ParseSaveDedupeMode(v)
	if !known {
		saveDedupeWarnOnce.Do(func() {
			_, _ = fmt.Fprintf(saveDedupeWarnOut, "warning: QBIT_JAY_SAVE_DEDUPE=%q is not recognized; save detection stays off (use candidates, auto or off)\n", v)
		})
	}
	cfg.SaveDedupe = mode
	return cfg
}
