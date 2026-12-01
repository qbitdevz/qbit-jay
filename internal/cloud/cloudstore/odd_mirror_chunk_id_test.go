package cloudstore

import (
	"testing"

	"github.com/qbitdevz/qbit-jay/internal/cloud/chunkcodec"
)

// Runs without PostgreSQL: the chunk id the mirror test passes to WriteChunk is
// produced by the helper WriteChunk validates against, which is the helper the
// sync exporter and the cloud server use.
func TestChunkIDFromPayloadIsTheSharedChunkcodecHash(t *testing.T) {
	payload := []byte(`{"observations":[{"sync_id":"mirror","content":"x"}]}`)
	if got, want := chunkIDFromPayload(payload), chunkcodec.ChunkID(payload); got != want {
		t.Fatalf("chunkIDFromPayload = %q, chunkcodec.ChunkID = %q", got, want)
	}
	if len(chunkIDFromPayload(payload)) != 8 {
		t.Fatal("chunk id must be 8 hex characters")
	}
}
