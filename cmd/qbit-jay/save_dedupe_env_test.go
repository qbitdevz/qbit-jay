package main

import (
	"bytes"
	"strings"
	"sync"
	"testing"

	"github.com/qbitdevz/qbit-jay/internal/store"
)

func TestApplySaveDedupeEnv(t *testing.T) {
	for _, c := range []struct {
		name, newName, legacy string
		want                  store.SaveDedupeMode
	}{
		{"default is off (L14: the twin candidates are opt-in)", "", "", store.SaveDedupeOff},
		{"blank is the default", "  ", "", store.SaveDedupeOff},
		{"auto is opt-in", "auto", "", store.SaveDedupeAuto},
		{"off", "off", "", store.SaveDedupeOff},
		{"candidates shows twins without merging", "candidates", "", store.SaveDedupeCandidates},
		{"candidates is case and space insensitive", " Candidates ", "", store.SaveDedupeCandidates},
		{"ENGRAM fallback candidates", "", "candidates", store.SaveDedupeCandidates},
		{"QBIT_JAY off wins over ENGRAM candidates", "off", "candidates", store.SaveDedupeOff},
		{"unknown value is off, not the default", "sometimes", "", store.SaveDedupeOff},
		{"on is auto", "on", "", store.SaveDedupeAuto},
		{"true is auto", "true", "", store.SaveDedupeAuto},
		{"1 is auto", "1", "", store.SaveDedupeAuto},
		{"yes is auto", "yes", "", store.SaveDedupeAuto},
		{"ENGRAM fallback yes", "", "yes", store.SaveDedupeAuto},
		{"ENGRAM fallback auto", "", "auto", store.SaveDedupeAuto},
		{"ENGRAM fallback off", "", "off", store.SaveDedupeOff},
		{"ENGRAM fallback unknown value is off", "", "sometimes", store.SaveDedupeOff},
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

// An unrecognized value turns nothing on and says so, once per process.
func TestApplySaveDedupeEnvWarnsOnceAboutAnUnknownValue(t *testing.T) {
	var out bytes.Buffer
	old := saveDedupeWarnOut
	saveDedupeWarnOut = &out
	resetSaveDedupeWarning()
	t.Cleanup(func() { saveDedupeWarnOut = old; resetSaveDedupeWarning() })

	t.Setenv("ENGRAM_SAVE_DEDUPE", "")
	for _, v := range []string{"", "auto", "on", "off", "0", "candidates"} {
		t.Setenv("QBIT_JAY_SAVE_DEDUPE", v)
		applySaveDedupeEnv(store.FallbackConfig(t.TempDir()))
	}
	if out.Len() != 0 {
		t.Fatalf("a recognized value warned: %q", out.String())
	}
	t.Setenv("QBIT_JAY_SAVE_DEDUPE", "sometimes")
	for i := 0; i < 3; i++ {
		if got := applySaveDedupeEnv(store.FallbackConfig(t.TempDir())).SaveDedupe; got != store.SaveDedupeOff {
			t.Fatalf("unknown value selected %q", got)
		}
	}
	w := out.String()
	if strings.Count(w, "\n") != 1 || !strings.Contains(w, "sometimes") || !strings.Contains(w, "QBIT_JAY_SAVE_DEDUPE") || !strings.Contains(w, "auto") {
		t.Fatalf("warning %q: want one line naming the variable, the value and auto", w)
	}
}

func resetSaveDedupeWarning() { saveDedupeWarnOnce = sync.Once{} }
