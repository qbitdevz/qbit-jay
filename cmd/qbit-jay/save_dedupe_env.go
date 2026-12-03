package main

import (
	"github.com/qbitdevz/qbit-jay/internal/qbit/env"
	"github.com/qbitdevz/qbit-jay/internal/store"
)

// applySaveDedupeEnv applies QBIT_JAY_SAVE_DEDUPE (ENGRAM_SAVE_DEDUPE as the
// upstream-name fallback): "auto" opts in to merging a save into a memory that
// already holds its text and marking likely duplicates among the candidates;
// anything else, and the default, saves exactly as upstream Engram does (L7).
func applySaveDedupeEnv(cfg store.Config) store.Config {
	cfg.SaveDedupe = store.ParseSaveDedupeMode(env.Get("SAVE_DEDUPE"))
	return cfg
}
