package store

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var updateContextGolden = flag.Bool("update-context-golden", false, "rewrite internal/store/testdata/context_*.golden")

// The goldens were generated from the upstream FormatContextWithOptions before
// the ContextRanker seam existed. They prove that the default ranker (and a
// nil Ranker) reproduce upstream output byte for byte.
func TestFormatContextGoldenUpstreamBehavior(t *testing.T) {
	cases := []struct {
		name string
		opts ContextOptions
	}{
		{"default", ContextOptions{}},
		{"bounded_compact", ContextOptions{MaxBytes: 1200, Pinned: 20, Compact: true}},
		{"limits", ContextOptions{Observations: 5, Sessions: 3, Prompts: 2}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := rankFixture(t)
			got, err := s.FormatContextWithOptions("alpha", "project", tc.opts)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join("testdata", "context_"+tc.name+".golden")
			if *updateContextGolden {
				if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read golden: %v", err)
			}
			// A checkout with autocrlf may have turned the golden into CRLF.
			if got != strings.ReplaceAll(string(want), "\r\n", "\n") {
				t.Fatalf("output differs from upstream golden %s:\n--- got\n%s\n--- want\n%s", path, got, want)
			}
			// Same options with an explicit default ranker must be identical.
			withRanker := tc.opts
			withRanker.Ranker = RecencyContextRanker{}
			again, err := s.FormatContextWithOptions("alpha", "project", withRanker)
			if err != nil {
				t.Fatal(err)
			}
			if again != got {
				t.Fatalf("RecencyContextRanker output differs from nil-ranker output:\n%s\n--- vs\n%s", again, got)
			}
		})
	}
}
