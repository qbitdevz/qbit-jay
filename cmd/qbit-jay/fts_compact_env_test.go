package main

import (
	"testing"

	"github.com/qbitdevz/qbit-jay/internal/store"
)

func TestApplyFTSCompactEnv(t *testing.T) {
	base := func() store.Config { return store.FallbackConfig(t.TempDir()) }
	set := func(t *testing.T, newName, legacy string) {
		t.Setenv("QBIT_JAY_FTS_COMPACT", newName)
		t.Setenv("ENGRAM_FTS_COMPACT", legacy)
	}
	for _, c := range []struct {
		name, newName, legacy string
		want                  store.FTSCompactMode
	}{
		{"default is auto", "", "", store.FTSCompactAuto},
		{"auto", "auto", "", store.FTSCompactAuto},
		{"off", "off", "", store.FTSCompactOff},
		{"unknown value selects the default", "sometimes", "", store.FTSCompactAuto},
		{"ENGRAM fallback off", "", "off", store.FTSCompactOff},
		{"QBIT_JAY wins over ENGRAM", "auto", "off", store.FTSCompactAuto},
		{"QBIT_JAY off wins over ENGRAM auto", "off", "auto", store.FTSCompactOff},
	} {
		t.Run(c.name, func(t *testing.T) {
			set(t, c.newName, c.legacy)
			if got := applyFTSCompactEnv(base(), "mcp").FTSCompact; got != c.want {
				t.Fatalf("FTSCompact = %q, want %q", got, c.want)
			}
		})
	}
}

// Only the long-running servers compact; every other command keeps it off,
// whatever the environment says. This pins the command list.
func TestFTSCompactOnlyForLongRunningServers(t *testing.T) {
	t.Setenv("QBIT_JAY_FTS_COMPACT", "auto")
	t.Setenv("ENGRAM_FTS_COMPACT", "")
	want := map[string]bool{"mcp": true, "serve": true, "run": true}
	commands := []string{
		"mcp", "serve", "run", "tui", "search", "save", "delete", "timeline", "conflicts", "doctor", "context", "stats",
		"telemetry", "export", "import", "sync", "cloud", "obsidian-export", "projects", "setup", "protocol-mode",
		"ps", "stop", "logs", "restart", "version", "help", "init", "hook", "instance-id", "unknown", "",
	}
	for _, cmd := range commands {
		got := applyFTSCompactEnv(store.FallbackConfig(t.TempDir()), cmd).FTSCompact
		if want[cmd] && got != store.FTSCompactAuto {
			t.Errorf("%q: compaction %q, want auto", cmd, got)
		}
		if !want[cmd] && got != store.FTSCompactOff {
			t.Errorf("%q: compaction %q, want off", cmd, got)
		}
	}
	if len(ftsCompactCommands) != len(want) {
		t.Errorf("ftsCompactCommands = %v, want exactly %v", ftsCompactCommands, want)
	}
	// "off" wins for the servers too.
	t.Setenv("QBIT_JAY_FTS_COMPACT", "off")
	for cmd := range want {
		if got := applyFTSCompactEnv(store.FallbackConfig(t.TempDir()), cmd).FTSCompact; got != store.FTSCompactOff {
			t.Errorf("%q with off: %q", cmd, got)
		}
	}
}
