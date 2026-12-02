//go:build eval

package eval

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

// TestM11OutputDigest hashes what the three read paths return for a fixed
// workload on a copy of the built database, so that two builds (or one build
// before and after an index or a compaction) can be compared byte for byte:
//
//	search ids    store search, result ids in order
//	search ranks  ids and rank at full precision
//	context       FormatContextWithOptions of every project (16 KiB, 20 pinned)
//	mcp search    the full JSON-RPC response of mem_search
//	mcp context   the full JSON-RPC response of mem_context
//
// It uses nothing but the store and MCP surface that upstream also has, so the
// same file runs against upstream (scripts/qbit/m11-profile.sh adapts it like
// the rest of the package) and against the fork before M11. With
// QBIT_JAY_M11_COMPACT=1 the copy is compacted first (fork only).
func TestM11OutputDigest(t *testing.T) {
	root := m11DB(t)
	for _, size := range sizesFromEnv(t) {
		l, c, _, _ := m11Copy(t, root, size)
		h := newM11Handler(l.Store)
		ctx := context.Background()
		qs := SearchWorkload(c, 500)
		ids, ranks, mcpSearch := sha256.New(), sha256.New(), sha256.New()
		for i, q := range qs {
			res, err := l.Store.SearchPreviewsContext(ctx, q.Query, searchOpts(q))
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range res {
				fmt.Fprintf(ids, "%d,", r.ID)
				fmt.Fprintf(ranks, "%d:%v,", r.ID, r.Rank)
			}
			fmt.Fprintln(ids)
			fmt.Fprintln(ranks)
			args := map[string]any{"query": q.Query, "project": q.Project}
			if q.Mode == "any" {
				args["match_mode"] = "any"
			}
			out := h.srv.HandleMessage(ctx, m11Request(i, "mem_search", args))
			fmt.Fprintf(mcpSearch, "%v\n", marshalForDigest(t, out))
		}
		ctxDigest, mcpCtx := sha256.New(), sha256.New()
		for i, p := range projects {
			s, err := l.Store.FormatContextWithOptions(p.name, "", contextOpts())
			if err != nil {
				t.Fatal(err)
			}
			fmt.Fprintf(ctxDigest, "%s\n%s\n", p.name, s)
			out := h.srv.HandleMessage(ctx, m11Request(i, "mem_context", map[string]any{"project": p.name}))
			fmt.Fprintf(mcpCtx, "%v\n", marshalForDigest(t, out))
		}
		sum := func(h interface{ Sum([]byte) []byte }) string { return hex.EncodeToString(h.Sum(nil))[:16] }
		fmt.Printf("DIGEST n=%d compact=%t search-ids=%s search-ranks=%s context=%s mcp-search=%s mcp-context=%s\n",
			size, os.Getenv("QBIT_JAY_M11_COMPACT") != "", sum(ids), sum(ranks), sum(ctxDigest), sum(mcpSearch), sum(mcpCtx))
	}
}

func marshalForDigest(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}
