package main

import (
	"testing"

	"github.com/qbitdevz/qbit-jay/internal/store"
)

func TestApplySemanticEnv(t *testing.T) {
	for _, c := range []struct {
		name, newName, legacy string
		want                  store.SemanticMode
	}{
		{"default is off", "", "", store.SemanticOff},
		{"auto", "auto", "", store.SemanticAuto},
		{"off", "off", "", store.SemanticOff},
		{"unknown value is off, not the default", "sometimes", "", store.SemanticOff},
		{"ENGRAM fallback auto", "", "auto", store.SemanticAuto},
		{"ENGRAM fallback off", "", "off", store.SemanticOff},
		{"QBIT_JAY wins over ENGRAM", "auto", "off", store.SemanticAuto},
		{"QBIT_JAY off wins over ENGRAM auto", "off", "auto", store.SemanticOff},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("QBIT_JAY_SEMANTIC", c.newName)
			t.Setenv("ENGRAM_SEMANTIC", c.legacy)
			cfg := store.FallbackConfig(t.TempDir())
			if got := applySemanticEnv(cfg, "mcp").Semantic; got != c.want {
				t.Fatalf("Semantic = %q, want %q", got, c.want)
			}
		})
	}
}

// Only the commands that search (or run for a long time) use the vectors; the
// long-running servers also embed in the background. Everything else, one-shot
// writers included, stays off so that no command starts work it will not finish.
func TestApplySemanticEnvCommands(t *testing.T) {
	t.Setenv("QBIT_JAY_SEMANTIC", "auto")
	for _, c := range []struct {
		command    string
		mode       store.SemanticMode
		background bool
	}{
		{"mcp", store.SemanticAuto, true},
		{"serve", store.SemanticAuto, true},
		{"run", store.SemanticAuto, true},
		{"search", store.SemanticAuto, false},
		{"save", store.SemanticOff, false},
		{"context", store.SemanticOff, false},
		{"tui", store.SemanticOff, false},
		{"doctor", store.SemanticOff, false},
		{"import", store.SemanticOff, false},
	} {
		cfg := applySemanticEnv(store.FallbackConfig(t.TempDir()), c.command)
		if cfg.Semantic != c.mode || cfg.SemanticBackground != c.background {
			t.Errorf("%s: mode %q background %v, want %q %v", c.command, cfg.Semantic, cfg.SemanticBackground, c.mode, c.background)
		}
	}
}
