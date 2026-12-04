package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/qbitdevz/qbit-jay/internal/qbit/semantic"
)

// M4 (S8, L9): embeddings in a table of their own, computed off the request path.
//
//	semantic_vectors(observation_id INTEGER PRIMARY KEY, model TEXT, source_updated_at TEXT, vector BLOB)
//
//   - vector: semantic.EncodeVector (header + float32) of the memory's title, a
//     newline and its first 20,000 characters of content;
//   - model: "qbit:<model>@<sha prefix>" (Record.ModelID); a row of another model
//     is stale and is overwritten, never read;
//   - source_updated_at: the `updated_at` of the memory the vector was computed
//     from. A vector is fresh when it equals the row's updated_at, so an edit
//     (which sets updated_at) makes it stale exactly, with no clock comparison,
//     and the write is a compare-and-set on it: an edit that lands while a vector
//     is being computed wins, and the row is simply embedded again.
//
// Why a side table and not the columns upstream reserved in `observations`
// (decision L9, after the T6 gates): a vector written into the memory's row
// widens every row and its UPDATE fires the full-text triggers (delete and
// insert of the FTS row), which together made search, context and save slower
// even with the mode off. The table is created by the worker when it first runs
// (an additive CREATE TABLE IF NOT EXISTS: with the mode off, or no model, the
// database is not touched), has no trigger, and the reserved columns of
// `observations` are never written. A vector T5 wrote into them is moved here
// and the columns emptied; whatever another tool left there is left alone.
//
// The worker runs only in the long-running servers (Config.SemanticBackground).
// It has its own SQLite connection, because the store's pool is one connection
// that saves and searches queue on, and short write transactions: a batch of
// rows per transaction, a pause as long as the batch took (at most half of the
// writer's time), a busy database ends the batch instead of queueing behind a
// writer. mem_save only wakes it (a non-blocking channel send).
//
// Searches read an in-memory index of the vectors (id, project, scope, org,
// type and the vector), built and refreshed by the worker; it is bounded
// (semanticMaxVectors, the newest memories win) and never read from the
// database on the search path. A one-shot `qbit-jay search` has no worker: it
// scans the rows that match the filters, straight from the side table.

// Embedder is the embedding model the store uses; *semantic.Model is the
// production one. Encode must be safe for concurrent use.
type Embedder interface {
	// ID is the model identity stored next to every vector.
	ID() string
	Dim() int
	// Encode returns the normalized vector of text, or the zero vector when it
	// has no known token.
	Encode(text string) []float32
	Close() error
}

// Tunables. Variables so that tests can shrink them; production never changes them.
var (
	semanticOpen = func(dir string) (Embedder, error) {
		m, err := semantic.Open(dir)
		if err != nil {
			return nil, err
		}
		return m, nil
	}
	semanticLogf        = log.Printf
	semanticBatch       = 32                     // rows per transaction
	semanticSyncBatches = 20                     // batches between index refreshes during a backfill
	semanticScanEvery   = 30 * time.Second       // rescan for rows written by other processes or paths
	semanticDebounce    = 200 * time.Millisecond // wait after a wake-up so that a burst of saves is one pass
	semanticMaxVectors  = 50000                  // vectors the index holds; the newest memories win
	semanticBusy        = 200 * time.Millisecond // longer than this waiting for a writer is contention
	semanticMinPause    = 5 * time.Millisecond
	semanticMaxTouched  = 4096             // memories a wake-up may name before the worker scans instead
	semanticSyncFault   func() error       // test seam: makes the index refresh fail
	semanticHook        func(event string) // test seam: "housekeeping" and "sync", the heavy steps
	semanticRetry       = 2 * time.Second  // after a pass that stopped on a busy database
)

// semanticMaxChars is how much of a memory's content is embedded (the model
// keeps its first 512 tokens, which lie well inside it).
const semanticMaxChars = 20000

// semanticRuntime is the per-store state of the opt-in semantic search.
type semanticRuntime struct {
	s          *Store
	dir        string
	background bool

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	kick   chan struct{}

	emb    atomic.Pointer[embHolder]
	lazy   sync.Once // one-shot mode: loads the model at the first search
	closed atomic.Bool

	index atomic.Pointer[vecIndex]
	// Worker-goroutine state: vectors written since the index was last built or
	// extended, the ids the index holds, and whether it must be rebuilt (a vector
	// it holds was replaced).
	touchMu  sync.Mutex // guards touched and scanNext: what saves tell the worker
	touched  map[int64]struct{}
	scanNext bool
	fresh    []freshRow
	known    map[int64]struct{}
	dirty    bool
	// syncFailed asks the loop to back off after an index refresh that failed.
	syncFailed bool
	warn       sync.Once // the cap on the index, said once
}

type embHolder struct{ e Embedder }

// startSemantic creates the runtime when the mode is auto and a model is
// installed. With no model, or one that cannot be read, the store is exactly a
// store with the mode off, and says so once.
func (s *Store) startSemantic() {
	if s.cfg.Semantic != SemanticAuto {
		return
	}
	if _, err := semantic.ReadRecord(s.cfg.SemanticDir); err != nil {
		if errors.Is(err, semantic.ErrNotInstalled) {
			semanticLogf("[qbit-jay] QBIT_JAY_SEMANTIC=auto but no model is installed in %s: semantic search stays off (run `qbit-jay semantic install`)", s.cfg.SemanticDir)
		} else {
			semanticLogf("[qbit-jay] QBIT_JAY_SEMANTIC=auto but the model record is unusable (%v): semantic search stays off", err)
		}
		return
	}
	r := &semanticRuntime{s: s, dir: s.cfg.SemanticDir, background: s.cfg.SemanticBackground, kick: make(chan struct{}, 1), touched: map[int64]struct{}{}}
	r.ctx, r.cancel = context.WithCancel(context.Background())
	s.sem = r
	if r.background {
		r.wg.Add(1)
		go r.run()
	}
}

// stopSemantic cancels the worker, waits for it and releases the model. It is
// safe to call more than once.
func (s *Store) stopSemantic() {
	r := s.sem
	if r == nil {
		return
	}
	r.closed.Store(true)
	r.cancel()
	r.wg.Wait()
	if h := r.emb.Swap(nil); h != nil {
		_ = h.e.Close()
	}
}

// semanticKick tells the worker that memories were written (ids: which ones; no
// ids: something, find out by scanning). It never blocks.
func (s *Store) semanticKick(ids ...int64) {
	r := s.sem
	if r == nil || !r.background {
		return
	}
	r.touchMu.Lock()
	if len(ids) == 0 || len(r.touched)+len(ids) > semanticMaxTouched {
		r.scanNext = true
	} else {
		for _, id := range ids {
			r.touched[id] = struct{}{}
		}
	}
	r.touchMu.Unlock()
	select {
	case r.kick <- struct{}{}:
	default:
	}
}

// takeTouched returns the memories saved or edited since the last call, or
// scan = true when the worker has to look at the whole table instead.
func (r *semanticRuntime) takeTouched() (ids []int64, scan bool) {
	r.touchMu.Lock()
	defer r.touchMu.Unlock()
	scan = r.scanNext
	for id := range r.touched {
		ids = append(ids, id)
	}
	r.touched, r.scanNext = map[int64]struct{}{}, false
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids, scan
}

// loadModel opens the model once; a failure is logged and leaves it nil.
func (r *semanticRuntime) loadModel() {
	e, err := semanticOpen(r.dir)
	if err != nil {
		semanticLogf("[qbit-jay] semantic search: cannot load the model (%v): staying off", err)
		return
	}
	if r.closed.Load() {
		_ = e.Close()
		return
	}
	r.emb.Store(&embHolder{e: e})
}

// embedder returns the loaded model. The server modes load it in the
// background and answer nil until then; a one-shot command loads it here, once.
func (r *semanticRuntime) embedder() Embedder {
	if h := r.emb.Load(); h != nil {
		return h.e
	}
	if !r.background && !r.closed.Load() {
		r.lazy.Do(r.loadModel)
		if h := r.emb.Load(); h != nil {
			return h.e
		}
	}
	return nil
}

// textOf is what is embedded for a memory.
func semanticText(title, content string) string { return title + "\n" + content }

// ─── worker ──────────────────────────────────────────────────────────────────

func (r *semanticRuntime) run() {
	defer r.wg.Done()
	r.loadModel()
	emb := r.embedder()
	if emb == nil {
		return
	}
	db, err := openDB(r.s.dbPath, r.s.generation)
	if err != nil {
		semanticLogf("[qbit-jay] semantic search: cannot open the embedding connection (%v): staying off", err)
		return
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()
	conn, err := db.Conn(r.ctx)
	if err != nil {
		return
	}
	defer func() { _ = conn.Close() }()
	if _, err := conn.ExecContext(r.ctx, fmt.Sprintf("PRAGMA busy_timeout = %d", semanticBusy.Milliseconds())); err != nil {
		return
	}
	tick := time.NewTicker(semanticScanEvery)
	defer tick.Stop()
	// The first pass and every rescan (the ticker) tidy the table and rebuild the
	// index from it; a pass woken by a save only embeds what it finds and appends
	// the new vectors to the index, so it does not scan the tables.
	full := true
	for {
		retry, tidy := false, true
		if full {
			tidy = r.housekeeping(conn)
			retry = !tidy
		}
		ids, scan := r.takeTouched()
		if !retry {
			// The first pass, a rescan and an unnamed change look at the whole
			// table; a save or an edit names the memory to embed.
			retry = r.drain(conn, emb, ids, full || scan)
			if retry && !full && !scan {
				// Some of the named memories were not reached: look at the whole
				// table on the retry rather than lose them.
				r.touchMu.Lock()
				r.scanNext = true
				r.touchMu.Unlock()
			}
		}
		if !tidy {
			// No table yet: nothing to read, and no "no such table" to log.
		} else if full || r.dirty {
			if r.syncIndex(conn, emb) {
				continue // damaged vectors were cleared: embed those rows now
			}
		} else {
			r.appendIndex(conn, emb)
		}
		if r.syncFailed {
			r.syncFailed, retry = false, true // back off: the refresh is redone on the next pass
		}
		if tidy {
			full = false // a failed housekeeping is tried again on the next pass
		}
		if retry {
			if !sleepCtx(r.ctx, semanticRetry) {
				return
			}
			continue
		}
		select {
		case <-r.ctx.Done():
			return
		case <-r.kick:
			select {
			case <-r.ctx.Done():
				return
			case <-time.After(semanticDebounce):
			}
		case <-tick.C:
			full = true
		}
	}
}

type pendingRow struct {
	id                       int64
	text                     string
	updatedAt                sql.NullString
	project, scope, org, typ string
}

// drain embeds the memories whose vector is missing, foreign or stale: all of
// them found by scanning the table (scan), else only those named in ids. A batch
// per transaction, until none is left or the store closes. It reports whether it
// stopped on an error that a later pass may not hit (a busy database).
func (r *semanticRuntime) drain(conn *sql.Conn, emb Embedder, ids []int64, scan bool) (retry bool) {
	cursor, batches := int64(0), 0
	for r.ctx.Err() == nil {
		start := time.Now()
		var rows []pendingRow
		var err error
		if scan {
			if semanticHook != nil {
				semanticHook("scan")
			}
			rows, err = r.pending(conn, emb.ID(), cursor, nil)
		} else {
			if len(ids) == 0 {
				return false
			}
			n := min(len(ids), semanticBatch)
			rows, err = r.pending(conn, emb.ID(), 0, ids[:n])
			ids = ids[n:]
			if err == nil && len(rows) == 0 {
				continue // all up to date (or gone): the next chunk
			}
		}
		if err != nil || len(rows) == 0 {
			if err != nil && r.ctx.Err() == nil {
				r.s.tierLog.record(fmt.Errorf("semantic search: reading memories to embed: %w", err))
				return true
			}
			return false
		}
		cursor = rows[len(rows)-1].id
		vecs := make([][]byte, len(rows))
		raw := make([][]float32, len(rows))
		for i, row := range rows {
			if r.ctx.Err() != nil {
				return false
			}
			raw[i] = emb.Encode(row.text)
			vecs[i] = semantic.EncodeVector(raw[i])
		}
		written, err := r.write(conn, emb.ID(), rows, vecs)
		if err != nil {
			if r.ctx.Err() != nil {
				return false
			}
			// Contention or a failing disk: end the pass and try again soon.
			r.s.tierLog.record(fmt.Errorf("semantic search: writing embeddings (will retry): %w", err))
			return true
		}
		for i, row := range rows {
			if written[i] {
				r.fresh = append(r.fresh, freshRow{entry: vecEntry{id: row.id, version: row.updatedAt.String, project: row.project, scope: row.scope, org: row.org, typ: row.typ}, vec: raw[i]})
			}
		}
		if batches++; scan && batches%semanticSyncBatches == 0 {
			r.syncIndex(conn, emb) // a long backfill becomes searchable as it goes
		}
		// Polite: a pause as long as the batch took, so the worker uses at most
		// half of the writer's time.
		if !sleepCtx(r.ctx, max(time.Since(start), semanticMinPause)) {
			return false
		}
	}
	return false
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func (r *semanticRuntime) pending(conn *sql.Conn, modelID string, after int64, ids []int64) ([]pendingRow, error) {
	// The memories to look at: those after the cursor, or the named ones.
	where, args := "o.id > ?", []any{after}
	if ids != nil {
		in, a := inList(ids)
		where, args = "o.id IN "+in, a
	}
	args = append([]any{semanticMaxChars}, append(args, modelID, semanticBatch)...)
	rs, err := conn.QueryContext(r.ctx, `SELECT o.id, o.title, substr(o.content, 1, ?), o.updated_at, ifnull(LOWER(o.project), ''), ifnull(o.scope, ''), ifnull(o.org, ''), ifnull(o.type, '')
		FROM observations o LEFT JOIN semantic_vectors v ON v.observation_id = o.id
		WHERE `+where+` AND o.deleted_at IS NULL
		  AND (v.observation_id IS NULL OR v.model IS NOT ? OR v.source_updated_at IS NOT o.updated_at)
		ORDER BY o.id LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rs.Close() }()
	var out []pendingRow
	for rs.Next() {
		var p pendingRow
		var title, content string
		if err := rs.Scan(&p.id, &title, &content, &p.updatedAt, &p.project, &p.scope, &p.org, &p.typ); err != nil {
			return nil, err
		}
		p.text = semanticText(title, content)
		out = append(out, p)
	}
	return out, rs.Err()
}

// write stores one batch in one transaction. A row edited since it was read
// (its updated_at moved) or deleted is skipped: the next pass embeds it again.
func (r *semanticRuntime) write(conn *sql.Conn, modelID string, rows []pendingRow, vecs [][]byte) ([]bool, error) {
	tx, err := conn.BeginTx(r.ctx, nil)
	if err != nil {
		return nil, err
	}
	written := make([]bool, len(rows))
	defer func() { _ = tx.Rollback() }()
	for i, row := range rows {
		res, err := tx.ExecContext(r.ctx, `INSERT OR REPLACE INTO semantic_vectors(observation_id, model, source_updated_at, vector)
			SELECT id, ?, updated_at, ? FROM observations WHERE id = ? AND updated_at IS ? AND deleted_at IS NULL`,
			modelID, vecs[i], row.id, row.updatedAt)
		if err != nil {
			return nil, err
		}
		n, _ := res.RowsAffected()
		written[i] = n == 1
	}
	return written, tx.Commit()
}

// ─── index ───────────────────────────────────────────────────────────────────

// vecEntry is what a search filters on.
type vecEntry struct {
	id                       int64
	version                  string // embedding_created_at, to see a re-embedded row
	project, scope, org, typ string
}

// vecIndex is an immutable snapshot: entries and their vectors, side by side.
type vecIndex struct {
	dim     int
	entries []vecEntry
	vecs    []float32
}

// syncIndex refreshes the snapshot from the database: entries for the rows
// whose embedding_model is this model's, vectors read only for the rows that
// are new or re-embedded. Rows of deleted memories are not in the result. It
// reports whether it emptied damaged vectors, which the worker then embeds again.
func (r *semanticRuntime) syncIndex(conn *sql.Conn, emb Embedder) (cleared bool) {
	if semanticHook != nil {
		semanticHook("sync")
	}
	// Until the new index is stored nothing is forgotten: the vectors written
	// since the last refresh stay in r.fresh, and a failure leaves the index
	// marked for another full refresh and asks the loop to back off.
	failed := func() bool {
		r.dirty, r.syncFailed = true, true
		return false
	}
	if semanticSyncFault != nil {
		if err := semanticSyncFault(); err != nil {
			return failed()
		}
	}
	old := r.index.Load()
	oldAt := map[int64]int{}
	if old != nil {
		for i, e := range old.entries {
			oldAt[e.id] = i
		}
	}
	rs, err := conn.QueryContext(r.ctx, `SELECT v.observation_id, ifnull(v.source_updated_at, ''), ifnull(LOWER(o.project), ''), ifnull(o.scope, ''), ifnull(o.org, ''), ifnull(o.type, '')
		FROM semantic_vectors v JOIN observations o ON o.id = v.observation_id
		WHERE o.deleted_at IS NULL AND v.model = ? ORDER BY v.observation_id DESC LIMIT ?`, emb.ID(), semanticMaxVectors+1)
	if err != nil {
		if r.ctx.Err() == nil {
			r.s.tierLog.recordAs("semantic search", fmt.Errorf("refreshing the index: %w", err))
		}
		return failed()
	}
	var entries []vecEntry
	for rs.Next() {
		var e vecEntry
		if err := rs.Scan(&e.id, &e.version, &e.project, &e.scope, &e.org, &e.typ); err != nil {
			_ = rs.Close()
			return failed()
		}
		entries = append(entries, e)
	}
	err = rs.Err()
	_ = rs.Close()
	if err != nil {
		return failed()
	}
	if len(entries) > semanticMaxVectors {
		entries = entries[:semanticMaxVectors]
		r.warn.Do(func() {
			semanticLogf("[qbit-jay] semantic search: more than %d embedded memories; only the newest %d are searched by meaning", semanticMaxVectors, semanticMaxVectors)
		})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].id < entries[j].id })

	dim := emb.Dim()
	next := &vecIndex{dim: dim, vecs: make([]float32, 0, len(entries)*dim)}
	var need []int64
	for _, e := range entries {
		if i, ok := oldAt[e.id]; ok && old.entries[i].version == e.version {
			continue
		}
		need = append(need, e.id)
	}
	fresh, bad, err := r.loadVectors(conn, need, dim)
	if err != nil {
		if r.ctx.Err() == nil {
			r.s.tierLog.recordAs("semantic search", fmt.Errorf("reading vectors: %w", err))
		}
		return failed()
	}
	for _, e := range entries {
		switch {
		case bad[e.id]:
			continue
		case fresh[e.id] != nil:
			next.entries = append(next.entries, e)
			next.vecs = append(next.vecs, fresh[e.id]...)
		default:
			if i, ok := oldAt[e.id]; ok {
				next.entries = append(next.entries, e)
				next.vecs = append(next.vecs, old.vecs[i*dim:(i+1)*dim]...)
			}
		}
	}
	r.fresh, r.dirty = nil, false
	cleared = len(bad) > 0
	if cleared && !r.clearBad(conn, emb.ID(), bad) {
		// Not at once: after the backoff, with another refresh.
		cleared, r.dirty, r.syncFailed = false, true, true
	}
	r.index.Store(next)
	r.known = make(map[int64]struct{}, len(next.entries))
	for _, e := range next.entries {
		r.known[e.id] = struct{}{}
	}
	return cleared
}

type freshRow struct {
	entry vecEntry
	vec   []float32
}

// appendIndex adds the vectors written since the last refresh to the index
// without reading the tables: a snapshot that shares the old arrays and is
// longer by the new rows (readers of the old snapshot never look past their
// length). A vector that replaces one the index holds, a missing index or the
// bound make it a full refresh instead.
func (r *semanticRuntime) appendIndex(conn *sql.Conn, emb Embedder) {
	fresh := r.fresh
	r.fresh = nil
	if len(fresh) == 0 {
		return
	}
	old := r.index.Load()
	if old == nil || len(old.entries)+len(fresh) > semanticMaxVectors {
		r.syncIndex(conn, emb)
		return
	}
	for _, f := range fresh {
		if _, held := r.known[f.entry.id]; held {
			r.syncIndex(conn, emb)
			return
		}
	}
	next := &vecIndex{dim: old.dim, entries: old.entries, vecs: old.vecs}
	for _, f := range fresh {
		next.entries = append(next.entries, f.entry)
		next.vecs = append(next.vecs, f.vec...)
		r.known[f.entry.id] = struct{}{}
	}
	r.index.Store(next)
}

// loadVectors reads and decodes the vectors of ids. A row whose value does not
// decode with this model's dimension (damaged) is reported in bad.
func (r *semanticRuntime) loadVectors(conn *sql.Conn, ids []int64, dim int) (map[int64][]float32, map[int64]bool, error) {
	out, bad := map[int64][]float32{}, map[int64]bool{}
	for len(ids) > 0 {
		n := min(len(ids), 200)
		in, args := inList(ids[:n])
		ids = ids[n:]
		rs, err := conn.QueryContext(r.ctx, `SELECT observation_id, vector FROM semantic_vectors WHERE observation_id IN `+in, args...)
		if err != nil {
			return nil, nil, err
		}
		for rs.Next() {
			var id int64
			var blob []byte
			if err := rs.Scan(&id, &blob); err != nil {
				_ = rs.Close()
				return nil, nil, err
			}
			v, err := semantic.DecodeVector(blob, dim)
			if err != nil {
				bad[id] = true
				continue
			}
			out[id] = v
		}
		err = rs.Err()
		_ = rs.Close()
		if err != nil {
			return nil, nil, err
		}
	}
	return out, bad, nil
}

// clearBad deletes the rows of the side table that claim this model but hold no
// vector of it, so that the next pass embeds them.
func (r *semanticRuntime) clearBad(conn *sql.Conn, modelID string, bad map[int64]bool) bool {
	ids := make([]int64, 0, len(bad))
	for id := range bad {
		ids = append(ids, id)
	}
	in, args := inList(ids)
	args = append(args, modelID)
	if _, err := conn.ExecContext(r.ctx, `DELETE FROM semantic_vectors WHERE observation_id IN `+in+` AND model = ?`, args...); err != nil {
		if r.ctx.Err() == nil {
			r.s.tierLog.recordAs("semantic search", fmt.Errorf("clearing damaged vectors: %w", err))
		}
		return false
	}
	return true
}

// ─── search ──────────────────────────────────────────────────────────────────

// semanticFilter is the part of SearchOptions a vector is selected by.
type semanticFilter struct{ typ, project, scope, org string }

func newSemanticFilter(opts SearchOptions) semanticFilter {
	// The project as the lexical search takes it (and as saves store it): the
	// index holds the stored, lowercased name.
	project, _ := NormalizeProject(opts.Project)
	f := semanticFilter{typ: opts.Type, project: strings.ToLower(project), org: opts.Org}
	if opts.Scope != "" {
		f.scope = normalizeScope(opts.Scope)
	}
	return f
}

func (f semanticFilter) match(typ, project, scope, org string) bool {
	return (f.typ == "" || typ == f.typ) && (f.project == "" || project == f.project) &&
		(f.scope == "" || scope == f.scope) && (f.org == "" || org == f.org)
}

// neighbors returns the ids of the k memories closest to query that match the
// filters, closest first. It returns nil when semantic search cannot answer
// now: no model loaded yet, no vectors, or a query with no known word.
func (r *semanticRuntime) neighbors(ctx context.Context, query string, opts SearchOptions, k int) ([]int64, error) {
	emb := r.embedder()
	if emb == nil || k <= 0 {
		return nil, nil
	}
	q := emb.Encode(query)
	if semantic.Dot(q, q) == 0 {
		return nil, nil
	}
	f := newSemanticFilter(opts)
	top := semantic.NewTopK(k)
	floor := r.s.semanticFloor()
	if r.background {
		idx := r.index.Load()
		if idx == nil {
			return nil, nil
		}
		for i := range idx.entries {
			e := &idx.entries[i]
			if f.match(e.typ, e.project, e.scope, e.org) {
				if sc := semantic.Dot(q, idx.vecs[i*idx.dim:(i+1)*idx.dim]); sc >= floor {
					top.Add(e.id, sc)
				}
			}
		}
	} else if err := r.scanDatabase(ctx, emb, q, f, floor, top); err != nil {
		return nil, err
	}
	hits := top.Sorted()
	ids := make([]int64, len(hits))
	for i, h := range hits {
		ids[i] = h.ID
	}
	return ids, nil
}

// scanDatabase scores the matching rows straight from the database, in O(k)
// memory: what a one-shot search does, with no worker and no index.
func (r *semanticRuntime) scanDatabase(ctx context.Context, emb Embedder, q []float32, f semanticFilter, floor float32, top *semantic.TopK) error {
	sqlQ := `SELECT v.observation_id, v.vector FROM semantic_vectors v JOIN observations o ON o.id = v.observation_id
		WHERE o.deleted_at IS NULL AND v.model = ?`
	args := []any{emb.ID()}
	where, wargs := f.sql()
	rs, err := r.s.db.QueryContext(ctx, sqlQ+where, append(args, wargs...)...)
	if err != nil {
		if isNoVectorTable(err) {
			return nil // no worker ever ran here: nothing is embedded
		}
		return err
	}
	defer func() { _ = rs.Close() }()
	buf := make([]float32, emb.Dim())
	for rs.Next() {
		var id int64
		var blob []byte
		if err := rs.Scan(&id, &blob); err != nil {
			return err
		}
		if semantic.DecodeVectorInto(buf, blob) == nil {
			if sc := semantic.Dot(q, buf); sc >= floor {
				top.Add(id, sc)
			}
		}
	}
	return rs.Err()
}

// sql is the filters as AND clauses on the alias o, with the same meaning as
// the lexical search's (buildSearchFTSQuery2).
func (f semanticFilter) sql() (string, []any) {
	var b strings.Builder
	var args []any
	if f.typ != "" {
		b.WriteString(" AND o.type = ?")
		args = append(args, f.typ)
	}
	if f.project != "" {
		b.WriteString(" AND LOWER(o.project) = ?")
		args = append(args, f.project)
	}
	if f.scope != "" {
		b.WriteString(" AND o.scope = ?")
		args = append(args, f.scope)
	}
	if f.org != "" {
		b.WriteString(" AND o.org = ?")
		args = append(args, f.org)
	}
	return b.String(), args
}

// semanticMinCosine is the weakest cosine between the query and a memory for the
// memory to be appended as a semantic hit; below it the slot stays empty, so that
// a query about nothing (punctuation, another script) is not answered with the
// nearest memories however far. Chosen on the E2 dev set only (see L11): the
// highest value in the sweep that keeps every gain of E2 (0.5 loses one) and
// leaves none of 20 junk queries answered.
const semanticMinCosine float32 = 0.45

// semanticFloor is the floor in force: the configured one, or the default.
func (s *Store) semanticFloor() float32 {
	switch c := s.cfg.SemanticMinCosine; {
	case c < 0:
		return -2 // below any cosine: no floor
	case c > 0:
		return float32(c)
	}
	return semanticMinCosine
}
