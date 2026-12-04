package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/qbitdevz/qbit-jay/internal/qbit/semantic"
	"github.com/qbitdevz/qbit-jay/internal/store"
)

// M4 S6 and S9 on the HTTP surface: GET /search, full and compact.

func openSemanticStore(t *testing.T, data, model string, mut func(*store.Config)) *store.Store {
	t.Helper()
	cfg, err := store.DefaultConfig()
	if err != nil {
		t.Fatal(err)
	}
	cfg.DataDir, cfg.SemanticDir = data, model
	cfg.SemanticMinCosine = -1 // the fake model's vectors are arbitrary: no relevance floor
	if mut != nil {
		mut(&cfg)
	}
	s, err := store.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func getSemanticSearch(t *testing.T, s *store.Store, query string) (string, string) {
	t.Helper()
	srv := New(s, 0)
	var out [2]string
	for i, suffix := range []string{"", "&response_format=compact"} {
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/search?q="+query+"&project=proj"+suffix, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /search %s: %d %s", query, rec.Code, rec.Body.String())
		}
		out[i] = rec.Body.String()
	}
	return out[0], out[1]
}

func seedSemanticHTTP(t *testing.T, s *store.Store) {
	t.Helper()
	if err := s.CreateSession("sess-sem", "proj", "/tmp/proj"); err != nil {
		t.Fatal(err)
	}
	for _, p := range [][2]string{
		{"Invalidar entradas", "invalidar entradas viejas"},
		{"Cache invalidation", "invalidation of the shared store after release"},
		{"Retry backoff", "reintento con espera"},
	} {
		if _, err := s.AddObservation(store.AddObservationParams{SessionID: "sess-sem", Type: "note", Title: p[0], Content: p[1], Project: "proj", Scope: "project"}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSearchEndpointSemanticOffIsByteIdentical(t *testing.T) {
	data, model := t.TempDir(), filepath.Join(t.TempDir(), "model")
	fakeModel(t, model)
	seedSemanticHTTP(t, openSemanticStore(t, data, model, nil))
	var wantFull, wantCompact string
	for i, mut := range []func(*store.Config){
		nil,
		func(c *store.Config) { c.Semantic, c.SemanticBackground = store.SemanticOff, true },
		func(c *store.Config) {
			c.Semantic, c.SemanticDir = store.SemanticAuto, filepath.Join(t.TempDir(), "none")
		},
	} {
		full, compact := getSemanticSearch(t, openSemanticStore(t, data, model, mut), "invalidar")
		if i == 0 {
			wantFull, wantCompact = full, compact
			continue
		}
		if full != wantFull || compact != wantCompact {
			t.Fatalf("configuration %d differs:\n%s\n%s\nvs\n%s\n%s", i, full, compact, wantFull, wantCompact)
		}
	}
}

func TestSearchEndpointMarksSemanticResults(t *testing.T) {
	data, model := t.TempDir(), filepath.Join(t.TempDir(), "model")
	id := fakeModel(t, model).ModelID()
	seedSemanticHTTP(t, openSemanticStore(t, data, model, nil))
	bg := openSemanticStore(t, data, model, func(c *store.Config) { c.Semantic, c.SemanticBackground = store.SemanticAuto, true })
	deadline := time.Now().Add(10 * time.Second)
	for {
		fresh, live, _ := bg.SemanticCounts(context.Background(), id)
		if rs, _ := bg.SearchPreviewsContext(context.Background(), "invalidar", store.SearchOptions{Project: "proj", Limit: 10}); fresh == live && live == 3 && len(rs) == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("not embedded")
		}
		time.Sleep(10 * time.Millisecond)
	}
	full, compact := getSemanticSearch(t, bg, "invalidar")
	var rows []map[string]any
	if err := json.Unmarshal([]byte(full), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 || rows[0]["title"] != "Invalidar entradas" || rows[0]["match"] != nil || rows[1]["match"] != "semantic" || rows[2]["match"] != "semantic" {
		t.Fatalf("full results: %s", full)
	}
	var env struct {
		Results []map[string]any `json:"results"`
	}
	if err := json.Unmarshal([]byte(compact), &env); err != nil {
		t.Fatal(err)
	}
	if len(env.Results) != 3 || env.Results[0]["match"] != nil || env.Results[1]["match"] != "semantic" {
		t.Fatalf("compact results: %s", compact)
	}
	if env.Results[1]["title"] != "Cache invalidation" {
		t.Fatalf("the closest memory by meaning must come first among the appended: %s", compact)
	}
}

// fakeModel copies the committed fake model (internal/qbit/semantic/testdata)
// into dir and returns its install record.
func fakeModel(t testing.TB, dir string) semantic.Record {
	t.Helper()
	src := filepath.Join("..", "qbit", "semantic", "testdata", "fake-model")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{semantic.ConfigFile, semantic.TokenizerFile, semantic.WeightsFile, semantic.RecordName} {
		b, err := os.ReadFile(filepath.Join(src, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	rec, err := semantic.ReadRecord(dir)
	if err != nil {
		t.Fatal(err)
	}
	return rec
}
