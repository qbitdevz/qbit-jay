package sync

import (
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/qbitdevz/qbit-jay/internal/store"
)

// M1 S4/S5 replication: an ODD mirror (document topic_key, up to the 1,000,000
// byte document limit) must reach another store byte-identically through Git
// Sync chunks and through the cloud export path, within the cloud push budgets.

const oddMirrorTopic = "odd/qbit-jay/tasks"

// oddMirrorContent builds realistic markdown (newlines, quotes, backslashes,
// multi-byte runes) of exactly size bytes, cut on a rune boundary and trimmed of trailing whitespace (the store trims it; so size is an upper bound).
func oddMirrorContent(size int) string {
	const line = "- [x] T1 \"quoted\" path C:\tmp\a <b>&</b> café → ✓ log line\n"
	var b strings.Builder
	for b.Len() < size+len(line) {
		b.WriteString(line)
	}
	s := b.String()[:size]
	for !utf8.ValidString(s) || strings.TrimSpace(s) != s {
		s = s[:len(s)-1]
	}
	return s
}

func seedOddMirror(t *testing.T, s *store.Store, content string) {
	t.Helper()
	if err := s.EnrollProject("proj-a"); err != nil {
		t.Fatalf("enroll: %v", err)
	}
	if err := s.CreateSession("sess-odd", "proj-a", "/tmp/proj-a"); err != nil {
		t.Fatalf("session: %v", err)
	}
	if _, err := s.AddObservation(store.AddObservationParams{
		SessionID: "sess-odd", Type: "architecture", Title: "ODD mirror",
		Content: content, Project: "proj-a", Scope: "project", TopicKey: oddMirrorTopic,
	}); err != nil {
		t.Fatalf("add mirror (%d bytes): %v", len(content), err)
	}
}

func mirrorContentIn(t *testing.T, s *store.Store) string {
	t.Helper()
	data, err := s.Export()
	if err != nil {
		t.Fatalf("export store: %v", err)
	}
	for _, o := range data.Observations {
		if o.TopicKey != nil && *o.TopicKey == oddMirrorTopic && o.DeletedAt == nil {
			return o.Content
		}
	}
	t.Fatal("mirror observation not found in destination store")
	return ""
}

var oddMirrorSizes = []struct {
	name string
	size int
}{
	{"120k", 120_000},
	{"near-document-limit", store.DefaultDocumentMaxLength},
}

func TestODDMirrorReplicatesThroughGitSyncChunks(t *testing.T) {
	for _, tc := range oddMirrorSizes {
		t.Run(tc.name, func(t *testing.T) {
			content := oddMirrorContent(tc.size)
			src := newTestStore(t)
			seedOddMirror(t, src, content)

			syncDir := filepath.Join(t.TempDir(), ".engram")
			res, err := New(src, syncDir).Export("alice", "proj-a")
			if err != nil || res.IsEmpty {
				t.Fatalf("export: %+v %v", res, err)
			}
			dst := newTestStore(t)
			if _, err := New(dst, syncDir).Import(); err != nil {
				t.Fatalf("import: %v", err)
			}
			if got := mirrorContentIn(t, dst); got != content {
				t.Fatalf("git sync changed the mirror: got %d bytes, want %d", len(got), len(content))
			}
		})
	}
}

func TestODDMirrorReplicatesThroughCloudExportChunks(t *testing.T) {
	for _, tc := range oddMirrorSizes {
		t.Run(tc.name, func(t *testing.T) {
			content := oddMirrorContent(tc.size)
			src := newTestStore(t)
			seedOddMirror(t, src, content)

			transport := newFakeCloudTransport()
			res, err := NewCloudWithTransport(src, transport, "proj-a").Export("alice", "proj-a")
			if err != nil || res.IsEmpty {
				t.Fatalf("cloud export: %+v %v", res, err)
			}
			// The cloud server rejects a chunk push above its body limit (8 MiB by
			// default), both raw and after decompression.
			const defaultCloudPushBody = 8 * 1024 * 1024
			for id, data := range transport.chunks {
				if len(data) > defaultCloudPushBody {
					t.Fatalf("chunk %s is %d bytes, above the default cloud push limit %d", id, len(data), defaultCloudPushBody)
				}
			}
			dst := newTestStore(t)
			if err := dst.EnrollProject("proj-a"); err != nil {
				t.Fatalf("enroll dst: %v", err)
			}
			if _, err := NewCloudWithTransport(dst, transport, "proj-a").Import(); err != nil {
				t.Fatalf("cloud import: %v", err)
			}
			if got := mirrorContentIn(t, dst); got != content {
				t.Fatalf("cloud chunk path changed the mirror: got %d bytes, want %d", len(got), len(content))
			}
		})
	}
}

// Cloud pull applies the journal mutations the source produced (the same
// payloads autosync pushes); the destination must end with identical bytes.
func TestODDMirrorReplicatesThroughPulledMutations(t *testing.T) {
	for _, tc := range oddMirrorSizes {
		t.Run(tc.name, func(t *testing.T) {
			content := oddMirrorContent(tc.size)
			src := newTestStore(t)
			seedOddMirror(t, src, content)
			pending, err := src.ListPendingSyncMutations(store.DefaultSyncTargetKey, 1000)
			if err != nil || len(pending) == 0 {
				t.Fatalf("pending mutations: %d %v", len(pending), err)
			}
			dst := newTestStore(t)
			for _, m := range pending {
				if err := dst.ApplyPulledMutation(store.DefaultSyncTargetKey, m); err != nil {
					t.Fatalf("apply seq %d (%s): %v", m.Seq, m.Entity, err)
				}
			}
			if got := mirrorContentIn(t, dst); got != content {
				t.Fatalf("pulled mutation path changed the mirror: got %d bytes, want %d", len(got), len(content))
			}
		})
	}
}

// Quote- and newline-heavy text is the realistic JSON worst case (every quote
// is escaped in the observation and again in the mutation payload string). A
// full-size mirror must still fit the default 8 MiB cloud push body.
func TestODDMirrorEscapeHeavyChunkStaysWithinDefaultPushBody(t *testing.T) {
	for name, content := range map[string]string{
		"quotes":   strings.Repeat("\"", store.DefaultDocumentMaxLength-1) + "x",
		"newlines": strings.Repeat("a\n", (store.DefaultDocumentMaxLength-2)/2) + "x",
	} {
		t.Run(name, func(t *testing.T) {
			src := newTestStore(t)
			seedOddMirror(t, src, content)
			transport := newFakeCloudTransport()
			if _, err := NewCloudWithTransport(src, transport, "proj-a").Export("alice", "proj-a"); err != nil {
				t.Fatalf("cloud export: %v", err)
			}
			for id, data := range transport.chunks {
				if len(data) > 8*1024*1024 {
					t.Fatalf("chunk %s is %d bytes, above the 8 MiB default push limit", id, len(data))
				}
			}
			dst := newTestStore(t)
			if err := dst.EnrollProject("proj-a"); err != nil {
				t.Fatal(err)
			}
			if _, err := NewCloudWithTransport(dst, transport, "proj-a").Import(); err != nil {
				t.Fatalf("cloud import: %v", err)
			}
			if got := mirrorContentIn(t, dst); got != content {
				t.Fatalf("mirror changed: got %d bytes, want %d", len(got), len(content))
			}
		})
	}
}
