package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	mcppkg "github.com/mark3labs/mcp-go/mcp"
	"github.com/qbitdevz/qbit-jay/internal/qbit/semantic"
	"github.com/qbitdevz/qbit-jay/internal/store"
)

// M4 S6 and S9 on the MCP surface: off is byte-identical to a build without the
// feature, and semantic results are marked in the text and the structured form.

type semWorld struct {
	data, model, modelID string
}

func newSemWorld(t *testing.T) semWorld {
	t.Helper()
	w := semWorld{data: t.TempDir(), model: filepath.Join(t.TempDir(), "model")}
	w.modelID = fakeModel(t, w.model).ModelID()
	return w
}

func (w semWorld) open(t *testing.T, mut func(*store.Config)) *store.Store {
	t.Helper()
	cfg, err := store.DefaultConfig()
	if err != nil {
		t.Fatal(err)
	}
	cfg.DataDir = w.data
	cfg.SearchExpand = store.SearchExpandAuto
	cfg.SemanticDir = w.model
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

func (w semWorld) seed(t *testing.T, s *store.Store) {
	t.Helper()
	if err := s.CreateSession("s-sem", "engram", "/tmp"); err != nil {
		t.Fatal(err)
	}
	for _, p := range [][2]string{
		{"Invalidar entradas", "invalidar entradas viejas"},
		{"Cache invalidation", "invalidation of the shared store after release"},
		{"Guardar en caché", "usar la caché de sesión"},
		{"Retry backoff", "reintento con espera"},
		{"Database note", "sqlite tabla datos"},
	} {
		if _, err := s.AddObservation(store.AddObservationParams{SessionID: "s-sem", Type: "decision", Title: p[0], Content: p[1], Project: "engram", Scope: "project"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.AddObservation(store.AddObservationParams{SessionID: "s-sem", Type: "decision", Title: "Cache elsewhere", Content: "cache invalidation", Project: "elsewhere", Scope: "project"}); err != nil {
		t.Fatal(err)
	}
}

// embed runs the background worker until every memory has a vector and the
// index holds them, then closes the store.
func (w semWorld) embed(t *testing.T) {
	t.Helper()
	s := w.open(t, func(c *store.Config) { c.Semantic, c.SemanticBackground = store.SemanticAuto, true })
	deadline := time.Now().Add(10 * time.Second)
	for {
		fresh, live, err := s.SemanticCounts(context.Background(), w.modelID)
		if err != nil {
			t.Fatal(err)
		}
		if fresh == live && live > 0 && hasSemanticResult(s) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("embedded %d of %d", fresh, live)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

// hasSemanticResult reports whether the in-memory index already serves the
// seeded corpus: a search over it returns a result found by meaning.
func hasSemanticResult(s *store.Store) bool {
	rs, err := s.SearchPreviewsContext(context.Background(), "invalidar", store.SearchOptions{Project: "engram", Limit: 10})
	if err != nil {
		return false
	}
	for _, r := range rs {
		if r.Match == store.MatchSemantic {
			return true
		}
	}
	return false
}

func searchRaw(t *testing.T, s *store.Store, query string, extra map[string]any) string {
	t.Helper()
	args := map[string]any{"query": query, "project": "engram", "scope": "project"}
	for k, v := range extra {
		args[k] = v
	}
	res, err := handleSearch(s, MCPConfig{}, NewSessionActivity(10*time.Minute))(context.Background(),
		mcppkg.CallToolRequest{Params: mcppkg.CallToolParams{Arguments: args}})
	if err != nil || res.IsError {
		t.Fatalf("search %q: %v %v", query, err, res)
	}
	return callResultText(t, res)
}

// The same database searched with the feature absent, off with a model and a
// worker flag, and auto without a model: the answers are the same bytes.
func TestSearchSemanticOffIsByteIdentical(t *testing.T) {
	w := newSemWorld(t)
	w.seed(t, w.open(t, nil))
	configs := map[string]func(*store.Config){
		"absent":         nil,
		"off, model, bg": func(c *store.Config) { c.Semantic, c.SemanticBackground = store.SemanticOff, true },
		"auto, no model": func(c *store.Config) {
			c.Semantic, c.SemanticDir = store.SemanticAuto, filepath.Join(t.TempDir(), "none")
		},
		"auto, no model2": func(c *store.Config) { c.Semantic, c.SemanticDir = store.SemanticAuto, "" },
	}
	var queries = []string{"invalidar", "cache", "reintento con espera", "nothing here at all", "retry", "tabla"}
	want := map[string]string{}
	for name, mut := range configs {
		s := w.open(t, mut)
		for _, q := range queries {
			for _, extra := range []map[string]any{nil, {"response_format": "compact"}, {"match_mode": "any"}} {
				b, _ := json.Marshal(extra)
				key := q + string(b)
				got := searchRaw(t, s, q, extra)
				if strings.Contains(got, "semantic") {
					t.Fatalf("%s: %q mentions semantic:\n%s", name, key, got)
				}
				if prev, ok := want[key]; ok && prev != got {
					t.Fatalf("%s differs from the first configuration on %s:\n%s\n---\n%s", name, key, prev, got)
				}
				want[key] = got
			}
		}
		_ = s.Close()
	}
}

func TestSearchSemanticResultsAreMarkedInTextAndStructuredForm(t *testing.T) {
	w := newSemWorld(t)
	w.seed(t, w.open(t, nil))
	w.embed(t)
	s := w.open(t, func(c *store.Config) { c.Semantic, c.SearchExpand = store.SemanticAuto, store.SearchExpandOff })

	raw := searchRaw(t, s, "invalidar", nil)
	var env searchEnvelope
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		t.Fatal(err)
	}
	if len(env.Results) != 5 {
		t.Fatalf("want the five memories of the project, got %d: %s", len(env.Results), env.Result)
	}
	if _, marked := env.Results[0]["match"]; marked || env.Results[0]["title"] != "Invalidar entradas" {
		t.Fatalf("the lexical result must come first and unmarked: %v", env.Results[0])
	}
	for _, r := range env.Results[1:] {
		if r["match"] != "semantic" {
			t.Fatalf("appended result not marked: %v", r)
		}
	}
	for _, want := range []string{"| scope: project | match: semantic\n", "Results marked match: semantic were found by meaning"} {
		if !strings.Contains(env.Result, want) {
			t.Fatalf("text lacks %q:\n%s", want, env.Result)
		}
	}
	// The tiers' footer is not printed for semantic-only markers.
	if strings.Contains(env.Result, "expanded or match: approximate") {
		t.Fatalf("tier footer printed for semantic results:\n%s", env.Result)
	}
	// Compact form: the field, no footer.
	var compact searchEnvelope
	if err := json.Unmarshal([]byte(searchRaw(t, s, "invalidar", map[string]any{"response_format": "compact"})), &compact); err != nil {
		t.Fatal(err)
	}
	if len(compact.Results) != 5 || compact.Results[1]["match"] != "semantic" {
		t.Fatalf("compact results %v", compact.Results)
	}
	// A close memory of another project never comes back.
	if strings.Contains(env.Result, "Cache elsewhere") {
		t.Fatalf("semantic results crossed projects:\n%s", env.Result)
	}
}

// Behind the M4.1 tiers: exact results, then expanded and approximate, then
// semantic; the tiers' footer and the semantic footer are both there.
func TestSearchSemanticComesAfterTheExpansionTiers(t *testing.T) {
	w := newSemWorld(t)
	w.seed(t, w.open(t, nil))
	w.embed(t)
	s := w.open(t, func(c *store.Config) { c.Semantic = store.SemanticAuto })
	var env searchEnvelope
	if err := json.Unmarshal([]byte(searchRaw(t, s, "invalidar", nil)), &env); err != nil {
		t.Fatal(err)
	}
	rank := map[any]int{nil: 0, "expanded": 1, "approximate": 2, "semantic": 3}
	last := -1
	for _, r := range env.Results {
		got := rank[r["match"]]
		if got < last {
			t.Fatalf("a %v result after a later tier: %v", r["match"], env.Results)
		}
		last = got
	}
	if last != 3 || len(env.Results) != 5 {
		t.Fatalf("results %v", env.Results)
	}
	if !strings.Contains(env.Result, "expanded or match: approximate") || !strings.Contains(env.Result, "match: semantic were found by meaning") {
		t.Fatalf("footers:\n%s", env.Result)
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
