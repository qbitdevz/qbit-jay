package semantic

import (
	"math"
	"testing"
)

func TestVectorRoundTrip(t *testing.T) {
	in := []float32{0.5, -1.25, 0, 3.0e-7, float32(math.Pi)}
	b := EncodeVector(in)
	if len(b) != VectorHeaderSize+len(in)*4 {
		t.Fatalf("len = %d", len(b))
	}
	out, err := DecodeVector(b, len(in))
	if err != nil {
		t.Fatal(err)
	}
	for i := range in {
		if out[i] != in[i] {
			t.Fatalf("component %d: %v != %v", i, out[i], in[i])
		}
	}
}

func TestDecodeVectorRejectsForeignAndDamagedBlobs(t *testing.T) {
	good := EncodeVector([]float32{1, 2, 3})
	for name, blob := range map[string][]byte{
		"empty":       nil,
		"short":       good[:5],
		"bad magic":   append([]byte("XXXX"), good[4:]...),
		"truncated":   good[:len(good)-1],
		"extra bytes": append(append([]byte{}, good...), 0),
		"json cache":  []byte(`{"version":1,"model":"x","vector":[0.1,0.2,0.3]}`),
	} {
		if _, err := DecodeVector(blob, 3); err == nil {
			t.Errorf("%s: decoded", name)
		}
	}
	if _, err := DecodeVector(good, 4); err == nil {
		t.Error("a dimension that differs from the model's was accepted")
	}
}

func TestTopKKeepsTheBestInOrderWithStableTies(t *testing.T) {
	k := NewTopK(3)
	for i, s := range []float32{0.1, 0.9, 0.5, 0.9, 0.7, 0.2} {
		k.Add(int64(i+1), s)
	}
	got := k.Sorted()
	want := []int64{2, 4, 5} // 0.9 (id 2), 0.9 (id 4: a tie keeps the lower id first), 0.7
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i].ID != want[i] {
			t.Fatalf("got %v, want ids %v", got, want)
		}
	}
	if NewTopK(0).Sorted() != nil {
		t.Fatal("k=0 keeps nothing")
	}
}

func TestNormalizeText(t *testing.T) {
	for in, want := range map[string]string{
		"  Hello,   world!  ": "Hello , world !",
		"a\tb\nc":             "a b c",
		"ﬁnal ①":              "final 1",
		"x+y=z":               "x + y = z",
		"":                    "",
	} {
		if got := normalizeText(in); got != want {
			t.Errorf("normalizeText(%q) = %q, want %q", in, got, want)
		}
	}
}
