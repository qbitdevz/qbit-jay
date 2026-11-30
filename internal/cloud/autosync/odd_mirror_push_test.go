package autosync

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/qbitdevz/qbit-jay/internal/store"
)

// defaultServerPushBody mirrors the cloud server's default push body limit
// (cloud.DefaultMaxPushBodyBytes, 8 MiB). A request above it gets HTTP 413 and
// the same pending page would be retried forever.
const defaultServerPushBody = 8 * 1024 * 1024

// limitedTransport behaves like the cloud server: it rejects a push whose JSON
// request body exceeds the default body limit, and records every request.
type limitedTransport struct {
	*fakeCloudTransport
	requestBytes []int
	pushedKeys   []string
}

func (t *limitedTransport) PushMutations(entries []MutationEntry) (*PushMutationsResult, error) {
	body, err := json.Marshal(map[string]any{"entries": entries})
	if err != nil {
		return nil, err
	}
	t.requestBytes = append(t.requestBytes, len(body))
	if len(body) > defaultServerPushBody {
		return nil, fmt.Errorf("push payload too large (max %d bytes), request was %d", defaultServerPushBody, len(body))
	}
	accepted := make([]int64, len(entries))
	for i, e := range entries {
		accepted[i] = int64(i + 1)
		t.pushedKeys = append(t.pushedKeys, e.EntityKey+":"+string(e.Payload))
	}
	return &PushMutationsResult{AcceptedSeqs: accepted}, nil
}

func oddMirrorPayload(key string, size int) string {
	content := strings.Repeat("- [x] \"task\" line\n", size/18+1)[:size-1] + "x"
	raw, _ := json.Marshal(map[string]any{"sync_id": key, "topic_key": "odd/p/tasks", "content": content})
	return string(raw)
}

// Several near-limit mirrors pending together used to be sent in one request
// (up to PushBatchSize=100 entries, no byte bound) and exceeded the server body
// limit forever. Each request must now stay within budget, nothing is dropped,
// and every payload arrives byte-identical.
func TestManagerPushSplitsLargeMirrorsAcrossRequests(t *testing.T) {
	ls := newFakeLocalStore()
	const mirrors = 12
	want := map[string]string{}
	for i := 1; i <= mirrors; i++ {
		key := fmt.Sprintf("mirror-%02d", i)
		payload := oddMirrorPayload(key, 900_000)
		want[key] = payload
		ls.mutations = append(ls.mutations, store.SyncMutation{Seq: int64(i), Entity: "observation", EntityKey: key, Op: "upsert", Project: "proj-a", Payload: payload})
	}
	tr := &limitedTransport{fakeCloudTransport: newFakeTransport()}

	if err := New(ls, tr, DefaultConfig()).push(context.Background()); err != nil {
		t.Fatalf("push: %v", err)
	}
	if len(tr.requestBytes) < 2 {
		t.Fatalf("expected the pending mirrors to be split across requests, got %d request(s)", len(tr.requestBytes))
	}
	for i, n := range tr.requestBytes {
		if n > defaultServerPushBody {
			t.Fatalf("request %d is %d bytes, above %d", i, n, defaultServerPushBody)
		}
	}
	if len(ls.ackedSeqs) != mirrors {
		t.Fatalf("acked %d of %d mutations: %v", len(ls.ackedSeqs), mirrors, ls.ackedSeqs)
	}
	for key, payload := range want {
		found := false
		for _, got := range tr.pushedKeys {
			if got == key+":"+payload {
				found = true
			}
		}
		if !found {
			t.Fatalf("payload for %s was not delivered byte-identical", key)
		}
	}
}

// A single mutation larger than the budget still ships alone (nothing is
// dropped or truncated); the server decides.
func TestManagerPushOversizedMutationShipsAlone(t *testing.T) {
	ls := newFakeLocalStore()
	ls.mutations = []store.SyncMutation{
		{Seq: 1, Entity: "observation", EntityKey: "small", Op: "upsert", Project: "proj-a", Payload: `{"id":"s"}`},
		{Seq: 2, Entity: "observation", EntityKey: "big", Op: "upsert", Project: "proj-a", Payload: oddMirrorPayload("big", 1_000_000)},
		{Seq: 3, Entity: "observation", EntityKey: "small2", Op: "upsert", Project: "proj-a", Payload: `{"id":"s2"}`},
	}
	tr := &limitedTransport{fakeCloudTransport: newFakeTransport()}
	cfg := DefaultConfig()
	cfg.PushBatchMaxBytes = 100_000
	if err := New(ls, tr, cfg).push(context.Background()); err != nil {
		t.Fatalf("push: %v", err)
	}
	if fmt.Sprint(ls.ackedSeqs) != "[1 2 3]" {
		t.Fatalf("acked = %v, want [1 2 3]", ls.ackedSeqs)
	}
	if len(tr.requestBytes) != 3 {
		t.Fatalf("requests = %d, want 3 (small, big alone, small2)", len(tr.requestBytes))
	}
}
