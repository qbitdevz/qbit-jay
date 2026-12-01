package store

import (
	"fmt"
	"testing"
)

// rankFixture builds a deterministic project ("alpha") with fixed timestamps so
// rendered context can be compared byte for byte. Layout:
//
//   - 30 unpinned observations "obs-01".."obs-30" (obs-30 newest), none relevant
//     to any signal, every 10th one with a topic key;
//   - one pinned observation;
//   - sessions: "rk-main" (observations), "rk-summary" (summary only) and two
//     empty ones ("rk-empty-1", "rk-empty-2": no observations, no summary);
//   - three prompts.
func rankFixture(t *testing.T) *Store {
	t.Helper()
	t.Setenv("QBIT_JAY_TIMEZONE", "UTC")
	t.Setenv("ENGRAM_TIMEZONE", "UTC")
	s := newTestStore(t)
	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.db.Exec(q, args...); err != nil {
			t.Fatalf("fixture %q: %v", q, err)
		}
	}
	mustExec(`INSERT INTO sessions(id,project,directory,started_at) VALUES('rk-main','alpha','','2026-01-01 08:00:00')`)
	mustExec(`INSERT INTO sessions(id,project,directory,started_at,summary) VALUES('rk-summary','alpha','','2026-01-02 08:00:00','shipped the thing')`)
	mustExec(`INSERT INTO sessions(id,project,directory,started_at) VALUES('rk-empty-1','alpha','','2026-01-03 08:00:00')`)
	mustExec(`INSERT INTO sessions(id,project,directory,started_at) VALUES('rk-empty-2','alpha','','2026-01-04 08:00:00')`)
	for i := 1; i <= 30; i++ {
		topic := any(nil)
		if i%10 == 0 {
			topic = fmt.Sprintf("misc/topic-%02d", i)
		}
		mustExec(`INSERT INTO observations(session_id,type,title,content,project,scope,topic_key,created_at,updated_at)
			VALUES('rk-main','decision',?,?,'alpha','project',?,?,?)`,
			fmt.Sprintf("obs-%02d", i), fmt.Sprintf("body of observation %02d with some padding text", i), topic,
			fmt.Sprintf("2026-02-01 10:%02d:00", i), fmt.Sprintf("2026-02-01 10:%02d:00", i))
	}
	mustExec(`INSERT INTO observations(session_id,type,title,content,project,scope,pinned,created_at,updated_at)
		VALUES('rk-main','decision','pinned-rule','always do the pinned thing','alpha','project',1,'2026-01-15 09:00:00','2026-01-15 09:00:00')`)
	for i, c := range []string{"first prompt", "second prompt", "third prompt"} {
		mustExec(`INSERT INTO user_prompts(session_id,content,project,created_at) VALUES('rk-main',?,'alpha',?)`, c, fmt.Sprintf("2026-02-01 09:0%d:00", i))
	}
	return s
}
