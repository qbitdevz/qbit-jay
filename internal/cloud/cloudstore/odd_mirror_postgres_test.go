package cloudstore

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// M1 S4/S5, PostgreSQL leg: a mirror of the 1,000,000 byte document limit
// survives cloud_mutations / cloud_chunks (JSONB) byte-identically. Skipped
// without CLOUDSTORE_TEST_DSN, like the rest of this package's integration
// tests; the same server-side flow runs against a fake store without Postgres
// in internal/cloud/cloudserver/odd_mirror_limits_test.go.
func TestODDMirrorSurvivesPostgresMutationsAndChunks(t *testing.T) {
	cs := openTestCloudStore(t)
	ctx := context.Background()

	const line = "- [x] T1 \"quoted\" path C:\tmp\a <b>&</b> café → ✓ log line\n"
	content := strings.Repeat(line, 1_000_000/len(line)+2)[:999_990] + "end-of-doc"
	project := fmt.Sprintf("odd-mirror-pg-%d", time.Now().UnixNano())
	observation := map[string]any{"sync_id": "mirror-pg", "session_id": "s-1", "type": "architecture", "title": "ODD", "content": content, "topic_key": "odd/p/tasks", "scope": "project"}
	payload, err := json.Marshal(observation)
	if err != nil {
		t.Fatal(err)
	}

	seqs, err := cs.InsertMutationBatch(ctx, []MutationEntry{
		{Project: project, Entity: "observation", EntityKey: "mirror-pg", Op: "upsert", Payload: payload},
	})
	if err != nil || len(seqs) != 1 {
		t.Fatalf("insert mirror mutation: seqs=%v err=%v", seqs, err)
	}

	pulled, _, _, err := cs.ListMutationsSince(ctx, seqs[0]-1, 1, []string{project})
	if err != nil || len(pulled) != 1 {
		t.Fatalf("list mutations: n=%d err=%v", len(pulled), err)
	}
	var got map[string]any
	if err := json.Unmarshal(pulled[0].Payload, &got); err != nil {
		t.Fatalf("decode pulled payload: %v", err)
	}
	if got["content"] != content {
		t.Fatalf("mirror changed in cloud_mutations: %d bytes, want %d", len(fmt.Sprint(got["content"])), len(content))
	}

	chunkPayload, _ := json.Marshal(map[string]any{
		"sessions":     []map[string]any{{"id": "s-1", "directory": "/tmp/s-1"}},
		"observations": []map[string]any{observation},
	})
	// WriteChunk requires chunk id == chunkIDFromPayload(payload), the same
	// helper the cloud server uses (chunkcodec.ChunkID of the payload bytes).
	chunkID := chunkIDFromPayload(chunkPayload)
	if err := cs.WriteChunk(ctx, project, chunkID, "tester", "", chunkPayload); err != nil {
		t.Fatalf("write mirror chunk: %v", err)
	}
	stored, err := cs.ReadChunk(ctx, project, chunkID)
	if err != nil {
		t.Fatalf("read mirror chunk: %v", err)
	}
	var chunk struct {
		Observations []struct {
			Content string `json:"content"`
		} `json:"observations"`
	}
	if err := json.Unmarshal(stored, &chunk); err != nil || len(chunk.Observations) != 1 {
		t.Fatalf("decode stored chunk: %v (%d observations)", err, len(chunk.Observations))
	}
	if chunk.Observations[0].Content != content {
		t.Fatalf("mirror changed in cloud_chunks: %d bytes, want %d", len(chunk.Observations[0].Content), len(content))
	}
}
