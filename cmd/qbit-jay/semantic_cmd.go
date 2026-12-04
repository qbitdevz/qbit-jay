package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"

	"github.com/qbitdevz/qbit-jay/internal/qbit/env"
	"github.com/qbitdevz/qbit-jay/internal/qbit/semantic"
	"github.com/qbitdevz/qbit-jay/internal/store"
)

const semanticUsage = "usage: qbit-jay semantic install [--force] | qbit-jay semantic status [--verify]"

// cmdSemantic implements `qbit-jay semantic install|status` (M4 S7): the only
// command that downloads the embedding model, and the one that shows whether
// it is installed. Searching and saving never touch the network.
func cmdSemantic(cfg store.Config) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := runSemantic(ctx, cfg, os.Args[2:], os.Stdout, os.Stderr, nil, semantic.PinnedManifest()); err != nil {
		fatal(err)
	}
}

// runSemantic is cmdSemantic with its inputs explicit, for tests: the manifest
// to install and the HTTP client (nil: the default).
func runSemantic(ctx context.Context, cfg store.Config, args []string, stdout, stderr io.Writer, client *http.Client, m semantic.Manifest) error {
	if len(args) == 0 {
		return errors.New(semanticUsage)
	}
	dir := semantic.ModelDir(cfg.DataDir)
	switch args[0] {
	case "install":
		force := false
		for _, a := range args[1:] {
			if a != "--force" {
				return fmt.Errorf("unknown flag for semantic install: %s\n%s", a, semanticUsage)
			}
			force = true
		}
		rec, did, err := semantic.Install(ctx, dir, m, semantic.InstallOptions{Client: client, Progress: stdout, Force: force})
		if err != nil {
			return fmt.Errorf("semantic install: %w", err)
		}
		if !did {
			_, _ = fmt.Fprintf(stdout, "Model already installed: %s (use --force to download and verify it again)\n", rec.ModelID())
		} else {
			_, _ = fmt.Fprintf(stdout, "Model installed: %s in %s\n", rec.ModelID(), dir)
		}
		_, _ = fmt.Fprintln(stdout, "Turn it on with QBIT_JAY_SEMANTIC=auto (in the environment of `qbit-jay mcp`, `serve` or `run`); `qbit-jay semantic status` shows the state.")
		return nil
	case "status":
		verify := false
		for _, a := range args[1:] {
			if a != "--verify" {
				return fmt.Errorf("unknown argument for semantic status: %s\n%s", a, semanticUsage)
			}
			verify = true
		}
		return semanticStatus(cfg, dir, verify, stdout)
	}
	return fmt.Errorf("unknown semantic command %q\n%s", args[0], semanticUsage)
}

// semanticStatus prints the state of the opt-in semantic search: the mode the
// environment selects and the installed model. It returns an error when the
// installed files do not match their record, after printing the problem.
func semanticStatus(cfg store.Config, dir string, verify bool, out io.Writer) error {
	mode := "off"
	if store.ParseSemanticMode(env.Get("SEMANTIC")) == store.SemanticAuto {
		mode = "auto"
	}
	_, _ = fmt.Fprintf(out, "qbit-jay semantic search\n")
	if mode == "off" {
		_, _ = fmt.Fprintf(out, "  mode: off (set QBIT_JAY_SEMANTIC=auto to use it)\n")
	} else {
		_, _ = fmt.Fprintf(out, "  mode: auto\n")
	}
	_, _ = fmt.Fprintf(out, "  directory: %s\n", dir)
	st := semantic.CheckStatus(dir, verify)
	switch {
	case !st.Installed && st.Problem == "":
		_, _ = fmt.Fprintf(out, "  model: %s not installed; run `qbit-jay semantic install` (a %d MB download, free, no account)\n", semantic.ModelName, semantic.PinnedManifest().TotalSize()/1_000_000)
		if mode == "auto" {
			_, _ = fmt.Fprintf(out, "  with no model installed, auto behaves exactly like off\n")
		}
		return nil
	case !st.Installed:
		_, _ = fmt.Fprintf(out, "  PROBLEM: %s\n", st.Problem)
		return errors.New("semantic model record is unreadable")
	}
	r := st.Record
	_, _ = fmt.Fprintf(out, "  model: %s\n", st.ModelID)
	_, _ = fmt.Fprintf(out, "  revision %s, license %s\n", short(r.Revision), r.License)
	_, _ = fmt.Fprintf(out, "  installed: %s\n", r.InstalledAt)
	check := "sizes match the record; --verify also hashes the files"
	if verify {
		check = "sizes and sha256 match the record"
	}
	if st.Problem != "" {
		_, _ = fmt.Fprintf(out, "  files: %d\n  PROBLEM: %s\n", len(r.Files), strings.ReplaceAll(st.Problem, "; ", "\n  PROBLEM: "))
		return errors.New("semantic model files do not match their install record (reinstall with `qbit-jay semantic install --force`)")
	}
	_, _ = fmt.Fprintf(out, "  files: %d, %s\n", len(r.Files), check)
	if fresh, live, ok := semanticCoverage(cfg, st.ModelID); ok {
		_, _ = fmt.Fprintf(out, "  embedded: %d of %d memories (mcp, serve and run embed the rest in the background)\n", fresh, live)
	}
	return nil
}

// semanticCoverage counts the memories that hold a fresh vector of the model.
// It reads only an existing database (status never creates one) and says
// nothing when it cannot.
func semanticCoverage(cfg store.Config, modelID string) (fresh, live int, ok bool) {
	if _, err := os.Stat(filepath.Join(cfg.DataDir, store.DatabaseFile)); err != nil {
		return 0, 0, false
	}
	cfg.Semantic = store.SemanticOff
	s, err := storeNew(cfg)
	if err != nil {
		return 0, 0, false
	}
	defer func() { _ = s.Close() }()
	fresh, live, err = s.SemanticCounts(context.Background(), modelID)
	return fresh, live, err == nil
}

func short(s string) string {
	if len(s) > 8 {
		return s[:8]
	}
	return s
}
