package main

import (
	"github.com/qbitdevz/qbit-jay/internal/qbit/env"
	"github.com/qbitdevz/qbit-jay/internal/store"
)

// applySaveDedupeEnv applies QBIT_JAY_SAVE_DEDUPE (ENGRAM_SAVE_DEDUPE as the
// upstream-name fallback): "auto" (the default, also for an empty or unknown
// value) merges a save into a memory that already holds its text and reports a
// topic_key update that replaced a text with an unrelated one; "off" saves
// exactly as upstream Engram does, for every command. The store's own zero
// value is off.
func applySaveDedupeEnv(cfg store.Config) store.Config {
	cfg.SaveDedupe = store.ParseSaveDedupeMode(env.Get("SAVE_DEDUPE"))
	return cfg
}
