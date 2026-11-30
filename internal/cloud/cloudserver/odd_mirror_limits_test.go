package cloudserver

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qbitdevz/qbit-jay/internal/cloud/chunkcodec"
	"github.com/qbitdevz/qbit-jay/internal/store"
)

// M1 S4/S5: with the default push body limit (8 MiB) the cloud server accepts
// an ODD mirror of the 1,000,000 byte document limit on both push endpoints
// (raw and gzip envelope) and serves it back byte-identical. These run without
// PostgreSQL (fake store); the PostgreSQL round trip is in
// internal/cloud/cloudstore/odd_mirror_postgres_test.go.

func oddMirrorText(size int) string {
	const line = "- [x] T1 \"quoted\" path C:\tmp\a <b>&</b> café → ✓ log line\n"
	s := strings.Repeat(line, size/len(line)+2)[:size]
	for !strings.HasSuffix(s, "x") && len(s) > 0 {
		s = s[:len(s)-1]
	}
	return s
}

func pullFirstObservation(t *testing.T, srv *CloudServer) map[string]any {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/sync/mutations/pull?since_seq=0&limit=100", nil)
	req.Header.Set("Authorization", "Bearer secret")
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("pull: %d %q", rec.Code, rec.Body.String())
	}
	var pulled struct {
		Mutations []StoredMutation `json:"mutations"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&pulled); err != nil {
		t.Fatalf("decode pull: %v", err)
	}
	for _, m := range pulled.Mutations {
		if m.Entity == store.SyncEntityObservation {
			var payload map[string]any
			if err := json.Unmarshal(m.Payload, &payload); err != nil {
				t.Fatalf("payload: %v", err)
			}
			return payload
		}
	}
	t.Fatal("no observation mutation pulled")
	return nil
}

func TestMutationPushAndPullCarryMaxSizeODDMirror(t *testing.T) {
	content := oddMirrorText(store.DefaultDocumentMaxLength - 1)
	payload, _ := json.Marshal(map[string]any{"sync_id": "mirror-1", "session_id": "s-1", "type": "architecture", "title": "ODD", "content": content, "topic_key": "odd/p/tasks", "scope": "project"})
	body, _ := json.Marshal(map[string]any{"entries": []MutationEntry{{Project: "proj-a", Entity: store.SyncEntityObservation, EntityKey: "mirror-1", Op: store.SyncOpUpsert, Payload: payload}}})

	ms := newFakeMutationStore()
	srv := newMutationTestServer(ms, "secret", []string{"proj-a"})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/sync/mutations/push", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer secret")
	req.Header.Set("Content-Type", "application/json")
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("push of a %d byte mirror: %d %q", len(content), rec.Code, rec.Body.String())
	}
	if got := pullFirstObservation(t, srv)["content"]; got != content {
		t.Fatalf("pulled mirror differs: %d bytes, want %d", len(got.(string)), len(content))
	}
}

func TestChunkPushCarriesMaxSizeODDMirrorRawAndCompressed(t *testing.T) {
	content := oddMirrorText(store.DefaultDocumentMaxLength - 1)
	chunk, _ := json.Marshal(map[string]any{
		"project": "proj-a", "created_by": "tester",
		"data": map[string]any{
			"sessions":     []map[string]any{{"id": "s-1", "directory": "/tmp/s-1"}},
			"observations": []map[string]any{{"sync_id": "mirror-1", "session_id": "s-1", "type": "architecture", "title": "ODD", "content": content, "topic_key": "odd/p/tasks", "scope": "project"}},
		},
	})
	compressed, err := chunkcodec.EncodeCompressedEnvelope(chunk)
	if err != nil {
		t.Fatalf("compress: %v", err)
	}
	for name, tc := range map[string]struct {
		body        []byte
		contentType string
	}{
		"raw":        {chunk, "application/json"},
		"compressed": {compressed, chunkcodec.CompressedEnvelopeContentType()},
	} {
		t.Run(name, func(t *testing.T) {
			ms := newFakeMutationStore()
			srv := newMutationTestServer(ms, "secret", []string{"proj-a"})
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/sync/push", bytes.NewReader(tc.body))
			req.Header.Set("Authorization", "Bearer secret")
			req.Header.Set("Content-Type", tc.contentType)
			srv.Handler().ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("chunk push (%s, %d bytes): %d %q", name, len(tc.body), rec.Code, rec.Body.String())
			}
			if got := pullFirstObservation(t, srv)["content"]; got != content {
				t.Fatalf("mutation materialized from chunk differs: %d bytes, want %d", len(got.(string)), len(content))
			}
		})
	}
}

// Above the configured body limit the server still answers an explicit 413
// (never truncates), so a too-small ENGRAM_CLOUD_MAX_PUSH_BYTES is visible.
func TestMutationPushAboveBodyLimitIsExplicit413(t *testing.T) {
	content := oddMirrorText(200_000)
	payload, _ := json.Marshal(map[string]any{"sync_id": "mirror-1", "content": content})
	body, _ := json.Marshal(map[string]any{"entries": []MutationEntry{{Project: "proj-a", Entity: store.SyncEntityObservation, EntityKey: "mirror-1", Op: store.SyncOpUpsert, Payload: payload}}})
	ms := newFakeMutationStore()
	srv := New(ms, multiProjectAuth{token: "secret", projects: []string{"proj-a"}}, 0, WithMaxPushBodyBytes(100_000))
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/sync/mutations/push", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer secret")
	req.Header.Set("Content-Type", "application/json")
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413, got %d %q", rec.Code, rec.Body.String())
	}
	if len(ms.mutations) != 0 {
		t.Fatalf("a rejected push stored %d mutations", len(ms.mutations))
	}
}
