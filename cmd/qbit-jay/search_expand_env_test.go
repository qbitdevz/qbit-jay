package main

import (
	"testing"

	"github.com/qbitdevz/qbit-jay/internal/store"
)

func TestApplySearchExpandEnv(t *testing.T) {
	for _, c := range []struct {
		name, newName, legacy string
		want                  store.SearchExpandMode
	}{
		{"default is auto", "", "", store.SearchExpandAuto},
		{"auto", "auto", "", store.SearchExpandAuto},
		{"off", "off", "", store.SearchExpandOff},
		{"unknown value selects the default", "sometimes", "", store.SearchExpandAuto},
		{"ENGRAM fallback off", "", "off", store.SearchExpandOff},
		{"ENGRAM fallback auto", "", "auto", store.SearchExpandAuto},
		{"QBIT_JAY wins over ENGRAM", "auto", "off", store.SearchExpandAuto},
		{"QBIT_JAY off wins over ENGRAM auto", "off", "auto", store.SearchExpandOff},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("QBIT_JAY_SEARCH_EXPAND", c.newName)
			t.Setenv("ENGRAM_SEARCH_EXPAND", c.legacy)
			if got := applySearchExpandEnv(store.FallbackConfig(t.TempDir())).SearchExpand; got != c.want {
				t.Fatalf("SearchExpand = %q, want %q", got, c.want)
			}
		})
	}
}
