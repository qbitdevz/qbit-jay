package semantic

// A pure-Go model2vec static embedding model: tokenize with a Unigram
// (SentencePiece-style) Viterbi, average the token vectors, L2-normalize. The
// numerics are those of the M4 spike (internal/qbit/eval/m4_static.go), which
// was checked against Python model2vec 0.11.0 on 1,258 texts: cosine 1.000000
// (min) and identical token ids. This port keeps the same arithmetic; only the
// loading differs (the table stays on disk, read on demand with ReadAt, so the
// resident memory is the tokenizer's vocabulary, not the 512 MB table).
//
// Known approximation, as in the spike: the model's normalizer is
// SentencePiece's precompiled nmt_nfkc charsmap; here it is Unicode NFKC,
// control characters to a space, runs of spaces collapsed.

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

const (
	// maxTokens is model2vec's truncation: a text is cut to its first 512 tokens.
	maxTokens = 512
	// maxEncodeRunes bounds the work for a very long text (an ODD mirror can be
	// 1,000,000 bytes). The first 512 tokens of a text lie well inside its first
	// 20,000 characters, so the vector is the same as for the whole text.
	maxEncodeRunes = 20000
)

// Model is a loaded model. It is safe for concurrent use.
type Model struct {
	id        string
	dim       int
	rows      int
	normalize bool
	tok       *unigram
	f         *os.File
	offset    int64
	pool      sync.Pool
}

// Open loads the installed model in dir: the install record, then the tokenizer
// and the weights' header. Reading the 512 MB table is left to Encode, row by
// row. ErrNotInstalled means there is no install record; any other error means
// the files do not match it (a size differs, a file is missing or malformed).
func Open(dir string) (*Model, error) {
	rec, err := ReadRecord(dir)
	if err != nil {
		return nil, err
	}
	for _, f := range rec.Files {
		st, err := os.Stat(filepath.Join(dir, f.Name))
		if err != nil {
			return nil, fmt.Errorf("semantic model: %w", err)
		}
		if st.Size() != f.Size {
			return nil, fmt.Errorf("semantic model: %s is %d bytes, the install record says %d (reinstall with `qbit-jay semantic install --force`)", f.Name, st.Size(), f.Size)
		}
	}
	var cfg struct {
		Normalize bool `json:"normalize"`
		HiddenDim int  `json:"hidden_dim"`
	}
	raw, err := os.ReadFile(filepath.Join(dir, ConfigFile))
	if err != nil {
		return nil, fmt.Errorf("semantic model: %w", err)
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("semantic model: %s: %w", ConfigFile, err)
	}
	tok, err := loadUnigram(filepath.Join(dir, TokenizerFile))
	if err != nil {
		return nil, fmt.Errorf("semantic model: tokenizer: %w", err)
	}
	f, err := os.Open(filepath.Join(dir, WeightsFile))
	if err != nil {
		return nil, fmt.Errorf("semantic model: %w", err)
	}
	m, err := newModel(f, cfg.Normalize, cfg.HiddenDim, tok)
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("semantic model: %s: %w", WeightsFile, err)
	}
	m.id = rec.ModelID()
	return m, nil
}

type safetensorsHeader map[string]struct {
	DType   string  `json:"dtype"`
	Shape   []int   `json:"shape"`
	Offsets []int64 `json:"data_offsets"`
}

func newModel(f *os.File, normalize bool, hiddenDim int, tok *unigram) (*Model, error) {
	var hl uint64
	if err := binary.Read(f, binary.LittleEndian, &hl); err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if hl == 0 || int64(hl) > st.Size()-8 || hl > 1<<24 {
		return nil, fmt.Errorf("unexpected safetensors header length %d", hl)
	}
	hb := make([]byte, hl)
	if _, err := io.ReadFull(f, hb); err != nil {
		return nil, err
	}
	var hdr safetensorsHeader
	if err := json.Unmarshal(hb, &hdr); err != nil {
		return nil, err
	}
	t, ok := hdr["embeddings"]
	if !ok || t.DType != "F32" || len(t.Shape) != 2 || len(t.Offsets) != 2 {
		return nil, fmt.Errorf("unexpected safetensors layout")
	}
	rows, dim := t.Shape[0], t.Shape[1]
	if rows <= 0 || dim <= 0 || dim > math.MaxUint16 || (hiddenDim != 0 && hiddenDim != dim) {
		return nil, fmt.Errorf("unexpected embedding table %d x %d (config hidden_dim %d)", rows, dim, hiddenDim)
	}
	base := 8 + int64(hl) + t.Offsets[0]
	if t.Offsets[1]-t.Offsets[0] != int64(rows)*int64(dim)*4 || base+int64(rows)*int64(dim)*4 > st.Size() {
		return nil, fmt.Errorf("the embedding table does not fit the file")
	}
	return &Model{dim: dim, rows: rows, normalize: normalize, tok: tok, f: f, offset: base}, nil
}

// ID is the model identity written to `embedding_model`: qbit:<name>@<sha prefix>.
func (m *Model) ID() string { return m.id }

// Dim is the vector dimension.
func (m *Model) Dim() int { return m.dim }

// Close releases the weights file.
func (m *Model) Close() error { return m.f.Close() }

// addRow adds row id, scaled by w, to dst. A row that cannot be read adds nothing.
func (m *Model) addRow(dst []float32, id int, w float32) {
	if id < 0 || id >= m.rows {
		return
	}
	bp, _ := m.pool.Get().(*[]byte)
	if bp == nil {
		b := make([]byte, m.dim*4)
		bp = &b
	}
	b := *bp
	if _, err := m.f.ReadAt(b, m.offset+int64(id)*int64(m.dim)*4); err == nil || err == io.EOF {
		for i := 0; i < m.dim; i++ {
			dst[i] += w * math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
		}
	}
	m.pool.Put(bp)
}

// tokens returns the token ids of text (unknown pieces removed, truncated).
func (m *Model) tokens(text string) []int {
	ids := m.tok.encode(text)
	out := ids[:0]
	for _, id := range ids {
		if id != m.tok.unk {
			out = append(out, id)
		}
	}
	if len(out) > maxTokens {
		out = out[:maxTokens]
	}
	return out
}

// Encode returns the embedding of text: the mean of its token vectors,
// normalized to length 1. A text with no known token (empty, or only characters
// the vocabulary does not have) gives the zero vector.
func (m *Model) Encode(text string) []float32 {
	out := make([]float32, m.dim)
	text = cutRunes(text, maxEncodeRunes)
	ids := m.tokens(text)
	if len(ids) == 0 {
		return out
	}
	w := 1 / float32(len(ids))
	for _, id := range ids {
		m.addRow(out, id, w)
	}
	if m.normalize {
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

// cutRunes returns the first n runes of s.
func cutRunes(s string, n int) string {
	if len(s) <= n { // at most n bytes: at most n runes
		return s
	}
	count := 0
	for i := range s {
		if count == n {
			return s[:i]
		}
		count++
	}
	return s
}

// ---- Unigram tokenizer ----

type unigram struct {
	pieces  map[string]int32 // piece -> id
	score   []float32
	unk     int
	maxRune int
	unkCost float32
}

// vocabEntry is one [piece, score] pair of tokenizer.json's vocabulary.
type vocabEntry struct {
	piece string
	score float64
}

func (e *vocabEntry) UnmarshalJSON(b []byte) error {
	var pair [2]json.RawMessage
	if err := json.Unmarshal(b, &pair); err != nil {
		return err
	}
	if err := json.Unmarshal(pair[0], &e.piece); err != nil {
		return err
	}
	var err error
	e.score, err = strconv.ParseFloat(strings.TrimSpace(string(pair[1])), 64)
	return err
}

func loadUnigram(path string) (*unigram, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var t struct {
		Model struct {
			Type  string       `json:"type"`
			UnkID int          `json:"unk_id"`
			Vocab []vocabEntry `json:"vocab"`
		} `json:"model"`
	}
	if err := json.Unmarshal(raw, &t); err != nil {
		return nil, err
	}
	if t.Model.Type != "Unigram" {
		return nil, fmt.Errorf("tokenizer type %q is not Unigram", t.Model.Type)
	}
	if len(t.Model.Vocab) == 0 {
		return nil, fmt.Errorf("tokenizer has no vocabulary")
	}
	u := &unigram{pieces: make(map[string]int32, len(t.Model.Vocab)), score: make([]float32, len(t.Model.Vocab)), unk: t.Model.UnkID}
	minScore := float32(0)
	for i, e := range t.Model.Vocab {
		u.pieces[e.piece] = int32(i)
		u.score[i] = float32(e.score)
		if i > 1 && float32(e.score) < minScore {
			minScore = float32(e.score)
		}
		if n := utf8.RuneCountInString(e.piece); n > u.maxRune {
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
	// Invalid UTF-8 becomes U+FFFD first, so that rune and byte offsets agree.
	s = norm.NFKC.String(strings.ToValidUTF8(s, "�"))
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
		pos += utf8.RuneLen(r)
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
