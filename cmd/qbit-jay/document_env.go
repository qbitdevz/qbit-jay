package main

import (
	"log"
	"strconv"
	"strings"

	"github.com/qbitdevz/qbit-jay/internal/qbit/env"
	"github.com/qbitdevz/qbit-jay/internal/store"
)

// applyDocumentEnv applies QBIT_JAY_DOCUMENT_MAX_LENGTH (bytes) and
// QBIT_JAY_DOCUMENT_TOPIC_PATTERNS (comma-separated path.Match globs on the
// topic_key), with the ENGRAM_* names as fallback. Blank values keep the
// defaults; an invalid value is reported and ignored so a typo cannot silently
// widen or disable the limit.
func applyDocumentEnv(cfg store.Config) store.Config {
	if raw := strings.TrimSpace(env.Get("DOCUMENT_MAX_LENGTH")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			log.Printf("[qbit-jay] ignoring invalid DOCUMENT_MAX_LENGTH %q: want a positive byte count", raw)
		} else {
			cfg.DocumentMaxLength = n
		}
	}
	if raw := strings.TrimSpace(env.Get("DOCUMENT_TOPIC_PATTERNS")); raw != "" {
		var patterns []string
		for _, part := range strings.Split(raw, ",") {
			if part = strings.TrimSpace(part); part != "" {
				patterns = append(patterns, part)
			}
		}
		if len(patterns) > 0 {
			cfg.DocumentTopicPatterns = patterns
		}
	}
	return cfg
}
