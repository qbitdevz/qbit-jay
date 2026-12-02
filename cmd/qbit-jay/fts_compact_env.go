package main

import (
	"github.com/qbitdevz/qbit-jay/internal/qbit/env"
	"github.com/qbitdevz/qbit-jay/internal/store"
)

// ftsCompactCommands are the commands that compact the FTS5 index in the
// background: the long-running servers. `run` is `serve` in the foreground (and
// starts the same server detached), so it counts with them.
//
// Not the TUI: it is interactive and short-lived, mostly reads, and a
// background merge competing with the person at the keyboard buys it nothing;
// the next `mcp` or `serve` against the same database does the work. Not the
// one-shot commands (`search`, `save`, `context`, `import`, `sync`, `doctor`,
// ...), which exit before a compaction would finish and must never start
// background work.
var ftsCompactCommands = map[string]bool{"mcp": true, "serve": true, "run": true}

// applyFTSCompactEnv applies QBIT_JAY_FTS_COMPACT (ENGRAM_FTS_COMPACT as the
// upstream-name fallback) for the given command: "auto" (the default, also for
// an empty or unknown value) lets the store merge its FTS5 segments in the
// background, but only for the commands in ftsCompactCommands; every other
// command keeps compaction off, and "off" turns it off everywhere. The store's
// own zero value is off.
func applyFTSCompactEnv(cfg store.Config, command string) store.Config {
	cfg.FTSCompact = store.FTSCompactOff
	if ftsCompactCommands[command] {
		cfg.FTSCompact = store.ParseFTSCompactMode(env.Get("FTS_COMPACT"))
	}
	return cfg
}
