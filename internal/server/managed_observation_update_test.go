package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qbitdevz/qbit-jay/internal/store"
)

func TestManagedObservationUpdateOwnerAndExactHost(t *testing.T) {
	st := newServerTestStore(t)
	const token = "managed-edit-owner"
	owned, shared := New(st, 0), New(st, 0)
	owned.SetSessionOwnedToken(token)
	call := func(server *Server, bearer, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "/internal/managed-runtime/update", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+bearer)
		w := httptest.NewRecorder()
		server.Handler().ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("managed update: got %d %s, want %d", w.Code, w.Body, want)
		}
		return w
	}
	scope := store.ManagedRuntimeScope{Root: "root", Project: "project", Directory: t.TempDir(), Mode: store.SessionOwnershipProjectOwned}
	host := store.ManagedRuntimeHost{PID: 12, Start: "fixture-start", Domain: "fixture-domain"}
	id, generation, err := st.AttachManagedRuntime(scope, host, false)
	if err != nil {
		t.Fatal(err)
	}
	scope.EffectiveID = id
	observation, err := st.AddObservation(store.AddObservationParams{SessionID: id, Project: scope.Project, Title: "Before", Content: "original"})
	if err != nil {
		t.Fatal(err)
	}
	payload := func(host store.ManagedRuntimeHost, project, change string) string {
		t.Helper()
		data, err := json.Marshal(map[string]any{
			"scope": scope, "host": host, "operation_id": "edit",
			"update": map[string]any{"id": observation, "expected_project": project, "changes": map[string]string{"title": change}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	valid := payload(host, scope.Project, "After")
	call(shared, token, valid, http.StatusNotFound)
	call(owned, "wrong", valid, http.StatusUnauthorized)
	first := call(owned, token, valid, http.StatusOK)
	if !strings.Contains(first.Body.String(), `"replayed":false`) {
		t.Fatalf("first managed receipt: %s", first.Body)
	}
	call(owned, token, valid+" {}", http.StatusBadRequest)
	call(owned, token, strings.Replace(valid, `"title":"After"`, "", 1), http.StatusBadRequest)
	call(owned, token, payload(host, "", "Missing project"), http.StatusBadRequest)
	imposter := host
	imposter.Start = "other-incarnation"
	call(owned, token, payload(imposter, scope.Project, "Wrong host"), http.StatusConflict)
	call(owned, token, payload(host, "other", "Wrong project"), http.StatusNotFound)
	call(owned, token, payload(host, scope.Project, "Same key, changed edit"), http.StatusConflict)
	retry := call(owned, token, valid, http.StatusOK)
	if !strings.Contains(retry.Body.String(), `"replayed":true`) {
		t.Fatalf("replayed managed receipt: %s", retry.Body)
	}
	if err := st.RetireManagedRuntimeHost(scope, generation, host); err != nil {
		t.Fatal(err)
	}
	call(owned, token, valid, http.StatusConflict)
	obs, err := st.GetObservation(observation)
	if err != nil || obs.Title != "After" || obs.RevisionCount != 2 {
		t.Fatalf("unexpected observation after retries: %+v %v", obs, err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	call(owned, token, valid, http.StatusInternalServerError)
}

// A managed-runtime edit of a document observation above the hard limit is an
// explicit 413 and leaves the stored mirror untouched; at the limit it is stored
// byte-identical, and an update without a topic_key uses the stored topic_key.
func TestManagedObservationUpdateDocumentLimit(t *testing.T) {
	st := newServerTestStore(t)
	const token = "managed-edit-doc"
	srv := New(st, 0)
	srv.SetSessionOwnedToken(token)
	scope := store.ManagedRuntimeScope{Root: "root", Project: "project", Directory: t.TempDir(), Mode: store.SessionOwnershipProjectOwned}
	host := store.ManagedRuntimeHost{PID: 12, Start: "fixture-start", Domain: "fixture-domain"}
	id, _, err := st.AttachManagedRuntime(scope, host, false)
	if err != nil {
		t.Fatal(err)
	}
	scope.EffectiveID = id
	observation, err := st.AddObservation(store.AddObservationParams{SessionID: id, Project: scope.Project, Title: "ODD", Content: "original", TopicKey: "odd/project/tasks"})
	if err != nil {
		t.Fatal(err)
	}
	call := func(op, content string) *httptest.ResponseRecorder {
		t.Helper()
		data, _ := json.Marshal(map[string]any{
			"scope": scope, "host": host, "operation_id": op,
			"update": map[string]any{"id": observation, "expected_project": scope.Project, "changes": map[string]string{"content": content}},
		})
		r := httptest.NewRequest(http.MethodPost, "/internal/managed-runtime/update", strings.NewReader(string(data)))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, r)
		return w
	}
	huge := strings.Repeat("a", 1_000_001)
	if w := call("too-big", huge); w.Code != http.StatusRequestEntityTooLarge || !strings.Contains(w.Body.String(), "document observation too large") {
		t.Fatalf("oversized managed update: %d %s", w.Code, w.Body)
	}
	if got, _ := st.GetObservation(observation); got.Content != "original" || got.RevisionCount != 1 {
		t.Fatalf("rejected managed update changed the row: %+v", got)
	}
	mirror := strings.Repeat("- [x] task\n", 120_000/11) + "end"
	if w := call("fits", mirror); w.Code != http.StatusOK {
		t.Fatalf("managed update of a 120k mirror: %d %s", w.Code, w.Body)
	}
	if got, _ := st.GetObservation(observation); got.Content != mirror {
		t.Fatalf("managed update stored %d bytes, want %d", len(got.Content), len(mirror))
	}
}

// Content edit without a topic_key on an id that does not exist: the response
// must be the one the baseline gave (the lookup that finds the stored topic_key
// must not change the status mapping).
func TestManagedObservationUpdateContentOnMissingObservation(t *testing.T) {
	st := newServerTestStore(t)
	const token = "managed-edit-missing"
	srv := New(st, 0)
	srv.SetSessionOwnedToken(token)
	scope := store.ManagedRuntimeScope{Root: "root", Project: "project", Directory: t.TempDir(), Mode: store.SessionOwnershipProjectOwned}
	host := store.ManagedRuntimeHost{PID: 12, Start: "fixture-start", Domain: "fixture-domain"}
	id, _, err := st.AttachManagedRuntime(scope, host, false)
	if err != nil {
		t.Fatal(err)
	}
	scope.EffectiveID = id
	data, _ := json.Marshal(map[string]any{
		"scope": scope, "host": host, "operation_id": "missing",
		"update": map[string]any{"id": 987654, "expected_project": scope.Project, "changes": map[string]string{"content": "new content"}},
	})
	r := httptest.NewRequest(http.MethodPost, "/internal/managed-runtime/update", strings.NewReader(string(data)))
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)
	t.Logf("missing observation: %d %s", w.Code, w.Body)
	if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "managed observation not found") {
		t.Fatalf("missing observation: got %d %s, want 404 managed observation not found", w.Code, w.Body)
	}
}
