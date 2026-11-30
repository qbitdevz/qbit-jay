package store

import (
	"errors"
	"strings"
	"testing"
)

const docTopic = "odd/demo/tasks"

func docMirror(n int) string {
	var b strings.Builder
	for i := 0; b.Len() < n; i++ {
		b.WriteString("- [x] T")
		b.WriteString(strings.Repeat("é", i%3+1))
		b.WriteString(" done\n")
	}
	return b.String()[:n-1] + "x"
}

func validMirror(n int) string {
	s := docMirror(n)
	for len(s) > 0 && !isValidUTF8Tail(s) {
		s = s[:len(s)-1]
	}
	return s
}

func isValidUTF8Tail(s string) bool {
	return strings.ToValidUTF8(s, "\uFFFD") == s
}

func newDocStore(t *testing.T) *Store {
	t.Helper()
	s := newTestStore(t)
	if err := s.CreateSession("s1", "demo", t.TempDir()); err != nil {
		t.Fatalf("create session: %v", err)
	}
	return s
}

func addDoc(s *Store, topic, content string) (int64, error) {
	return s.AddObservation(AddObservationParams{SessionID: "s1", Type: "architecture", Title: "ODD mirror", Content: content, Project: "demo", Scope: "project", TopicKey: topic})
}

func TestDocumentTopicRoundTripsLargeContent(t *testing.T) {
	s := newDocStore(t)
	content := validMirror(120_000)
	id, err := addDoc(s, docTopic, content)
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	got, err := s.GetObservation(id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Content != content {
		t.Fatalf("content changed: got %d bytes, want %d", len(got.Content), len(content))
	}

	// Upsert by topic_key keeps the full content and records a revision.
	updated := validMirror(130_000)
	id2, err := addDoc(s, docTopic, updated)
	if err != nil || id2 != id {
		t.Fatalf("upsert id=%d err=%v, want id %d", id2, err, id)
	}
	got, _ = s.GetObservation(id)
	if got.Content != updated {
		t.Fatalf("upsert content changed: %d bytes", len(got.Content))
	}
	versions, err := s.GetObservationVersions(id)
	if err != nil {
		t.Fatal(err)
	}
	if len(versions) != 1 || versions[0].Content != content {
		t.Fatalf("revision must hold the prior full content, got %d versions", len(versions))
	}

	// mem_update path.
	next := validMirror(140_000)
	if _, err := s.UpdateObservation(id, UpdateObservationParams{Content: &next}); err != nil {
		t.Fatalf("update: %v", err)
	}
	got, _ = s.GetObservation(id)
	if got.Content != next {
		t.Fatal("update content changed")
	}

	// find/replace on a document above the ordinary limit.
	find, repl := "T", "TT"
	if _, err := s.UpdateObservation(id, UpdateObservationParams{Find: &find, Replace: &repl}); err != nil {
		t.Fatalf("find/replace: %v", err)
	}
}

func TestDocumentTopicAboveHardLimitIsRejectedAndNothingChanges(t *testing.T) {
	s := newDocStore(t)
	orig := validMirror(120_000)
	id, err := addDoc(s, docTopic, orig)
	if err != nil {
		t.Fatal(err)
	}
	obsBefore, _ := s.AllObservations("demo", "", 100)
	huge := strings.Repeat("a", 1_000_001)

	_, err = addDoc(s, docTopic, huge)
	var tooLarge *ObservationTooLargeError
	if !errors.Is(err, ErrObservationTooLarge) || !errors.As(err, &tooLarge) {
		t.Fatalf("upsert err = %v, want ObservationTooLargeError", err)
	}
	want := `document observation too large: content is 1000001 bytes, the limit for topic_key "odd/demo/tasks" is 1000000 bytes (QBIT_JAY_DOCUMENT_MAX_LENGTH); nothing was saved`
	if err.Error() != want {
		t.Fatalf("error text = %q\nwant %q", err.Error(), want)
	}
	if _, err := addDoc(s, "odd/other/tasks", huge); !errors.Is(err, ErrObservationTooLarge) {
		t.Fatalf("new insert err = %v", err)
	}
	if _, err := s.UpdateObservation(id, UpdateObservationParams{Content: &huge}); !errors.Is(err, ErrObservationTooLarge) {
		t.Fatalf("update err = %v", err)
	}

	got, _ := s.GetObservation(id)
	if got.Content != orig {
		t.Fatal("stored content changed after rejected writes")
	}
	versions, _ := s.GetObservationVersions(id)
	if len(versions) != 0 {
		t.Fatalf("revision count = %d, want 0", len(versions))
	}
	obsAfter, _ := s.AllObservations("demo", "", 100)
	if len(obsAfter) != len(obsBefore) {
		t.Fatalf("observation count %d -> %d", len(obsBefore), len(obsAfter))
	}

	// Exactly at the limit is accepted.
	if _, err := addDoc(s, "odd/edge/tasks", strings.Repeat("a", 1_000_000)); err != nil {
		t.Fatalf("exact limit: %v", err)
	}
}

func TestNonDocumentTopicKeepsUpstreamTruncation(t *testing.T) {
	s := newDocStore(t)
	content := strings.Repeat("a", 120_000)
	for _, topic := range []string{"", "architecture/auth", "odd/demo/other", "odd/a/b/tasks"} {
		id, err := addDoc(s, topic, content)
		if err != nil {
			t.Fatalf("topic %q: %v", topic, err)
		}
		got, _ := s.GetObservation(id)
		if want := strings.Repeat("a", 50_000) + "... [truncated]"; got.Content != want {
			t.Fatalf("topic %q: stored %d bytes, want upstream truncation", topic, len(got.Content))
		}
	}
	// Moving a normal observation onto a document topic via update lifts the limit.
	id, _ := addDoc(s, "plain", "x")
	topic := docTopic
	big := validMirror(120_000)
	if _, err := s.UpdateObservation(id, UpdateObservationParams{TopicKey: &topic, Content: &big}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetObservation(id); got.Content != big {
		t.Fatal("content moved to a document topic must not be truncated")
	}
}

func TestDocumentLimitConfig(t *testing.T) {
	cfg := mustDefaultConfig(t)
	cfg.DataDir = t.TempDir()
	cfg.DocumentTopicPatterns = []string{"notes/*", " odd/*/tasks "}
	cfg.DocumentMaxLength = 200_000
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	_ = s.CreateSession("s1", "demo", t.TempDir())
	if _, err := addDoc(s, "notes/x", strings.Repeat("a", 200_001)); !errors.Is(err, ErrObservationTooLarge) {
		t.Fatalf("custom pattern/limit not applied: %v", err)
	}
	if _, err := addDoc(s, docTopic, strings.Repeat("a", 200_000)); err != nil {
		t.Fatalf("trimmed pattern should match: %v", err)
	}

	// A limit at or below the ordinary one disables the feature (upstream behavior).
	off := cfg
	off.DataDir = t.TempDir()
	off.DocumentMaxLength = 0
	s2, err := New(off)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s2.Close() })
	_ = s2.CreateSession("s1", "demo", t.TempDir())
	id, err := addDoc(s2, docTopic, strings.Repeat("a", 60_000))
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := s2.GetObservation(id); !strings.HasSuffix(got.Content, "... [truncated]") {
		t.Fatal("disabled document limit must keep truncating")
	}
}

// S3: context and search previews keep their size for a large mirror.
func TestDocumentMirrorPreviewsKeepTheirSize(t *testing.T) {
	mirror := validMirror(120_000)
	render := func(cfgMut func(*Config)) string {
		cfg := mustDefaultConfig(t)
		cfg.DataDir = t.TempDir()
		cfgMut(&cfg)
		s, err := New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		_ = s.CreateSession("s1", "demo", t.TempDir())
		if _, err := addDoc(s, docTopic, mirror); err != nil {
			t.Fatal(err)
		}
		out, err := s.FormatContext("demo", "project")
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	withDoc := render(func(*Config) {})
	// Baseline: the same data in a store where the feature is off (stored cut
	// at 50,000 bytes, as before this change).
	before := render(func(c *Config) { c.DocumentMaxLength = 0 })

	if len(withDoc) != len(before) {
		t.Fatalf("FormatContext size changed: %d -> %d", len(before), len(withDoc))
	}
	if len(withDoc) > 2_000 {
		t.Fatalf("context for one mirror is %d bytes; previews must stay bounded", len(withDoc))
	}
	t.Logf("context bytes: %d (unchanged)", len(withDoc))
}

// L6: moving a document to a topic_key with a lower limit, without new content,
// is rejected with the same explicit error when the content exceeds that limit.
func TestUpdateTopicKeyFromDocumentToPlainRejectedWhenContentTooLarge(t *testing.T) {
	s := newDocStore(t)
	content := validMirror(120_000)
	id, err := addDoc(s, docTopic, content)
	if err != nil {
		t.Fatal(err)
	}
	plain := "architecture/plain"
	_, err = s.UpdateObservation(id, UpdateObservationParams{TopicKey: &plain})
	var tooLarge *ObservationTooLargeError
	if !errors.As(err, &tooLarge) || !errors.Is(err, ErrObservationTooLarge) {
		t.Fatalf("err = %v, want ObservationTooLargeError", err)
	}
	if tooLarge.Bytes != len(content) || tooLarge.LimitBytes != 50_000 {
		t.Fatalf("error = %+v, want %d bytes against limit 50000", tooLarge, len(content))
	}
	after, _ := s.GetObservation(id)
	if after.Content != content || after.TopicKey == nil || *after.TopicKey != docTopic || after.RevisionCount != 1 {
		t.Fatalf("rejected update changed the row: topic=%v rev=%d", after.TopicKey, after.RevisionCount)
	}
}

func TestUpdateTopicKeyFromDocumentToPlainAllowedWhenContentFits(t *testing.T) {
	s := newDocStore(t)
	id, err := addDoc(s, docTopic, validMirror(40_000))
	if err != nil {
		t.Fatal(err)
	}
	plain := "architecture/plain"
	if _, err := s.UpdateObservation(id, UpdateObservationParams{TopicKey: &plain}); err != nil {
		t.Fatalf("update: %v", err)
	}
	// Document to document and plain to document stay allowed with large content.
	big, err := addDoc(s, docTopic+"2", validMirror(120_000))
	if err != nil {
		t.Fatal(err)
	}
	other := "odd/other/tasks"
	if _, err := s.UpdateObservation(big, UpdateObservationParams{TopicKey: &other}); err != nil {
		t.Fatalf("document to document: %v", err)
	}
}
