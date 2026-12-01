package main

import (
	"reflect"
	"testing"

	"github.com/qbitdevz/qbit-jay/internal/store"
)

func TestApplyDocumentEnv(t *testing.T) {
	base := func() store.Config { return store.FallbackConfig(t.TempDir()) }
	clear := func(t *testing.T) {
		for _, k := range []string{"QBIT_JAY_DOCUMENT_MAX_LENGTH", "ENGRAM_DOCUMENT_MAX_LENGTH", "QBIT_JAY_DOCUMENT_TOPIC_PATTERNS", "ENGRAM_DOCUMENT_TOPIC_PATTERNS"} {
			t.Setenv(k, "")
		}
	}

	t.Run("defaults", func(t *testing.T) {
		clear(t)
		cfg := applyDocumentEnv(base())
		if cfg.DocumentMaxLength != 1_000_000 || !reflect.DeepEqual(cfg.DocumentTopicPatterns, []string{"odd/*/tasks"}) {
			t.Fatalf("defaults changed: %d %v", cfg.DocumentMaxLength, cfg.DocumentTopicPatterns)
		}
	})
	t.Run("qbit-jay names", func(t *testing.T) {
		clear(t)
		t.Setenv("QBIT_JAY_DOCUMENT_MAX_LENGTH", "250000")
		t.Setenv("QBIT_JAY_DOCUMENT_TOPIC_PATTERNS", "odd/*/tasks, notes/*,")
		cfg := applyDocumentEnv(base())
		if cfg.DocumentMaxLength != 250_000 || !reflect.DeepEqual(cfg.DocumentTopicPatterns, []string{"odd/*/tasks", "notes/*"}) {
			t.Fatalf("got %d %v", cfg.DocumentMaxLength, cfg.DocumentTopicPatterns)
		}
	})
	t.Run("ENGRAM fallback", func(t *testing.T) {
		clear(t)
		t.Setenv("ENGRAM_DOCUMENT_MAX_LENGTH", "300000")
		t.Setenv("ENGRAM_DOCUMENT_TOPIC_PATTERNS", "docs/*")
		cfg := applyDocumentEnv(base())
		if cfg.DocumentMaxLength != 300_000 || !reflect.DeepEqual(cfg.DocumentTopicPatterns, []string{"docs/*"}) {
			t.Fatalf("got %d %v", cfg.DocumentMaxLength, cfg.DocumentTopicPatterns)
		}
	})
	t.Run("QBIT_JAY wins over ENGRAM", func(t *testing.T) {
		clear(t)
		t.Setenv("ENGRAM_DOCUMENT_MAX_LENGTH", "300000")
		t.Setenv("QBIT_JAY_DOCUMENT_MAX_LENGTH", "400000")
		t.Setenv("ENGRAM_DOCUMENT_TOPIC_PATTERNS", "a/*")
		t.Setenv("QBIT_JAY_DOCUMENT_TOPIC_PATTERNS", "b/*")
		cfg := applyDocumentEnv(base())
		if cfg.DocumentMaxLength != 400_000 || !reflect.DeepEqual(cfg.DocumentTopicPatterns, []string{"b/*"}) {
			t.Fatalf("got %d %v", cfg.DocumentMaxLength, cfg.DocumentTopicPatterns)
		}
	})
	t.Run("invalid values keep defaults", func(t *testing.T) {
		for _, bad := range []string{"abc", "-5", "0", "1.5"} {
			clear(t)
			t.Setenv("QBIT_JAY_DOCUMENT_MAX_LENGTH", bad)
			t.Setenv("QBIT_JAY_DOCUMENT_TOPIC_PATTERNS", " , ")
			cfg := applyDocumentEnv(base())
			if cfg.DocumentMaxLength != 1_000_000 || !reflect.DeepEqual(cfg.DocumentTopicPatterns, []string{"odd/*/tasks"}) {
				t.Fatalf("%q: got %d %v", bad, cfg.DocumentMaxLength, cfg.DocumentTopicPatterns)
			}
		}
	})
}
