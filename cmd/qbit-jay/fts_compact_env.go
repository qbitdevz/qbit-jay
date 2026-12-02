package main

import (
	"github.com/qbitdevz/qbit-jay/internal/qbit/env"
	"github.com/qbitdevz/qbit-jay/internal/store"
)

// applyFTSCompactEnv applies QBIT_JAY_FTS_COMPACT (ENGRAM_FTS_COMPACT as the
// upstream-name fallback): "auto" (the default, also for an empty or unknown
// value) lets the store merge its FTS5 segments in the background; "off" never
// does. The store's own zero value is off, so only the commands that read the
// environment here compact.
func applyFTSCompactEnv(cfg store.Config) store.Config {
	cfg.FTSCompact = store.ParseFTSCompactMode(env.Get("FTS_COMPACT"))
	return cfg
}
