package server

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/qbitdevz/qbit-jay/internal/store"
)

func rankHTTPStore(t *testing.T) *store.Store {
	t.Helper()
	cfg, err := store.DefaultConfig()
	if err != nil {
		t.Fatal(err)
	}
	cfg.DataDir = t.TempDir()
	s, err := store.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.CreateSession("rank", "alpha", ""); err != nil {
		t.Fatal(err)
	}
	old, err := s.AddObservation(store.AddObservationParams{SessionID: "rank", Project: "alpha", Scope: "project", Type: "decision",
		Title: "Stripe webhook secret rotation", Content: "rotate the stripe webhook signing secret quarterly"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE observations SET created_at='2024-01-01 00:00:00' WHERE id=?`, old); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 25; i++ {
		if _, err := s.AddObservation(store.AddObservationParams{SessionID: "rank", Project: "alpha", Scope: "project", Type: "decision",
			Title: fmt.Sprintf("note %02d", i), Content: "generic note"}); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func rankGet(t *testing.T, s *store.Store, target string) map[string]any {
	t.Helper()
	w := httptest.NewRecorder()
	New(s, 0).Handler().ServeHTTP(w, httptest.NewRequest("GET", target, nil))
	if w.Code != 200 {
		t.Fatalf("%s -> %d %s", target, w.Code, w.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body
}

func itemReason(body map[string]any, title string) (string, bool) {
	items, _ := body["items"].([]any)
	for _, it := range items {
		m := it.(map[string]any)
		if m["title"] == title {
			r, _ := m["reason"].(string)
			return r, true
		}
	}
	return "", false
}

func TestContextQueryParameterRanksAndReportsReasons(t *testing.T) {
	t.Setenv("QBIT_JAY_CONTEXT_RANKER", "relevance")
	t.Setenv("ENGRAM_CONTEXT_RANKER", "")
	s := rankHTTPStore(t)
	const title = "Stripe webhook secret rotation"

	plain := rankGet(t, s, "/context?project=alpha&compact=1")
	if strings.Contains(plain["context"].(string), title) {
		t.Fatalf("without query the old memory must not appear:\n%v", plain["context"])
	}
	with := rankGet(t, s, "/context?project=alpha&compact=1&reasons=true&query="+url.QueryEscape("stripe webhook"))
	if !strings.Contains(with["context"].(string), title) {
		t.Fatalf("query must pull the memory in:\n%v", with["context"])
	}
	if r, ok := itemReason(with, title); !ok || r != store.ReasonQuery {
		t.Fatalf("items = %v", with["items"])
	}
	if strings.Contains(with["context"].(string), store.ReasonQuery) {
		t.Fatal("reasons must not be added to the agent text")
	}
}

func TestContextRecencyModeIsUpstream(t *testing.T) {
	t.Setenv("QBIT_JAY_CONTEXT_RANKER", "recency")
	s := rankHTTPStore(t)
	got := rankGet(t, s, "/context?project=alpha&compact=1&query="+url.QueryEscape("stripe webhook"))
	want, err := s.FormatContextWithOptions("alpha", "", store.ContextOptions{Compact: true})
	if err != nil {
		t.Fatal(err)
	}
	if got["context"] != want {
		t.Fatalf("recency mode must equal upstream FormatContext output:\n%v\n--- want\n%s", got["context"], want)
	}
	if _, ok := got["items"]; ok {
		t.Fatalf("recency mode must not add items: %v", got)
	}
}

func TestCompactionContextUsesRankerAndQuery(t *testing.T) {
	t.Setenv("QBIT_JAY_CONTEXT_RANKER", "relevance")
	t.Setenv("ENGRAM_CONTEXT_RANKER", "")
	s := rankHTTPStore(t)
	if _, err := s.DB().Exec(`UPDATE observations SET created_at='2026-01-01 00:00:00' WHERE title LIKE 'note %'`); err != nil {
		t.Fatal(err)
	}
	const title = "Stripe webhook secret rotation"
	plain := rankGet(t, s, "/context/compaction?session_id=rank")
	if strings.Contains(plain["context"].(string), title) {
		t.Fatalf("upstream-sized window must not hold the 2024 memory:\n%v", plain["context"])
	}
	with := rankGet(t, s, "/context/compaction?session_id=rank&reasons=true&query="+url.QueryEscape("stripe webhook"))
	if !strings.Contains(with["context"].(string), title) {
		t.Fatalf("compaction context ignores the ranker:\n%v", with["context"])
	}
	if r, ok := itemReason(with, title); !ok || r != store.ReasonQuery {
		t.Fatalf("items = %v", with["items"])
	}
}

func TestContextResponseShapeIsUpstreamUnlessReasonsRequested(t *testing.T) {
	t.Setenv("QBIT_JAY_CONTEXT_RANKER", "relevance")
	t.Setenv("ENGRAM_CONTEXT_RANKER", "")
	s := rankHTTPStore(t)
	for _, target := range []string{"/context?project=alpha", "/context?project=alpha&reasons=false", "/context/compaction?session_id=rank"} {
		body := rankGet(t, s, target)
		if len(body) != 1 {
			t.Fatalf("%s: default shape must be only {context}, got %v", target, body)
		}
		if _, ok := body["context"].(string); !ok {
			t.Fatalf("%s: context must be a string: %v", target, body)
		}
	}
	if body := rankGet(t, s, "/context?project=alpha&reasons=true"); body["items"] == nil {
		t.Fatalf("reasons=true must add items: %v", body)
	}
}

// The default ranker is recency (L13): with the variable unset, /context is
// upstream's output byte for byte and carries no reasons, whatever the query.
func TestContextDefaultIsUpstreamRecency(t *testing.T) {
	t.Setenv("QBIT_JAY_CONTEXT_RANKER", "")
	t.Setenv("ENGRAM_CONTEXT_RANKER", "")
	s := rankHTTPStore(t)
	got := rankGet(t, s, "/context?project=alpha&compact=1&reasons=true&query="+url.QueryEscape("stripe webhook"))
	want, err := s.FormatContextWithOptions("alpha", "", store.ContextOptions{Compact: true})
	if err != nil {
		t.Fatal(err)
	}
	if got["context"] != want {
		t.Fatalf("default must equal upstream FormatContext output:\n%v\n--- want\n%s", got["context"], want)
	}
	if _, ok := got["items"]; ok {
		t.Fatalf("default must not add items: %v", got)
	}
}
