//go:build eval

package eval

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/mark3labs/mcp-go/server"

	"github.com/qbitdevz/qbit-jay/internal/mcp"
	"github.com/qbitdevz/qbit-jay/internal/store"
)

// M11 (speed) profiling helpers. They measure mem_save, mem_search and
// mem_context at the store level and through the MCP handler of the same
// process (JSON-RPC decode, project resolution, formatting, JSON encode; no
// stdio), on a database built once by the E3 loader and copied per run. Only
// measurement code: nothing here changes the product.

// M11Op is one operation of the profile, "<level>/<op>".
type M11Op string

// The six measured operations, in the order they run: reads first, so the
// saves (which grow the copy by a few hundred rows) do not touch them.
const (
	OpStoreSearch  M11Op = "store/search"
	OpStoreContext M11Op = "store/context"
	OpMCPSearch    M11Op = "mcp/search"
	OpMCPContext   M11Op = "mcp/context"
	OpStoreSave    M11Op = "store/save"
	OpMCPSave      M11Op = "mcp/save"
)

// M11Ops lists the operations in run order.
var M11Ops = []M11Op{OpStoreSearch, OpStoreContext, OpMCPSearch, OpMCPContext, OpStoreSave, OpMCPSave}

// M11Sizes are the sample counts of one run.
type M11Sizes struct {
	Searches int // timed mem_search calls per level
	Contexts int // timed mem_context calls per level
	Saves    int // timed mem_save calls per level
	Warmup   int // untimed calls before each operation
}

// DefaultM11Sizes are the sample counts of the reported runs.
var DefaultM11Sizes = M11Sizes{Searches: 500, Contexts: 240, Saves: 200, Warmup: 30}

// OpStats summarizes the samples of one operation.
type OpStats struct {
	N      int     `json:"n"`
	P50ms  float64 `json:"p50_ms"`
	P95ms  float64 `json:"p95_ms"`
	MeanMs float64 `json:"mean_ms"`
	MaxMs  float64 `json:"max_ms"`
	Errors int     `json:"errors"`
	// MeanBytes is the mean response size (search, context) or the mean
	// request content size (save).
	MeanBytes float64 `json:"mean_bytes"`
	// Extra carries operation-specific counters (inserts and upserts for save).
	Extra map[string]int `json:"extra,omitempty"`
}

func summarizeOp(d []time.Duration, bytes int, errs int) OpStats {
	st := OpStats{N: len(d), Errors: errs}
	if len(d) == 0 {
		return st
	}
	var sum time.Duration
	mx := d[0]
	for _, x := range d {
		sum += x
		if x > mx {
			mx = x
		}
	}
	st.P50ms, st.P95ms = percentile(d, 0.50), percentile(d, 0.95)
	st.MeanMs = float64(sum.Microseconds()) / 1000 / float64(len(d))
	st.MaxMs = float64(mx.Microseconds()) / 1000
	st.MeanBytes = float64(bytes) / float64(len(d))
	return st
}

// M11Result is the outcome of one run (one tree, one size, one round).
type M11Result struct {
	Label    string             `json:"label"`
	Commit   string             `json:"commit"`
	Size     int                `json:"size"`
	Round    int                `json:"round"`
	OpenMs   float64            `json:"open_ms"`
	DBBytes  int64              `json:"db_bytes"`
	Ops      map[M11Op]OpStats  `json:"ops"`
	Counters map[string]float64 `json:"counters,omitempty"`
}

// CopyDir copies the regular files of src (one level, plus subdirectories) to
// dst, which must not exist. Used to give every run its own copy of a built
// database.
func CopyDir(src, dst string) error {
	return filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer func() { _ = in.Close() }()
		out, err := os.Create(target)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			_ = out.Close()
			return err
		}
		return out.Close()
	})
}

// ExtraSaves returns n memories that are not in the corpus of the given size
// (same generator, indexes size..size+n-1), for the save workload.
func ExtraSaves(seed uint64, size, n int) []Memory {
	out := make([]Memory, n)
	for i := range n {
		out[i] = genMemory(seed, size+i, size+n)
	}
	return out
}

// m11Handler drives the MCP server of the process through its JSON-RPC entry,
// which is what the stdio transport calls for every request.
type m11Handler struct {
	srv  *server.MCPServer
	next int
}

func newM11Handler(s *store.Store) *m11Handler {
	return &m11Handler{srv: mcp.NewServerWithConfig(s, mcp.MCPConfig{}, mcp.ProfileAgent)}
}

// call sends one tools/call request and returns the encoded response size.
// Building the request and encoding the response are part of the measured
// time, as they are in the stdio server.
func (h *m11Handler) call(raw []byte) (int, error) {
	msg := h.srv.HandleMessage(context.Background(), raw)
	out, err := json.Marshal(msg)
	if err != nil {
		return 0, err
	}
	return len(out), callError(out)
}

// callError reads the encoded JSON-RPC response, which is what the client sees,
// so a failure is found whatever Go type (value or pointer) the handler used
// for the result: a JSON-RPC error, a tool result with isError, or a response
// that is neither of those.
func callError(encoded []byte) error {
	var resp struct {
		Error  *struct{ Message string } `json:"error"`
		Result *struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal(encoded, &resp); err != nil {
		return fmt.Errorf("undecodable response: %w", err)
	}
	switch {
	case resp.Error != nil:
		return fmt.Errorf("rpc error: %s", resp.Error.Message)
	case resp.Result == nil:
		return fmt.Errorf("response has neither result nor error")
	case resp.Result.IsError:
		text := ""
		if len(resp.Result.Content) > 0 {
			text = resp.Result.Content[0].Text
		}
		return fmt.Errorf("tool error: %s", text)
	}
	return nil
}

func m11Request(id int, tool string, args map[string]any) []byte {
	b, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": id, "method": "tools/call",
		"params": map[string]any{"name": tool, "arguments": args},
	})
	return b
}

// RunM11 measures every operation once against a loaded copy. The corpus c
// must be the one l was built from. phase, when not nil, is called with true
// right before the first timed call of an operation (after its warm-up) and
// with false right after the last one; profilers hook there.
func RunM11(l *Loaded, c *Corpus, sz M11Sizes, phase func(op M11Op, start bool)) (map[M11Op]OpStats, error) {
	h := newM11Handler(l.Store)
	searches := SearchWorkload(c, sz.Warmup+sz.Searches)
	saves := ExtraSaves(c.Seed, len(c.Memories), 2*(sz.Saves+sz.Warmup))
	out := map[M11Op]OpStats{}
	ctx := context.Background()

	timed := func(op M11Op, total int, run func(i int) (int, error)) error {
		var ds []time.Duration
		bytes, errs := 0, 0
		var first error
		started := false
		for i := 0; i < total; i++ {
			if i == sz.Warmup && phase != nil {
				started = true
				phase(op, true)
			}
			t := time.Now()
			n, err := run(i)
			d := time.Since(t)
			if i < sz.Warmup {
				continue
			}
			if err != nil {
				errs++
				if first == nil {
					first = err
				}
				continue
			}
			ds = append(ds, d)
			bytes += n
		}
		if phase != nil && started {
			phase(op, false)
		}
		out[op] = summarizeOp(ds, bytes, errs)
		if errs > 0 {
			return fmt.Errorf("%s: %d of %d calls failed, first: %w", op, errs, total-sz.Warmup, first)
		}
		return nil
	}

	if err := timed(OpStoreSearch, sz.Warmup+sz.Searches, func(i int) (int, error) {
		q := searches[i]
		res, err := l.Store.SearchPreviewsContext(ctx, q.Query, searchOpts(q))
		return len(res), err
	}); err != nil {
		return out, err
	}
	nproj := len(projects)
	if err := timed(OpStoreContext, sz.Warmup+sz.Contexts, func(i int) (int, error) {
		s, err := l.Store.FormatContextWithOptions(projects[i%nproj].name, "", contextOpts())
		return len(s), err
	}); err != nil {
		return out, err
	}
	if err := timed(OpMCPSearch, sz.Warmup+sz.Searches, func(i int) (int, error) {
		q := searches[i]
		args := map[string]any{"query": q.Query, "project": q.Project}
		if q.Mode == "any" {
			args["match_mode"] = "any"
		}
		return h.call(m11Request(i, "mem_search", args))
	}); err != nil {
		return out, err
	}
	if err := timed(OpMCPContext, sz.Warmup+sz.Contexts, func(i int) (int, error) {
		return h.call(m11Request(i, "mem_context", map[string]any{"project": projects[i%nproj].name}))
	}); err != nil {
		return out, err
	}

	// The store-level save needs the session to exist (foreign key).
	for _, p := range projects {
		if err := l.Store.CreateSession("flat-"+p.name, p.name, "/synthetic/"+p.name); err != nil {
			return out, fmt.Errorf("create session: %w", err)
		}
	}
	count := func() (int, error) {
		var n int
		err := l.RawDB().QueryRow(`SELECT COUNT(*) FROM observations`).Scan(&n)
		return n, err
	}
	half := sz.Saves + sz.Warmup
	for _, lv := range []struct {
		op     M11Op
		offset int
	}{{OpStoreSave, 0}, {OpMCPSave, half}} {
		before, err := count()
		if err != nil {
			return out, err
		}
		set := saves[lv.offset : lv.offset+half]
		err = timed(lv.op, half, func(i int) (int, error) {
			m := set[i]
			if lv.op == OpStoreSave {
				_, err := l.Store.AddObservation(obsParams(m, "flat-"+m.Project, m.Content))
				return len(m.Content), err
			}
			args := map[string]any{"title": m.Title, "content": m.Content, "type": m.Type, "scope": "project", "project": m.Project}
			if m.TopicKey != "" {
				args["topic_key"] = m.TopicKey
			}
			_, err := h.call(m11Request(i, "mem_save", args))
			return len(m.Content), err
		})
		after, cerr := count()
		if cerr != nil {
			return out, cerr
		}
		st := out[lv.op]
		st.Extra = map[string]int{"calls": half, "inserted_rows": after - before, "upserted_or_deduped": half - (after - before)}
		out[lv.op] = st
		if err != nil {
			return out, err
		}
	}
	return out, nil
}
