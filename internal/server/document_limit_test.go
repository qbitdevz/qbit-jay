package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/qbitdevz/qbit-jay/internal/store"
)

func docHTTPMirror(n int) string {
	var b strings.Builder
	for b.Len() < n {
		b.WriteString("- [x] task line with some words and ascii\n")
	}
	return b.String()[:n-1] + "x"
}

func TestHTTPDocumentMirrorRoundTripsAndRejectsAboveHardLimit(t *testing.T) {
	st := newServerTestStore(t)
	if err := st.CreateSession("s-doc", "demo", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	h := New(st, 0).Handler()
	post := func(path, method, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
		return rec
	}
	save := func(topic, content string) *httptest.ResponseRecorder {
		b, _ := json.Marshal(map[string]any{"session_id": "s-doc", "type": "architecture", "title": "ODD mirror", "content": content, "project": "demo", "scope": "project", "topic_key": topic})
		return post("/observations", http.MethodPost, string(b))
	}

	content := docHTTPMirror(120_000)
	rec := save("odd/demo/tasks", content)
	if rec.Code != http.StatusCreated {
		t.Fatalf("save returned %d: %s", rec.Code, rec.Body.String())
	}
	var created struct {
		ID int64 `json:"id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)

	getRec := httptest.NewRecorder()
	h.ServeHTTP(getRec, httptest.NewRequest(http.MethodGet, "/observations/"+strconv.FormatInt(created.ID, 10), nil))
	var got store.Observation
	if err := json.Unmarshal(getRec.Body.Bytes(), &got); err != nil || got.Content != content {
		t.Fatalf("GET returned %d bytes (err %v), want the exact %d", len(got.Content), err, len(content))
	}

	wantMsg := `document observation too large: content is 1000001 bytes, the limit for topic_key \"odd/demo/tasks\" is 1000000 bytes (QBIT_JAY_DOCUMENT_MAX_LENGTH); nothing was saved`
	huge := strings.Repeat("a", 1_000_001)
	if rec := save("odd/demo/tasks", huge); rec.Code != http.StatusRequestEntityTooLarge || !strings.Contains(rec.Body.String(), wantMsg) {
		t.Fatalf("POST above the limit: %d %s", rec.Code, rec.Body.String())
	}
	b, _ := json.Marshal(map[string]any{"content": huge})
	if rec := post("/observations/"+strconv.FormatInt(created.ID, 10)+"?expected_project=demo", http.MethodPatch, string(b)); rec.Code != http.StatusRequestEntityTooLarge || !strings.Contains(rec.Body.String(), wantMsg) {
		t.Fatalf("PATCH above the limit: %d %s", rec.Code, rec.Body.String())
	}
	after, _ := st.GetObservation(created.ID)
	if after.Content != content {
		t.Fatal("stored observation changed after a rejected write")
	}
	if versions, _ := st.GetObservationVersions(created.ID); len(versions) != 0 {
		t.Fatalf("revision count = %d, want 0", len(versions))
	}
	if all, _ := st.AllObservations("demo", "", 100); len(all) != 1 {
		t.Fatalf("observation count = %d, want 1", len(all))
	}

	// Not a document: still truncated as upstream.
	plain := save("architecture/plain", strings.Repeat("a", 120_000))
	if plain.Code != http.StatusCreated {
		t.Fatalf("plain save returned %d", plain.Code)
	}
	var p struct {
		ID int64 `json:"id"`
	}
	_ = json.Unmarshal(plain.Body.Bytes(), &p)
	if o, _ := st.GetObservation(p.ID); o.Content != strings.Repeat("a", 50_000)+"... [truncated]" {
		t.Fatalf("non-document stored %d bytes, want upstream truncation", len(o.Content))
	}
}
