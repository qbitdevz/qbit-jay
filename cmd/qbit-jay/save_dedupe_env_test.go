package main

import (
	"testing"

	"github.com/qbitdevz/qbit-jay/internal/store"
)

func TestApplySaveDedupeEnv(t *testing.T) {
	for _, c := range []struct {
		name, newName, legacy string
		want                  store.SaveDedupeMode
	}{
		{"default is off", "", "", store.SaveDedupeOff},
		{"auto is opt-in", "auto", "", store.SaveDedupeAuto},
		{"off", "off", "", store.SaveDedupeOff},
		{"unknown value selects the default", "sometimes", "", store.SaveDedupeOff},
		{"ENGRAM fallback auto", "", "auto", store.SaveDedupeAuto},
		{"ENGRAM fallback off", "", "off", store.SaveDedupeOff},
		{"QBIT_JAY wins over ENGRAM", "auto", "off", store.SaveDedupeAuto},
		{"QBIT_JAY off wins over ENGRAM auto", "off", "auto", store.SaveDedupeOff},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("QBIT_JAY_SAVE_DEDUPE", c.newName)
			t.Setenv("ENGRAM_SAVE_DEDUPE", c.legacy)
			if got := applySaveDedupeEnv(store.FallbackConfig(t.TempDir())).SaveDedupe; got != c.want {
				t.Fatalf("SaveDedupe = %q, want %q", got, c.want)
			}
		})
	}
}
