package store

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

// BenchmarkFindCandidates measures the candidate lookup that every MCP
// mem_save runs after the insert (M11 T5), on the deterministic golden corpus
// scaled up. SkipInsert keeps the database unchanged across iterations, so the
// numbers are the lookup alone; the pending-relation inserts are a few rows.
//
//	go test ./internal/store -run '^$' -bench BenchmarkFindCandidates -benchmem
func BenchmarkFindCandidates(b *testing.B) {
	for _, size := range []int{1000, 10000} {
		b.Run(fmt.Sprintf("n=%d", size), func(b *testing.B) {
			cfg, err := DefaultConfig()
			if err != nil {
				b.Fatal(err)
			}
			cfg.DataDir = b.TempDir()
			s, err := New(cfg)
			if err != nil {
				b.Fatal(err)
			}
			b.Cleanup(func() { _ = s.Close() })
			c := &goldenCorpus{s: s, rng: rand.New(rand.NewSource(int64(9000 + size))), title: map[int64]string{}}
			sessions := map[string]bool{}
			for i := 0; i < size; i++ {
				c.add(b, sessions)
			}
			sources := c.ids
			if len(sources) > 64 {
				sources = sources[len(sources)-64:]
			}
			for _, mode := range []struct {
				name string
				opts CandidateOptions
			}{
				{"save", CandidateOptions{SkipInsert: true, RequireSaveRelevance: true, Project: "alpha", Scope: "project"}},
				{"broad", CandidateOptions{SkipInsert: true, Project: "alpha", Scope: "project"}},
			} {
				b.Run(mode.name, func(b *testing.B) {
					b.ReportAllocs()
					b.ResetTimer()
					for i := 0; i < b.N; i++ {
						if _, err := s.FindCandidates(sources[i%len(sources)], mode.opts); err != nil {
							b.Fatal(err)
						}
					}
				})
			}
		})
	}
}

// BenchmarkSaveCandidateRelevant is the per-row cost of the SQL function that
// the save path runs on every FTS match of the project and scope. M11 T5 found
// it is a few hundred nanoseconds of Go, against milliseconds of FTS5 matching
// per call, so it is measured here and not optimized.
func BenchmarkSaveCandidateRelevant(b *testing.B) {
	encoded := strings.Join(saveCandidateTerms("Switched from sessions to JWT for auth token storage"), "\x1f")
	titles := []string{
		"We use sessions for auth token storage",
		"Corrección de almacenamiento de tokens de autenticación",
		"Browser keyboard shortcuts",
		"Decision about retry policy",
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		saveCandidateRelevant(encoded, "", titles[i%len(titles)], nil)
	}
}
