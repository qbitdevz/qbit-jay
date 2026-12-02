package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qbitdevz/qbit-jay/internal/store"
)

// M4.1 (B): the additive match field of the HTTP search JSON.

func newExpandServerStore(t *testing.T, mode store.SearchExpandMode) *store.Store {
	t.Helper()
	cfg, err := store.DefaultConfig()
	if err != nil {
		t.Fatalf("DefaultConfig: %v", err)
	}
	cfg.DataDir = t.TempDir()
	cfg.SearchExpand = mode
	s, err := store.New(cfg)
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.CreateSession("s-exp", "proj-a", "/tmp/proj-a"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddObservation(store.AddObservationParams{SessionID: "s-exp", Type: "decision", Project: "proj-a", Scope: "project",
		Title: "Exponential backoff for retries", Content: "The search index retries failed writes with exponential backoff"}); err != nil {
		t.Fatal(err)
	}
	return s
}

func getSearch(t *testing.T, s *store.Store, path string) string {
	t.Helper()
	rec := httptest.NewRecorder()
	New(s, 0).Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("%s: %d %s", path, rec.Code, rec.Body.String())
	}
	return rec.Body.String()
}

func TestHTTPSearchCarriesTheMatchMarker(t *testing.T) {
	on := newExpandServerStore(t, store.SearchExpandAuto)
	q := "/search?q=reintentos+con+espera+exponencial&project=proj-a"

	var full []map[string]any
	if err := json.Unmarshal([]byte(getSearch(t, on, q)), &full); err != nil {
		t.Fatal(err)
	}
	if len(full) != 1 || full[0]["match"] != "expanded" || full[0]["title"] != "Exponential backoff for retries" {
		t.Fatalf("full search = %v", full)
	}

	var compact struct {
		Results []map[string]any `json:"results"`
	}
	if err := json.Unmarshal([]byte(getSearch(t, on, q+"&response_format=compact")), &compact); err != nil {
		t.Fatal(err)
	}
	if len(compact.Results) != 1 || compact.Results[0]["match"] != "expanded" {
		t.Fatalf("compact search = %v", compact.Results)
	}
}

func TestHTTPSearchWithoutExpansionHasNoMatchField(t *testing.T) {
	off := newExpandServerStore(t, store.SearchExpandOff)
	for _, q := range []string{"/search?q=exponential+backoff&project=proj-a", "/search?q=exponential+backoff&project=proj-a&response_format=compact",
		"/search?q=reintentos+con+espera+exponencial&project=proj-a"} {
		if body := getSearch(t, off, q); strings.Contains(body, `"match"`) {
			t.Fatalf("%s: off output mentions match: %s", q, body)
		}
	}
	// And a query answered as written has none with the expansion on.
	on := newExpandServerStore(t, store.SearchExpandAuto)
	if body := getSearch(t, on, "/search?q=exponential+backoff&project=proj-a"); strings.Contains(body, `"match"`) {
		t.Fatalf("exact result carries a match field: %s", body)
	}
}
