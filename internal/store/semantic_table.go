package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// The side table of the vectors (M4, L9): its schema, the counts read from it,
// and the worker's housekeeping of it. See the comment of semantic.go.

// semanticVectorsDDL creates the side table; it is the whole schema change of
// the feature, applied by the worker and nowhere else.
const semanticVectorsDDL = `CREATE TABLE IF NOT EXISTS semantic_vectors (
	observation_id    INTEGER PRIMARY KEY,
	model             TEXT NOT NULL,
	source_updated_at TEXT,
	vector            BLOB NOT NULL
)`

// semanticLockWaits are the pauses before each retry of the CREATE TABLE when the
// database is locked (a variable so that tests can shorten them).
var semanticLockWaits = []time.Duration{50 * time.Millisecond, 100 * time.Millisecond, 200 * time.Millisecond, 400 * time.Millisecond, 800 * time.Millisecond}

func isNoVectorTable(err error) bool {
	return err != nil && strings.Contains(err.Error(), "no such table: semantic_vectors")
}

// SemanticCounts reports how many live memories hold a fresh vector of the
// given model (the model equal and source_updated_at equal to updated_at) out
// of how many live memories there are. With no side table none does.
func (s *Store) SemanticCounts(ctx context.Context, modelID string) (fresh, live int, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT
		COALESCE(SUM(CASE WHEN v.observation_id IS NOT NULL AND v.model = ? AND v.source_updated_at IS o.updated_at THEN 1 ELSE 0 END), 0),
		COUNT(*) FROM observations o LEFT JOIN semantic_vectors v ON v.observation_id = o.id WHERE o.deleted_at IS NULL`, modelID).Scan(&fresh, &live)
	if isNoVectorTable(err) {
		err = s.db.QueryRowContext(ctx, `SELECT 0, COUNT(*) FROM observations WHERE deleted_at IS NULL`).Scan(&fresh, &live)
	}
	return fresh, live, err
}

// housekeeping prepares and tidies the side table before a pass: creates it,
// moves the vectors T5 wrote into the reserved columns, and drops the vectors
// of memories that are deleted or gone (a soft delete keeps the row, so there
// is no foreign key to do it). It reports false when a step failed for a reason
// a later pass may not hit.
func (r *semanticRuntime) housekeeping(conn *sql.Conn) bool {
	if semanticHook != nil {
		semanticHook("housekeeping")
	}
	fail := func(what string, err error) bool {
		if r.ctx.Err() == nil {
			r.s.tierLog.recordAs("semantic search", fmt.Errorf("%s: %w", what, err))
		}
		return false
	}
	// The first statement is a schema change: another process may hold the write
	// lock for a while, so wait it out with a short backoff before giving up the
	// pass (the loop then tries again after the retry delay).
	var err error
	for _, wait := range append([]time.Duration{0}, semanticLockWaits...) {
		if !sleepCtx(r.ctx, wait) {
			return false
		}
		if _, err = conn.ExecContext(r.ctx, semanticVectorsDDL); err == nil || !isRetryableSQLiteLockError(err) {
			break
		}
	}
	if err != nil {
		return fail("creating the vector table", err)
	}
	if err := r.migrateReservedColumns(conn); err != nil {
		return fail("moving T5 vectors", err)
	}
	if _, err := conn.ExecContext(r.ctx, `DELETE FROM semantic_vectors WHERE observation_id IN (
		SELECT v.observation_id FROM semantic_vectors v LEFT JOIN observations o ON o.id = v.observation_id
		WHERE o.id IS NULL OR o.deleted_at IS NOT NULL LIMIT 500)`); err != nil {
		return fail("dropping vectors of deleted memories", err)
	}
	return true
}

// migrateReservedColumns moves the vectors this feature wrote in T5
// (embedding_model starting with "qbit:") from the columns of `observations` to
// the side table, in batches. Each batch is one transaction that copies and then
// empties the three columns, so a crash leaves the old state or the new one.
// Values of any other tool are not touched.
func (r *semanticRuntime) migrateReservedColumns(conn *sql.Conn) error {
	// substr, not LIKE: LIKE is case-insensitive and would take another tool's "Qbit:...".
	const pick = `SELECT id FROM observations WHERE substr(embedding_model, 1, 5) = 'qbit:' ORDER BY id LIMIT 200`
	for r.ctx.Err() == nil {
		tx, err := conn.BeginTx(r.ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(r.ctx, `INSERT OR IGNORE INTO semantic_vectors(observation_id, model, source_updated_at, vector)
			SELECT id, embedding_model, embedding_created_at, embedding FROM observations
			WHERE id IN (`+pick+`) AND embedding IS NOT NULL AND deleted_at IS NULL`); err != nil {
			_ = tx.Rollback()
			return err
		}
		res, err := tx.ExecContext(r.ctx, `UPDATE observations SET embedding = NULL, embedding_model = NULL, embedding_created_at = NULL WHERE id IN (`+pick+`)`)
		if err != nil {
			_ = tx.Rollback()
			return err
		}
		n, _ := res.RowsAffected()
		if err := tx.Commit(); err != nil {
			return err
		}
		if n == 0 || !sleepCtx(r.ctx, semanticMinPause) {
			return nil
		}
	}
	return nil
}
