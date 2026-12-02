package store

import (
	"context"
	"fmt"
	"testing"
)

// M4.1 (A) must not make a match_mode=any query lose a result it had in its
// top 5. legacySearchIDs is the search before (A): the query as written, the
// LIKE fallback when a word has under three letters, FTS5 OR otherwise.
func legacySearchIDs(t *testing.T, s *Store, query, project, mode string, limit int) []int64 {
	t.Helper()
	opts := SearchOptions{Project: project, MatchMode: mode}
	opts.Project, _ = NormalizeProject(opts.Project)
	var sqlQ string
	var args []any
	switch {
	case hasShortFTSTerm(query):
		sqlQ, args = buildSearchPreviewLIKEQuery(query, opts, limit)
	case mode == "any":
		sqlQ, args = buildSearchPreviewFTSQuery(sanitizeFTSCandidates(query), opts, limit)
	default:
		sqlQ, args = buildSearchPreviewFTSQuery(sanitizeFTS(query), opts, limit)
	}
	rows, err := s.db.Query(sqlQ, args...)
	if err != nil {
		t.Fatalf("legacy search %q: %v", query, err)
	}
	defer func() { _ = rows.Close() }()
	var ids []int64
	for rows.Next() {
		var r SearchPreviewResult
		if err := scanSearchPreviewRow(rows, &r, true); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, r.ID)
	}
	return ids
}

func assertNoTop5Loss(t *testing.T, s *Store, query, mode string) {
	t.Helper()
	before := legacySearchIDs(t, s, query, "demo", mode, 10)
	res, err := s.SearchPreviewsContext(context.Background(), query, SearchOptions{Project: "demo", Limit: 10, MatchMode: mode})
	if err != nil {
		t.Fatalf("search %q: %v", query, err)
	}
	after := map[int64]int{}
	for i, r := range res {
		after[r.ID] = i + 1
	}
	for i, id := range before {
		if i >= 5 {
			break
		}
		if rank := after[id]; rank == 0 || rank > 5 {
			t.Errorf("%s %q: result #%d (rank %d before) is at rank %d now (0 = gone)", mode, query, id, i+1, rank)
		}
	}
}

// The two queries of the second held-out set that lost their top-5 result in
// any mode, reduced to the mechanism.
//
//	"decisión sobre CORS en el pipeline de analítica": the short word "en" sent
//	the query to the recency-ordered LIKE scan, where the newest memory is
//	rank 1; without the function words it is an FTS5 query ranked by bm25.
//	"preferimos Nginx para restablecer contraseñas": no short word, but "para"
//	was one of the OR terms and gave the memory that has it its rank.
func newAnyFixture(t *testing.T) (*Store, func(title, content string)) {
	t.Helper()
	s := newTestStore(t)
	if err := s.CreateSession("s-any", "demo", "/tmp"); err != nil {
		t.Fatal(err)
	}
	return s, func(title, content string) {
		if _, err := s.AddObservation(AddObservationParams{SessionID: "s-any", Type: "decision", Title: title, Content: content, Project: "demo", Scope: "project"}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSearchAnyModeKeepsTheTop5WhenAShortWordChangedThePath(t *testing.T) {
	s, add := newAnyFixture(t)
	for i := 0; i < 8; i++ {
		add(fmt.Sprintf("Decisión CORS pipeline analítica %d", i), "decisión sobre CORS del pipeline de analítica")
	}
	add("Notas del pipeline en producción", "pipeline") // newest: rank 1 on the LIKE scan
	assertNoTop5Loss(t, s, "decisión sobre CORS en el pipeline de analítica", "any")
}

func TestSearchAnyModeKeepsTheTop5WhenAFunctionWordWasATerm(t *testing.T) {
	s, add := newAnyFixture(t)
	for i := 0; i < 8; i++ {
		add(fmt.Sprintf("Nginx restablecer contraseñas %d", i), "nginx restablecer contraseñas flujo de usuario")
	}
	add("Nginx para proxy", "balanceador nginx y para") // ranks in the top 5 only through "para"
	assertNoTop5Loss(t, s, "preferimos Nginx para restablecer contraseñas", "any")
}

func TestSearchAllModeKeepsTheTop5OfTheQueryAsWritten(t *testing.T) {
	s := newTestStore(t)
	seedM41Fixture(t, s)
	for _, q := range []string{"what is the exponential backoff", "exponential backoff", "reintentos con espera exponencial en el índice de búsqueda", "the go db pool"} {
		assertNoTop5Loss(t, s, q, "all")
	}
}
