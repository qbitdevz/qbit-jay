//go:build eval

package eval

// M4 spike (research only, never product code): a pure-Go model2vec static
// embedding model. It reads a model directory downloaded by hand into a temp
// or cache directory OUTSIDE the repository (config.json, tokenizer.json,
// model.safetensors), tokenizes with a Unigram (SentencePiece-style) Viterbi,
// averages the token vectors and L2-normalizes, as model2vec does.
//
// Known approximation: the model's normalizer is SentencePiece's precompiled
// nmt_nfkc charsmap; here it is Unicode NFKC, control characters to a space,
// runs of spaces collapsed. The Go output is checked against the Python
// model2vec reference in TestM4Reference (cosine of each text).

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode"
	"unsafe"

	"golang.org/x/text/unicode/norm"
)

// RowStore gives the embedding row of one token id.
type RowStore interface {
	// AddRow adds row id, scaled by w, to dst.
	AddRow(dst []float32, id int, w float32)
	Bytes() int64 // resident bytes of the table (0 for an on-disk store)
	Close() error
}

type f32Rows struct {
	dim  int
	data []float32
}

func (r *f32Rows) AddRow(dst []float32, id int, w float32) {
	row := r.data[id*r.dim : (id+1)*r.dim]
	for i, v := range row {
		dst[i] += w * v
	}
}
func (r *f32Rows) Bytes() int64 { return int64(len(r.data)) * 4 }
func (r *f32Rows) Close() error { return nil }

// i8Rows keeps one int8 per component and one float32 scale per row.
type i8Rows struct {
	dim   int
	data  []int8
	scale []float32
}

func (r *i8Rows) AddRow(dst []float32, id int, w float32) {
	row := r.data[id*r.dim : (id+1)*r.dim]
	s := w * r.scale[id]
	for i, v := range row {
		dst[i] += s * float32(v)
	}
}
func (r *i8Rows) Bytes() int64 { return int64(len(r.data)) + int64(len(r.scale))*4 }
func (r *i8Rows) Close() error { return nil }

// diskRows reads a row with ReadAt on demand (the OS page cache keeps the hot
// ones); nothing of the 512 MB table is loaded up front.
type diskRows struct {
	dim    int
	f      *os.File
	offset int64
	pool   sync.Pool
}

func (r *diskRows) AddRow(dst []float32, id int, w float32) {
	bp, _ := r.pool.Get().(*[]byte)
	if bp == nil {
		b := make([]byte, r.dim*4)
		bp = &b
	}
	b := *bp
	if _, err := r.f.ReadAt(b, r.offset+int64(id)*int64(r.dim)*4); err != nil && err != io.EOF {
		r.pool.Put(bp)
		return
	}
	for i := 0; i < r.dim; i++ {
		dst[i] += w * math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
	}
	r.pool.Put(bp)
}
func (r *diskRows) Bytes() int64 { return 0 }
func (r *diskRows) Close() error { return r.f.Close() }

// Static is a loaded model2vec model.
type Static struct {
	Name      string
	Dim       int
	Rows      int
	Normalize bool
	MaxTokens int
	tok       *unigram
	rows      RowStore
}

// StaticStorage selects how the embedding table is held: "f32" (all in memory),
// "int8" (all in memory, one scale per row), "disk" (ReadAt per token).
type StaticStorage string

type safetensorsHeader map[string]struct {
	DType   string  `json:"dtype"`
	Shape   []int   `json:"shape"`
	Offsets []int64 `json:"data_offsets"`
}

// LoadStatic loads dir (a model2vec model directory) with the given storage.
func LoadStatic(dir string, storage StaticStorage) (*Static, error) {
	var cfg struct {
		Normalize bool `json:"normalize"`
		HiddenDim int  `json:"hidden_dim"`
	}
	raw, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, err
	}
	tok, err := loadUnigram(filepath.Join(dir, "tokenizer.json"))
	if err != nil {
		return nil, fmt.Errorf("tokenizer: %w", err)
	}
	f, err := os.Open(filepath.Join(dir, "model.safetensors"))
	if err != nil {
		return nil, err
	}
	var hl uint64
	if err := binary.Read(f, binary.LittleEndian, &hl); err != nil {
		_ = f.Close()
		return nil, err
	}
	hb := make([]byte, hl)
	if _, err := io.ReadFull(f, hb); err != nil {
		_ = f.Close()
		return nil, err
	}
	var hdr safetensorsHeader
	if err := json.Unmarshal(hb, &hdr); err != nil {
		_ = f.Close()
		return nil, err
	}
	t, ok := hdr["embeddings"]
	if !ok || t.DType != "F32" || len(t.Shape) != 2 {
		_ = f.Close()
		return nil, fmt.Errorf("unexpected safetensors layout: %v", hdr)
	}
	rows, dim := t.Shape[0], t.Shape[1]
	base := 8 + int64(hl) + t.Offsets[0]
	s := &Static{Name: filepath.Base(dir), Dim: dim, Rows: rows, Normalize: cfg.Normalize, MaxTokens: 512, tok: tok}
	switch storage {
	case "disk":
		s.rows = &diskRows{dim: dim, f: f, offset: base}
		return s, nil
	case "f32", "int8":
	default:
		_ = f.Close()
		return nil, fmt.Errorf("unknown storage %q", storage)
	}
	defer func() { _ = f.Close() }()
	if _, err := f.Seek(base, io.SeekStart); err != nil {
		return nil, err
	}
	br := bufio.NewReaderSize(f, 1<<20)
	if storage == "f32" {
		data := make([]float32, rows*dim)
		if _, err := io.ReadFull(br, unsafe.Slice((*byte)(unsafe.Pointer(&data[0])), len(data)*4)); err != nil {
			return nil, err
		}
		s.rows = &f32Rows{dim: dim, data: data}
		return s, nil
	}
	q := &i8Rows{dim: dim, data: make([]int8, rows*dim), scale: make([]float32, rows)}
	buf := make([]byte, dim*4)
	for r := 0; r < rows; r++ {
		if _, err := io.ReadFull(br, buf); err != nil {
			return nil, err
		}
		var mx float32
		vals := make([]float32, dim)
		for i := range vals {
			vals[i] = math.Float32frombits(binary.LittleEndian.Uint32(buf[i*4:]))
			if a := float32(math.Abs(float64(vals[i]))); a > mx {
				mx = a
			}
		}
		if mx == 0 {
			continue
		}
		q.scale[r] = mx / 127
		for i, v := range vals {
			q.data[r*dim+i] = int8(math.Round(float64(v / q.scale[r])))
		}
	}
	s.rows = q
	return s, nil
}

// Close releases the table.
func (s *Static) Close() error { return s.rows.Close() }

// TableBytes is the resident size of the embedding table.
func (s *Static) TableBytes() int64 { return s.rows.Bytes() }

// Tokens returns the token ids of text (unknown pieces removed, truncated).
func (s *Static) Tokens(text string) []int {
	ids := s.tok.encode(text)
	out := ids[:0]
	for _, id := range ids {
		if id != s.tok.unk {
			out = append(out, id)
		}
	}
	if len(out) > s.MaxTokens {
		out = out[:s.MaxTokens]
	}
	return out
}

// Encode returns the embedding of text: mean of the token vectors, normalized.
func (s *Static) Encode(text string) []float32 {
	out := make([]float32, s.Dim)
	ids := s.Tokens(text)
	if len(ids) == 0 {
		return out
	}
	w := 1 / float32(len(ids))
	for _, id := range ids {
		s.rows.AddRow(out, id, w)
	}
	if s.Normalize {
		var n float64
		for _, v := range out {
			n += float64(v) * float64(v)
		}
		if n > 0 {
			inv := float32(1 / math.Sqrt(n))
			for i := range out {
				out[i] *= inv
			}
		}
	}
	return out
}

// ---- Unigram tokenizer ----

type unigram struct {
	pieces  map[string]int32 // piece -> id
	score   []float32
	unk     int
	maxRune int
	unkCost float32
}

func loadUnigram(path string) (*unigram, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var t struct {
		Model struct {
			Type  string          `json:"type"`
			UnkID int             `json:"unk_id"`
			Vocab [][]interface{} `json:"vocab"`
		} `json:"model"`
	}
	if err := json.Unmarshal(raw, &t); err != nil {
		return nil, err
	}
	if t.Model.Type != "Unigram" {
		return nil, fmt.Errorf("tokenizer type %q is not Unigram", t.Model.Type)
	}
	u := &unigram{pieces: make(map[string]int32, len(t.Model.Vocab)), score: make([]float32, len(t.Model.Vocab)), unk: t.Model.UnkID}
	minScore := float32(0)
	for i, e := range t.Model.Vocab {
		p, _ := e[0].(string)
		sc, _ := e[1].(float64)
		u.pieces[p] = int32(i)
		u.score[i] = float32(sc)
		if i > 1 && float32(sc) < minScore {
			minScore = float32(sc)
		}
		if n := len([]rune(p)); n > u.maxRune {
			u.maxRune = n
		}
	}
	u.unkCost = minScore - 10
	return u, nil
}

// normalizeText follows the model's tokenizer.json normalizer: SentencePiece's
// nmt_nfkc (approximated here by Unicode NFKC and control characters to a
// space), runs of spaces collapsed, every ASCII punctuation character
// surrounded by spaces, whitespace collapsed, ends stripped.
func normalizeText(s string) string {
	s = norm.NFKC.String(s)
	var b strings.Builder
	b.Grow(len(s) + len(s)/4)
	space := true // strip leading spaces
	put := func(r rune) {
		b.WriteRune(r)
		space = false
	}
	gap := func() {
		if !space {
			b.WriteByte(' ')
			space = true
		}
	}
	for _, r := range s {
		switch {
		case unicode.IsSpace(r) || unicode.IsControl(r):
			gap()
		case r < 128 && unicode.IsPunct(r) || strings.ContainsRune("$+<=>^`|~", r):
			gap()
			put(r)
			gap()
		default:
			put(r)
		}
	}
	return strings.TrimRight(b.String(), " ")
}

func (u *unigram) encode(text string) []int {
	text = normalizeText(text)
	if text == "" {
		return nil
	}
	text = "▁" + strings.ReplaceAll(text, " ", "▁")
	runes := []rune(text)
	n := len(runes)
	// byte offsets of every rune start, so substrings are slices of text.
	off := make([]int, n+1)
	pos := 0
	for i, r := range runes {
		off[i] = pos
		pos += len(string(r))
	}
	off[n] = pos
	best := make([]float32, n+1)
	from := make([]int32, n+1)
	id := make([]int32, n+1)
	for i := 1; i <= n; i++ {
		best[i] = -math.MaxFloat32
	}
	for i := 0; i < n; i++ {
		if best[i] == -math.MaxFloat32 {
			continue
		}
		matched := false
		for l := 1; l <= u.maxRune && i+l <= n; l++ {
			pid, ok := u.pieces[text[off[i]:off[i+l]]]
			if !ok {
				continue
			}
			if int(pid) == u.unk {
				continue
			}
			matched = true
			if sc := best[i] + u.score[pid]; sc > best[i+l] {
				best[i+l], from[i+l], id[i+l] = sc, int32(i), pid
			}
		}
		if !matched || best[i+1] == -math.MaxFloat32 {
			if sc := best[i] + u.unkCost; sc > best[i+1] {
				best[i+1], from[i+1], id[i+1] = sc, int32(i), int32(u.unk)
			}
		}
	}
	var out []int
	for e := n; e > 0; e = int(from[e]) {
		out = append(out, int(id[e]))
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// ---- vector helpers ----

// Dot is the inner product of two equal-length vectors.
func Dot(a, b []float32) float32 {
	var s0, s1, s2, s3 float32
	n := len(a) &^ 3
	for i := 0; i < n; i += 4 {
		s0 += a[i] * b[i]
		s1 += a[i+1] * b[i+1]
		s2 += a[i+2] * b[i+2]
		s3 += a[i+3] * b[i+3]
	}
	for i := n; i < len(a); i++ {
		s0 += a[i] * b[i]
	}
	return s0 + s1 + s2 + s3
}
