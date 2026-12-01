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

// scriptedTransport answers push call n (1-based) with scripted[n]; calls
// without a script succeed. It records the entity keys of every call.
type scriptedTransport struct {
	*fakeCloudTransport
	scripted map[int]string // "error", "short" or "nil"
	calls    [][]string
}

func (t *scriptedTransport) PushMutations(entries []MutationEntry) (*PushMutationsResult, error) {
	keys := make([]string, len(entries))
	for i, e := range entries {
		keys[i] = e.EntityKey
	}
	t.calls = append(t.calls, keys)
	switch t.scripted[len(t.calls)] {
	case "error":
		return nil, fmt.Errorf("scripted transport failure")
	case "nil":
		return nil, nil
	case "short":
		return &PushMutationsResult{AcceptedSeqs: make([]int64, len(entries)-1)}, nil
	}
	return &PushMutationsResult{AcceptedSeqs: make([]int64, len(entries))}, nil
}

// A failure on a later sub-batch keeps the earlier ones acked, leaves the
// failed and following sub-batches of that project pending and unsent (so
// nothing overtakes the failure), still pushes the next project, and the next
// cycle resumes in order. `break` turned into `continue` sends a3 after a2
// failed and fails this test.
func TestManagerPushLaterSubBatchFailureStopsProjectButNotOthers(t *testing.T) {
	for _, mode := range []string{"error", "short", "nil"} {
		t.Run(mode, func(t *testing.T) {
			ls := newFakeLocalStore()
			mk := func(seq int64, key, project string) store.SyncMutation {
				return store.SyncMutation{Seq: seq, Entity: "observation", EntityKey: key, Op: "upsert", Project: project, Payload: oddMirrorPayload(key, 200_000)}
			}
			all := []store.SyncMutation{mk(1, "a1", "proj-a"), mk(2, "a2", "proj-a"), mk(3, "a3", "proj-a"), mk(4, "b1", "proj-b")}
			ls.mutations = append([]store.SyncMutation(nil), all...)
			tr := &scriptedTransport{fakeCloudTransport: newFakeTransport(), scripted: map[int]string{2: mode}}
			cfg := DefaultConfig()
			cfg.PushBatchMaxBytes = 250_000 // one 200 KB mirror per request

			err := New(ls, tr, cfg).push(context.Background())
			if err == nil {
				t.Fatal("expected the failed sub-batch to be reported")
			}
			if got := fmt.Sprint(tr.calls); got != "[[a1] [a2] [b1]]" {
				t.Fatalf("calls = %s, want a1, a2 (fails), then b1; a3 must not be sent after the failure", got)
			}
			if got := fmt.Sprint(ls.ackedSeqs); got != "[1 4]" {
				t.Fatalf("acked = %s, want [1 4]: a1 and b1 only", got)
			}

			// Next cycle: only the unacked mutations remain, and they go in order.
			acked := map[int64]bool{}
			for _, s := range ls.ackedSeqs {
				acked[s] = true
			}
			ls.mutations = nil
			for _, m := range all {
				if !acked[m.Seq] {
					ls.mutations = append(ls.mutations, m)
				}
			}
			tr.calls, tr.scripted = nil, nil
			if err := New(ls, tr, cfg).push(context.Background()); err != nil {
				t.Fatalf("second cycle: %v", err)
			}
			if got := fmt.Sprint(tr.calls); got != "[[a2] [a3]]" {
				t.Fatalf("second cycle calls = %s, want [[a2] [a3]]", got)
			}
			if got := fmt.Sprint(ls.ackedSeqs); got != "[1 4 2 3]" {
				t.Fatalf("acked after resume = %s, want [1 4 2 3]", got)
			}
		})
	}
}
