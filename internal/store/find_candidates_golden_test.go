package store

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// This file pins the conflict-candidate contract of FindCandidates (M11 T5).
// It builds deterministic corpora and records, for many inputs, exactly which
// candidates come back, in order, with their BM25 score, and which pending
// relations the insert mode leaves behind. The recorded text lives in
// testdata/find_candidates_golden.txt. A change to FindCandidates that alters
// any candidate, its order, its score or the relations written fails here.
//
// Regenerate only on purpose, after deciding that the contract changed:
//
//	QBIT_JAY_UPDATE_GOLDEN=1 go test ./internal/store -run TestFindCandidatesGolden
const findCandidatesGoldenFile = "testdata/find_candidates_golden.txt"

var (
	goldenEnglish = []string{
		"auth token storage", "database migration", "cache invalidation", "browser keyboard shortcuts",
		"deploy pipeline", "retry policy", "search ranking", "file watcher", "session cleanup",
		"payment webhook", "C++ build flags", "C# nullable context", "backup retention", "rate limiter",
	}
	goldenSpanish = []string{
		"almacenamiento de tokens de autenticación", "migración de base de datos", "invalidación de caché",
		"atajos de teclado del navegador", "tubería de despliegue", "política de reintentos",
		"ranking de búsqueda", "limpieza de sesiones", "webhook de pagos", "decisión de área",
		"retención de copias", "límite de peticiones",
	}
	goldenEnglishPrefixes = []string{"Fix", "Add", "Update", "Switched to", "Use", "Implement", "Decision about", "The", "Why we changed"}
	goldenSpanishPrefixes = []string{"Corrección de", "Se añadió", "Actualizar", "Usar", "Decisión sobre", "Por qué cambiamos"}
	goldenTopicKeys       = []string{
		"architecture/auth-model", "architecture/storage", "decision/cache", "bug/watcher", "config/deploy",
		"policy/retries", "policy/shared", "search/ranking", "docs/spanish", "perf/limiter",
	}
	goldenTypes    = []string{"decision", "bugfix", "discovery", "pattern", "config"}
	goldenProjects = []string{"alpha", "beta", "gamma", "delta-es"}
	goldenScopes   = []string{"project", "project", "personal"}
)

type goldenCorpus struct {
	s     *Store
	rng   *rand.Rand
	ids   []int64 // every row ever added (including soft-deleted ones)
	live  []int64 // ids not soft-deleted
	title map[int64]string
	seq   int
}

func (c *goldenCorpus) pickSubject() string {
	if c.rng.Intn(2) == 0 {
		return goldenEnglish[c.rng.Intn(len(goldenEnglish))]
	}
	return goldenSpanish[c.rng.Intn(len(goldenSpanish))]
}

func (c *goldenCorpus) freshTitle() string {
	if c.rng.Intn(2) == 0 {
		return goldenEnglishPrefixes[c.rng.Intn(len(goldenEnglishPrefixes))] + " " + goldenEnglish[c.rng.Intn(len(goldenEnglish))]
	}
	return goldenSpanishPrefixes[c.rng.Intn(len(goldenSpanishPrefixes))] + " " + goldenSpanish[c.rng.Intn(len(goldenSpanish))]
}

// nearDuplicate mutates the title of an earlier row: case, accents, an extra
// word, a swapped prefix, or the words reordered.
func (c *goldenCorpus) nearDuplicate(base string) string {
	switch c.rng.Intn(5) {
	case 0:
		return strings.ToUpper(base)
	case 1:
		return strings.NewReplacer("á", "a", "é", "e", "í", "i", "ó", "o", "ú", "u").Replace(base)
	case 2:
		return base + " " + []string{"again", "revisited", "otra vez", "v2"}[c.rng.Intn(4)]
	case 3:
		words := strings.Fields(base)
		c.rng.Shuffle(len(words), func(i, j int) { words[i], words[j] = words[j], words[i] })
		return strings.Join(words, " ")
	default:
		return strings.Replace(base, strings.Fields(base)[0], goldenEnglishPrefixes[c.rng.Intn(len(goldenEnglishPrefixes))], 1)
	}
}

func (c *goldenCorpus) add(t testing.TB, sessions map[string]bool) int64 {
	t.Helper()
	c.seq++
	project := goldenProjects[c.rng.Intn(len(goldenProjects))]
	scope := goldenScopes[c.rng.Intn(len(goldenScopes))]
	title := c.freshTitle()
	if len(c.ids) > 0 && c.rng.Intn(4) == 0 {
		title = c.nearDuplicate(c.title[c.ids[c.rng.Intn(len(c.ids))]])
	}
	topic := ""
	if c.rng.Intn(4) == 0 {
		topic = goldenTopicKeys[c.rng.Intn(len(goldenTopicKeys))]
	}
	// Incidental content matches: the body names two unrelated subjects, so the
	// FTS query matches rows whose title is not related to the source.
	content := fmt.Sprintf("Row %d: %s. Related notes: %s; %s.", c.seq, title, c.pickSubject(), c.pickSubject())
	session := "ses-gold-" + project
	if !sessions[session] {
		if err := c.s.CreateSession(session, project, "/tmp/gold"); err != nil {
			t.Fatalf("CreateSession(%s): %v", session, err)
		}
		sessions[session] = true
	}
	id, err := c.s.AddObservation(AddObservationParams{
		SessionID: session, Type: goldenTypes[c.rng.Intn(len(goldenTypes))],
		Title: title, Content: content, Project: project, Scope: scope, TopicKey: topic,
	})
	if err != nil {
		t.Fatalf("AddObservation(%q): %v", title, err)
	}
	if _, known := c.title[id]; !known {
		c.ids = append(c.ids, id)
	}
	c.title[id] = title
	return id
}

func goldenScore(v float64) string { return strconv.FormatFloat(v, 'g', 12, 64) }

func goldenFormat(cands []Candidate, err error) string {
	var b strings.Builder
	for i, c := range cands {
		if i > 0 {
			b.WriteString(" ")
		}
		topic := "-"
		if c.TopicKey != nil {
			topic = *c.TopicKey
		}
		fmt.Fprintf(&b, "%d{%s|%s|%s|%s}", c.ID, goldenScore(c.Score), c.Type, topic, strings.ReplaceAll(c.Title, " ", "_"))
	}
	if err != nil {
		fmt.Fprintf(&b, " ERR=%v", err)
	}
	if len(cands) == 0 && err == nil {
		return "(none)"
	}
	return b.String()
}

// goldenRelations lists every memory_relations row as source>target:status with
// the observation ids, so the insert side effects are pinned without the random
// relation sync ids.
func goldenRelations(t *testing.T, s *Store) []string {
	t.Helper()
	rows, err := s.db.Query(`
		SELECT ifnull(src.id,0), ifnull(tgt.id,0), r.judgment_status, r.relation
		FROM memory_relations r
		LEFT JOIN observations src ON src.sync_id = r.source_id
		LEFT JOIN observations tgt ON tgt.sync_id = r.target_id`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var src, tgt int64
		var status, relation string
		if err := rows.Scan(&src, &tgt, &status, &relation); err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprintf("%d>%d:%s:%s", src, tgt, status, relation))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

func buildGoldenSection(t *testing.T, size int) string {
	t.Helper()
	s := newTestStore(t)
	c := &goldenCorpus{s: s, rng: rand.New(rand.NewSource(int64(7000 + size))), title: map[int64]string{}}
	sessions := map[string]bool{}
	for i := 0; i < size; i++ {
		c.add(t, sessions)
	}
	// Soft-delete about 8 % of the rows: they must never come back.
	deleted := map[int64]bool{}
	for _, id := range c.ids {
		if c.rng.Intn(100) < 8 {
			if err := s.DeleteObservation(id, false); err != nil {
				t.Fatalf("DeleteObservation(%d): %v", id, err)
			}
			deleted[id] = true
		}
	}
	for _, id := range c.ids {
		if !deleted[id] {
			c.live = append(c.live, id)
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "## corpus size=%d rows=%d live=%d\n", size, len(c.ids), len(c.live))

	// Seed judged and pending relations so the exclusion is exercised: judge the
	// first candidate of a few sources, leave the next sources pending.
	for n, i := 0, 0; n < 8 && i < len(c.live); i += max(1, len(c.live)/12) {
		src := c.live[i]
		cands, err := s.FindCandidates(src, CandidateOptions{Limit: 2})
		if err != nil {
			t.Fatalf("seed FindCandidates(%d): %v", src, err)
		}
		if n%2 == 0 && len(cands) > 0 {
			if _, err := s.JudgeRelation(JudgeRelationParams{
				JudgmentID: cands[0].JudgmentID, Relation: "related", MarkedByActor: "user", MarkedByKind: "human",
			}); err != nil {
				t.Fatalf("seed JudgeRelation: %v", err)
			}
		}
		n++
	}
	fmt.Fprintf(&b, "# seeded relations: %s\n", strings.Join(goldenRelations(t, s), ","))

	// Static matrix: SkipInsert keeps the corpus unchanged between queries.
	floor := -0.000001
	maxRank := -0.000001
	step := max(1, len(c.live)/40)
	for i := 0; i < len(c.live); i += step {
		src := c.live[i]
		title := c.title[src]
		matrix := []struct {
			name string
			opts CandidateOptions
		}{
			{"broad", CandidateOptions{SkipInsert: true}},
			{"broad-limit50", CandidateOptions{SkipInsert: true, Limit: 50}},
			{"save", CandidateOptions{SkipInsert: true, RequireSaveRelevance: true}},
			{"save-limit10", CandidateOptions{SkipInsert: true, RequireSaveRelevance: true, Limit: 10}},
			{"save-floor", CandidateOptions{SkipInsert: true, RequireSaveRelevance: true, Limit: 10, BM25Floor: &floor}},
			{"save-maxrank", CandidateOptions{SkipInsert: true, RequireSaveRelevance: true, Limit: 10, BM25MaxRank: &maxRank}},
			{"save-query-es", CandidateOptions{SkipInsert: true, RequireSaveRelevance: true, Limit: 10, Query: "política de reintentos de despliegue"}},
			{"save-query-en", CandidateOptions{SkipInsert: true, RequireSaveRelevance: true, Limit: 10, Query: "the auth token storage"}},
			{"save-project-beta", CandidateOptions{SkipInsert: true, RequireSaveRelevance: true, Limit: 10, Project: "beta", Scope: "project"}},
			{"save-personal", CandidateOptions{SkipInsert: true, RequireSaveRelevance: true, Limit: 10, Scope: "personal"}},
			{"save-noproject", CandidateOptions{SkipInsert: true, RequireSaveRelevance: true, Limit: 10, Project: "none-such"}},
		}
		for _, m := range matrix {
			var timings CandidateTimings
			m.opts.Timings = &timings
			cands, err := s.FindCandidates(src, m.opts)
			fmt.Fprintf(&b, "q src=%d %s title=%q rows=%d => %s\n", src, m.name, title, timings.RowsRead, goldenFormat(cands, err))
		}
	}

	// Insert stream: each new save is followed by detection exactly as the MCP
	// save handler does it (project and scope of the save, relevance on).
	for i := 0; i < 24; i++ {
		id := c.add(t, sessions)
		var project, scope string
		if err := s.db.QueryRow(`SELECT ifnull(project,''), scope FROM observations WHERE id = ?`, id).Scan(&project, &scope); err != nil {
			t.Fatal(err)
		}
		cands, err := s.FindCandidates(id, CandidateOptions{Project: project, Scope: scope, RequireSaveRelevance: true})
		fmt.Fprintf(&b, "save id=%d project=%q scope=%s title=%q => %s\n", id, project, scope, c.title[id], goldenFormat(cands, err))
		// The same save again: the pending pairs now exist, so nothing new.
		again, err := s.FindCandidates(id, CandidateOptions{Project: project, Scope: scope, RequireSaveRelevance: true})
		fmt.Fprintf(&b, "  again => %s\n", goldenFormat(again, err))
	}
	fmt.Fprintf(&b, "# final relations: %s\n", strings.Join(goldenRelations(t, s), ","))
	return b.String()
}

func TestFindCandidatesGolden(t *testing.T) {
	var out strings.Builder
	for _, size := range []int{40, 300, 1500} {
		out.WriteString(buildGoldenSection(t, size))
	}
	got := out.String()
	path := filepath.FromSlash(findCandidatesGoldenFile)
	if os.Getenv("QBIT_JAY_UPDATE_GOLDEN") == "1" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote %s (%d bytes)", path, len(got))
		return
	}
	wantBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden: %v", err)
	}
	want := strings.ReplaceAll(string(wantBytes), "\r\n", "\n")
	if got == want {
		return
	}
	gotLines, wantLines := strings.Split(got, "\n"), strings.Split(want, "\n")
	for i := 0; i < len(gotLines) && i < len(wantLines); i++ {
		if gotLines[i] != wantLines[i] {
			t.Fatalf("FindCandidates results changed at line %d:\n got: %s\nwant: %s", i+1, gotLines[i], wantLines[i])
		}
	}
	t.Fatalf("FindCandidates results changed: %d lines, golden has %d", len(gotLines), len(wantLines))
}
