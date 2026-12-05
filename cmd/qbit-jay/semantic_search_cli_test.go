package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qbitdevz/qbit-jay/internal/store"
)

// M4 S6 and S9 on the CLI: `qbit-jay search`, and the whole chain from the
// environment variable to the printed marker.

func TestCmdSearchSemanticOffAndAuto(t *testing.T) {
	cfg := testConfig(t)
	model := filepath.Join(t.TempDir(), "model")
	id := fakeModel(t, model).ModelID()
	cfg.SemanticDir = model

	// Seed with the feature off, then let a server-mode store embed.
	seed, err := store.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := seed.CreateSession("s-cli", "alpha", "/tmp/alpha"); err != nil {
		t.Fatal(err)
	}
	for _, p := range [][2]string{{"Invalidar entradas", "invalidar entradas viejas"}, {"Cache invalidation", "invalidation of the shared store after release"}, {"Retry backoff", "reintento con espera"}} {
		if _, err := seed.AddObservation(store.AddObservationParams{SessionID: "s-cli", Type: "decision", Title: p[0], Content: p[1], Project: "alpha", Scope: "project"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := seed.Close(); err != nil {
		t.Fatal(err)
	}
	search := func(c store.Config) string {
		withArgs(t, "engram", "search", "invalidar", "--project", "alpha", "--limit", "10")
		out, stderr := captureOutput(t, func() { cmdSearch(c) })
		if strings.Contains(stderr, "panic") {
			t.Fatalf("stderr: %s", stderr)
		}
		// The creation time differs by nothing here: the rows are the same.
		return out
	}
	off := search(cfg)
	if strings.Contains(off, "semantic") || !strings.Contains(off, "Found 1 memories") {
		t.Fatalf("off output:\n%s", off)
	}

	// Env chain: QBIT_JAY_SEMANTIC unset or off gives the same bytes.
	for _, v := range []string{"", "off", "nonsense"} {
		t.Setenv("QBIT_JAY_SEMANTIC", v)
		c := applySemanticEnv(cfg, "search")
		c.SemanticDir = model
		if got := search(c); got != off {
			t.Fatalf("QBIT_JAY_SEMANTIC=%q changed the output:\n%s\nvs\n%s", v, got, off)
		}
	}

	bgCfg := cfg
	bgCfg.Semantic, bgCfg.SemanticBackground = store.SemanticAuto, true
	bg, err := store.New(bgCfg)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		fresh, live, _ := bg.SemanticCounts(context.Background(), id)
		if fresh == live && live == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("not embedded")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := bg.Close(); err != nil {
		t.Fatal(err)
	}

	t.Setenv("QBIT_JAY_SEMANTIC", "auto")
	c := applySemanticEnv(cfg, "search")
	c.SemanticDir = model
	c.SemanticMinCosine = -1 // the fake model's vectors are arbitrary: no relevance floor
	on := search(c)
	for _, want := range []string{"Found 3 memories", "Invalidar entradas", "Cache invalidation", "| match: semantic"} {
		if !strings.Contains(on, want) {
			t.Fatalf("auto output lacks %q:\n%s", want, on)
		}
	}
	// The product's result is first and unmarked.
	first := on[strings.Index(on, "[1]"):strings.Index(on, "[2]")]
	if !strings.Contains(first, "Invalidar entradas") || strings.Contains(first, "match:") {
		t.Fatalf("first result:\n%s", first)
	}
	// A command that is not a search ignores the variable.
	if c := applySemanticEnv(cfg, "save"); c.Semantic != store.SemanticOff {
		t.Fatal("save must stay off")
	}
}
