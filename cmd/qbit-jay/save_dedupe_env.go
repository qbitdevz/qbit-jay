package main

import (
	"fmt"
	"io"
	"os"
	"sync"

	"github.com/qbitdevz/qbit-jay/internal/qbit/env"
	"github.com/qbitdevz/qbit-jay/internal/store"
)

// saveDedupeWarnOut receives the one-time warning about an unrecognized value.
var saveDedupeWarnOut io.Writer = os.Stderr

var saveDedupeWarnOnce sync.Once

func resetSaveDedupeWarning() { saveDedupeWarnOnce = sync.Once{} }

// applySaveDedupeEnv applies QBIT_JAY_SAVE_DEDUPE (ENGRAM_SAVE_DEDUPE as the
// upstream-name fallback): "auto" (also "on", "true", "1", "yes") opts in to
// merging a save into a memory that already says the same thing and marking
// likely duplicates among the candidates; "off" (also "false", "0", "no"), an
// empty value and the default save exactly as upstream Engram does (L7). Any
// other value is off too, and says so once on stderr, so a typo is not mistaken
// for an opt-in that silently did nothing.
func applySaveDedupeEnv(cfg store.Config) store.Config {
	v := env.Get("SAVE_DEDUPE")
	mode, known := store.ParseSaveDedupeModeChecked(v)
	if !known {
		saveDedupeWarnOnce.Do(func() {
			_, _ = fmt.Fprintf(saveDedupeWarnOut, "warning: QBIT_JAY_SAVE_DEDUPE=%q is not recognized; save detection stays off (use auto to turn it on)\n", v)
		})
	}
	cfg.SaveDedupe = mode
	return cfg
}
