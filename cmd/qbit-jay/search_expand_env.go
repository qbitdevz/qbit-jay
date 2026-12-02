package main

import (
	"github.com/qbitdevz/qbit-jay/internal/qbit/env"
	"github.com/qbitdevz/qbit-jay/internal/store"
)

// applySearchExpandEnv applies QBIT_JAY_SEARCH_EXPAND (ENGRAM_SEARCH_EXPAND as
// the upstream-name fallback): "auto" (the default, also for an empty or
// unknown value) lets search append query-expansion results, marked as
// expanded or approximate, after the results of the query as written; "off"
// turns that off for every command. The store's own zero value is off.
func applySearchExpandEnv(cfg store.Config) store.Config {
	cfg.SearchExpand = store.ParseSearchExpandMode(env.Get("SEARCH_EXPAND"))
	return cfg
}
