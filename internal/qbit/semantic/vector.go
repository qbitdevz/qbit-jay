package semantic

import (
	"container/heap"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sort"
)

// Vector format of the reserved `embedding` column: an 8-byte header, then the
// components as little-endian float32.
//
//	bytes 0-3  magic "QJV1"
//	byte  4    kind: 1 = float32
//	byte  5    reserved, zero
//	bytes 6-7  dimension, little-endian uint16
//
// Anything else in the column (an Engram cache written by upstream's draft
// semantic search is JSON) fails the magic and is never read as a vector.
const (
	vectorMagic = "QJV1"
	kindFloat32 = 1
	// VectorHeaderSize is the size of the header in front of the components.
	VectorHeaderSize = 8
)

// EncodeVector returns the column value of v.
func EncodeVector(v []float32) []byte {
	b := make([]byte, VectorHeaderSize+len(v)*4)
	copy(b, vectorMagic)
	b[4] = kindFloat32
	binary.LittleEndian.PutUint16(b[6:], uint16(len(v)))
	for i, x := range v {
		binary.LittleEndian.PutUint32(b[VectorHeaderSize+i*4:], math.Float32bits(x))
	}
	return b
}

// ErrBadVector is returned for a column value that is not a vector of this
// format and dimension.
var ErrBadVector = errors.New("not a qbit-jay embedding vector")

// DecodeVector parses a column value of the given dimension.
func DecodeVector(b []byte, dim int) ([]float32, error) {
	out := make([]float32, dim)
	if err := DecodeVectorInto(out, b); err != nil {
		return nil, err
	}
	return out, nil
}

// DecodeVectorInto parses b into dst, whose length is the expected dimension.
func DecodeVectorInto(dst []float32, b []byte) error {
	if len(b) < VectorHeaderSize || string(b[:4]) != vectorMagic || b[4] != kindFloat32 {
		return ErrBadVector
	}
	if got := int(binary.LittleEndian.Uint16(b[6:])); got != len(dst) {
		return fmt.Errorf("%w: dimension %d, want %d", ErrBadVector, got, len(dst))
	}
	if len(b) != VectorHeaderSize+len(dst)*4 {
		return fmt.Errorf("%w: %d bytes for dimension %d", ErrBadVector, len(b), len(dst))
	}
	for i := range dst {
		dst[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[VectorHeaderSize+i*4:]))
	}
	return nil
}

// Dot is the inner product of two equal-length vectors; for the normalized
// vectors of Model.Encode it is their cosine.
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

// Hit is one scored memory.
type Hit struct {
	ID    int64
	Score float32
}

// TopK keeps the k best hits of a scan in O(k) memory: higher score first, and
// among equal scores the lower id first, so a result never depends on the order
// the rows were visited in.
type TopK struct {
	k int
	h hitHeap
}

// NewTopK returns an empty selection of at most k hits.
func NewTopK(k int) *TopK { return &TopK{k: k} }

// worse reports whether a ranks below b.
func worse(a, b Hit) bool {
	if a.Score != b.Score {
		return a.Score < b.Score
	}
	return a.ID > b.ID
}

type hitHeap []Hit // the worst kept hit is at the root

func (h hitHeap) Len() int           { return len(h) }
func (h hitHeap) Less(i, j int) bool { return worse(h[i], h[j]) }
func (h hitHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *hitHeap) Push(x any)        { *h = append(*h, x.(Hit)) }
func (h *hitHeap) Pop() any {
	old := *h
	n := len(old)
	x := old[n-1]
	*h = old[:n-1]
	return x
}

// Add offers a hit.
func (t *TopK) Add(id int64, score float32) {
	if t.k <= 0 {
		return
	}
	hit := Hit{ID: id, Score: score}
	if len(t.h) < t.k {
		heap.Push(&t.h, hit)
		return
	}
	if worse(t.h[0], hit) {
		t.h[0] = hit
		heap.Fix(&t.h, 0)
	}
}

// Sorted returns the kept hits, best first, or nil when there are none.
func (t *TopK) Sorted() []Hit {
	if len(t.h) == 0 {
		return nil
	}
	out := append([]Hit(nil), t.h...)
	sort.Slice(out, func(i, j int) bool { return worse(out[j], out[i]) })
	return out
}
