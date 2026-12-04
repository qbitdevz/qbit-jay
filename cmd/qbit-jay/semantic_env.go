package main

import (
	"github.com/qbitdevz/qbit-jay/internal/qbit/env"
	"github.com/qbitdevz/qbit-jay/internal/qbit/semantic"
	"github.com/qbitdevz/qbit-jay/internal/store"
)

// semanticBackgroundCommands are the long-running commands that also embed new
// and existing memories in the background; semanticSearchCommands only search.
// Everything else (one-shot writers, the TUI, doctor, import, sync) stays off:
// a one-shot command exits before an embedding would finish and must never
// start background work, and the next server against the same database
// embeds what it left.
var (
	semanticBackgroundCommands = map[string]bool{"mcp": true, "serve": true, "run": true}
	semanticSearchCommands     = map[string]bool{"search": true}
)

// applySemanticEnv applies QBIT_JAY_SEMANTIC (ENGRAM_SEMANTIC as the
// upstream-name fallback) for the given command: "auto" turns the opt-in
// semantic search on for the commands above; anything else, including an
// unset or unknown value, leaves it off. The model is the one installed by
// `qbit-jay semantic install` in the data directory.
func applySemanticEnv(cfg store.Config, command string) store.Config {
	cfg.Semantic = store.SemanticOff
	cfg.SemanticBackground = false
	if !semanticBackgroundCommands[command] && !semanticSearchCommands[command] {
		return cfg
	}
	if store.ParseSemanticMode(env.Get("SEMANTIC")) != store.SemanticAuto {
		return cfg
	}
	cfg.Semantic = store.SemanticAuto
	cfg.SemanticDir = semantic.ModelDir(cfg.DataDir)
	cfg.SemanticBackground = semanticBackgroundCommands[command]
	return cfg
}
