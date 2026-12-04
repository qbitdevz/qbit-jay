package semantic

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"math"
	"os"
	"path/filepath"
	"sync/atomic"
	"unicode/utf8"
)

// The compact tokenizer file (M4 L9). Decoding the 18 MB tokenizer.json (500,353
// pieces, each through UnmarshalJSON, into a Go map) took about a second on every
// first call of a one-shot `qbit-jay search`. The same vocabulary is kept as one
// byte slice that is read in a few milliseconds and searched in place:
//
//	header (72 bytes, little-endian)
//	  0  magic "QJT1"
//	  4  version 2
//	  8  n          number of pieces (ids 0..n-1)
//	  12 tableSize  slots of the hash table, a power of two
//	  16 unk        id of the unknown piece
//	  20 maxRune    longest piece, in runes
//	  24 unkCost    float32
//	  28 blobLen    bytes of piece text
//	  32 crc        CRC-32 (IEEE) of everything after the header
//	  36 reserved
//	  40 source     SHA-256 of the key of the tokenizer.json it was built from
//	scores   n x float32
//	offsets  (n+1) x uint32 into the blob
//	blob     the pieces' bytes
//	padding  to a multiple of 4
//	table    tableSize x (uint32 id+1, uint32 hash): id+1 = 0 is empty (open addressing,
//	         FNV-1a, linear probing; the stored hash saves comparing the text of a collision)
//
// The file is a cache of tokenizer.json, not a second source: it is keyed to the
// install record's sha256 of the JSON, checked with a CRC, and rebuilt from the
// JSON when it is missing, stale or damaged. The vocabulary semantics are the
// map's: of two entries with the same piece the later id wins, and the scores are
// float32 of the JSON's float64, so the token ids do not change.

const (
	// TokenizerCache is the name of the compact tokenizer file in the model directory.
	TokenizerCache = "tokenizer.bin"

	compactMagic      = "QJT1"
	compactVersion    = 2
	compactHeaderSize = 72
)

// tokenizerJSONLoads counts the parses of tokenizer.json (tests assert that a
// warm open does none).
var tokenizerJSONLoads atomic.Int64

// compactVocab is the vocabulary in its file form: a slice read in place.
type compactVocab struct {
	data    []byte
	srcKey  string
	n       int
	mask    uint32
	scores  []byte // n x float32
	offsets []byte // (n+1) x uint32
	blob    []byte
	table   []byte // tableSize x (id+1, hash)
}

func keyDigest(key string) [32]byte { return sha256.Sum256([]byte(key)) }

const (
	fnvOffset = uint32(2166136261)
	fnvPrime  = uint32(16777619)
)

func fnv1a(s string) uint32 {
	h := fnvOffset
	for i := 0; i < len(s); i++ {
		h ^= uint32(s[i])
		h *= fnvPrime
	}
	return h
}

// buildCompact serializes a vocabulary. key identifies the tokenizer.json it
// comes from.
func buildCompact(vocab []vocabEntry, unk int, key string) []byte {
	n := len(vocab)
	final := make(map[string]int32, n) // the later id of a repeated piece wins
	var blobLen int
	maxRune := 0
	minScore := float32(0)
	for i, e := range vocab {
		final[e.piece] = int32(i)
		blobLen += len(e.piece)
		if r := utf8.RuneCountInString(e.piece); r > maxRune {
			maxRune = r
		}
		if sc := float32(e.score); i > 1 && sc < minScore {
			minScore = sc
		}
	}
	tableSize := 1
	for tableSize < 2*n {
		tableSize <<= 1
	}
	padded := (blobLen + 3) &^ 3
	total := compactHeaderSize + n*4 + (n+1)*4 + padded + tableSize*8
	b := make([]byte, total)
	scores := b[compactHeaderSize:]
	offsets := b[compactHeaderSize+n*4:]
	blob := b[compactHeaderSize+n*4+(n+1)*4:]
	table := b[compactHeaderSize+n*4+(n+1)*4+padded:]
	pos := 0
	for i, e := range vocab {
		binary.LittleEndian.PutUint32(scores[i*4:], math.Float32bits(float32(e.score)))
		binary.LittleEndian.PutUint32(offsets[i*4:], uint32(pos))
		copy(blob[pos:], e.piece)
		pos += len(e.piece)
	}
	binary.LittleEndian.PutUint32(offsets[n*4:], uint32(pos))
	mask := uint32(tableSize - 1)
	for piece, id := range final {
		hash := fnv1a(piece)
		for h := hash & mask; ; h = (h + 1) & mask {
			if binary.LittleEndian.Uint32(table[h*8:]) == 0 {
				binary.LittleEndian.PutUint32(table[h*8:], uint32(id)+1)
				binary.LittleEndian.PutUint32(table[h*8+4:], hash)
				break
			}
		}
	}
	copy(b, compactMagic)
	binary.LittleEndian.PutUint32(b[4:], compactVersion)
	binary.LittleEndian.PutUint32(b[8:], uint32(n))
	binary.LittleEndian.PutUint32(b[12:], uint32(tableSize))
	binary.LittleEndian.PutUint32(b[16:], uint32(int32(unk)))
	binary.LittleEndian.PutUint32(b[20:], uint32(maxRune))
	binary.LittleEndian.PutUint32(b[24:], math.Float32bits(minScore-10))
	binary.LittleEndian.PutUint32(b[28:], uint32(blobLen))
	binary.LittleEndian.PutUint32(b[32:], crc32.ChecksumIEEE(b[compactHeaderSize:]))
	d := keyDigest(key)
	copy(b[40:], d[:])
	return b
}

var errCompact = errors.New("tokenizer cache is not valid")

// unigramFromCompact reads a compact file; key must be the one it was built with.
func unigramFromCompact(b []byte, key string) (*unigram, error) {
	if len(b) < compactHeaderSize || string(b[:4]) != compactMagic || binary.LittleEndian.Uint32(b[4:]) != compactVersion {
		return nil, errCompact
	}
	d := keyDigest(key)
	if string(b[40:72]) != string(d[:]) {
		return nil, fmt.Errorf("%w: built from another tokenizer.json", errCompact)
	}
	n := int(binary.LittleEndian.Uint32(b[8:]))
	tableSize := int(binary.LittleEndian.Uint32(b[12:]))
	blobLen := int(binary.LittleEndian.Uint32(b[28:]))
	if n <= 0 || tableSize <= 0 || tableSize&(tableSize-1) != 0 || n > 1<<26 || blobLen < 0 {
		return nil, errCompact
	}
	padded := (blobLen + 3) &^ 3
	if len(b) != compactHeaderSize+n*4+(n+1)*4+padded+tableSize*8 {
		return nil, fmt.Errorf("%w: wrong size", errCompact)
	}
	if crc32.ChecksumIEEE(b[compactHeaderSize:]) != binary.LittleEndian.Uint32(b[32:]) {
		return nil, fmt.Errorf("%w: checksum", errCompact)
	}
	c := &compactVocab{data: b, srcKey: key, n: n, mask: uint32(tableSize - 1)}
	c.scores = b[compactHeaderSize : compactHeaderSize+n*4]
	c.offsets = b[compactHeaderSize+n*4 : compactHeaderSize+n*4+(n+1)*4]
	base := compactHeaderSize + n*4 + (n+1)*4
	c.blob = b[base : base+blobLen]
	c.table = b[base+padded:]
	if int(binary.LittleEndian.Uint32(c.offsets[n*4:])) != blobLen {
		return nil, errCompact
	}
	return &unigram{
		c:       c,
		unk:     int(int32(binary.LittleEndian.Uint32(b[16:]))),
		maxRune: int(binary.LittleEndian.Uint32(b[20:])),
		unkCost: math.Float32frombits(binary.LittleEndian.Uint32(b[24:])),
	}, nil
}

// lookup returns the id of piece.
func (c *compactVocab) lookup(piece string) (int32, bool) { return c.lookupHashed(fnv1a(piece), piece) }

// lookupHashed is lookup for a caller that has the FNV-1a hash of piece already
// (the tokenizer extends it one rune at a time).
func (c *compactVocab) lookupHashed(hash uint32, piece string) (int32, bool) {
	for h := hash & c.mask; ; h = (h + 1) & c.mask {
		v := binary.LittleEndian.Uint32(c.table[h*8:])
		if v == 0 {
			return 0, false
		}
		if binary.LittleEndian.Uint32(c.table[h*8+4:]) != hash {
			continue
		}
		id := int(v - 1)
		lo := binary.LittleEndian.Uint32(c.offsets[id*4:])
		hi := binary.LittleEndian.Uint32(c.offsets[(id+1)*4:])
		if string(c.blob[lo:hi]) == piece {
			return int32(id), true
		}
	}
}

// scoreOf is the score of piece id.
func (c *compactVocab) scoreOf(id int32) float32 {
	return math.Float32frombits(binary.LittleEndian.Uint32(c.scores[int(id)*4:]))
}

// loadUnigramJSON parses tokenizer.json (the slow path) into the compact form.
func loadUnigramJSON(path, key string) (*unigram, error) {
	tokenizerJSONLoads.Add(1)
	vocab, unk, err := parseTokenizerJSON(path)
	if err != nil {
		return nil, err
	}
	return unigramFromCompact(buildCompact(vocab, unk, key), key)
}

// loadTokenizer returns the tokenizer of the model in dir: from the compact
// cache when it is valid for key, else from tokenizer.json, writing the cache
// (best effort: a read-only directory only costs the next open the parse).
func loadTokenizer(dir, key string) (*unigram, error) {
	cache := filepath.Join(dir, TokenizerCache)
	if b, err := os.ReadFile(cache); err == nil {
		if u, err := unigramFromCompact(b, key); err == nil {
			return u, nil
		}
	}
	u, err := loadUnigramJSON(filepath.Join(dir, TokenizerFile), key)
	if err != nil {
		return nil, err
	}
	writeFileAtomic(cache, u.c.data)
	return u, nil
}

// writeFileAtomic writes name through a temporary file in the same directory;
// failures are ignored (the file is a cache).
func writeFileAtomic(name string, data []byte) {
	tmp, err := os.CreateTemp(filepath.Dir(name), filepath.Base(name)+".*.tmp")
	if err != nil {
		return
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr != nil || cerr != nil || os.Rename(tmp.Name(), name) != nil {
		_ = os.Remove(tmp.Name())
		return
	}
	_ = os.Chmod(name, 0o644)
}
