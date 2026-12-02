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
			if got := applyFTSCompactEnv(base()).FTSCompact; got != c.want {
				t.Fatalf("FTSCompact = %q, want %q", got, c.want)
			}
		})
	}
}
