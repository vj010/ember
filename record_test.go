package ember

import (
	"bytes"
	"errors"
	"testing"
)

func recEqual(a, b Record) bool {
	return a.Kind == b.Kind && bytes.Equal(a.Key, b.Key) && bytes.Equal(a.Value, b.Value)
}

func TestRecordRoundTrip(t *testing.T) {
	tests := []struct {
		name string
		rec  Record
	}{
		{"simple", Record{KindPut, []byte("hi"), []byte("yo")}},
		{"empty key", Record{KindPut, []byte{}, []byte("v")}},
		{"empty value", Record{KindPut, []byte("k"), []byte{}}},
		{"empty both", Record{KindPut, nil, nil}},
		{"delete", Record{KindDelete, []byte("k"), nil}},
		{"binary", Record{KindPut, []byte{0, 255, 1}, []byte{0, 0, 255}}},
		{"len 127", Record{KindPut, bytes.Repeat([]byte("a"), 127), bytes.Repeat([]byte("b"), 127)}},
		{"len 128", Record{KindPut, bytes.Repeat([]byte("a"), 128), bytes.Repeat([]byte("b"), 128)}},
		{"len 16383", Record{KindPut, bytes.Repeat([]byte("a"), 16383), []byte("v")}},
		{"len 16384", Record{KindPut, bytes.Repeat([]byte("a"), 16384), []byte("v")}},
		{"1 MB value", Record{KindPut, []byte("big"), bytes.Repeat([]byte("x"), 1<<20)}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			enc := AppendRecord(nil, tc.rec)
			got, n, err := DecodeRecord(enc)
			if err != nil {
				t.Fatalf("DecodeRecord: %v", err)
			}
			if n != len(enc) {
				t.Fatalf("consumed %d bytes, encoded %d", n, len(enc))
			}
			if !recEqual(got, tc.rec) {
				t.Fatalf("got %+v, want %+v", got, tc.rec)
			}
		})
	}
}

func TestRecordBackToBack(t *testing.T) {
	a := Record{KindPut, []byte("one"), []byte("1")}
	b := Record{KindDelete, []byte("two"), nil}
	c := Record{KindPut, []byte("three"), []byte("333")}
	buf := AppendRecord(nil, a)
	buf = AppendRecord(buf, b) // AppendRecord must extend a non-empty dst
	buf = AppendRecord(buf, c)

	for _, want := range []Record{a, b, c} {
		got, n, err := DecodeRecord(buf)
		if err != nil {
			t.Fatalf("DecodeRecord: %v", err)
		}
		if !recEqual(got, want) {
			t.Fatalf("got %+v, want %+v", got, want)
		}
		buf = buf[n:]
	}
	if len(buf) != 0 {
		t.Fatalf("%d bytes left over", len(buf))
	}
}

func TestDecodeDoesNotAliasInput(t *testing.T) {
	enc := AppendRecord(nil, Record{KindPut, []byte("key"), []byte("value")})
	got, _, err := DecodeRecord(enc)
	if err != nil {
		t.Fatal(err)
	}
	for i := range enc {
		enc[i] = 0xFF // destroy the source buffer
	}
	if string(got.Key) != "key" || string(got.Value) != "value" {
		t.Fatalf("decoded record changed when input was reused: %+v", got)
	}
}

// A torn write leaves a prefix of a record: it must always be ErrShortBuffer.
func TestDecodeTruncated(t *testing.T) {
	recs := []Record{
		{KindPut, []byte("hello"), []byte("world")},
		{KindPut, nil, nil},
		{KindDelete, []byte("k"), nil},
		{KindPut, bytes.Repeat([]byte("k"), 300), bytes.Repeat([]byte("v"), 300)}, // 2-byte varints
	}
	for _, r := range recs {
		enc := AppendRecord(nil, r)
		for i := 0; i < len(enc); i++ {
			if _, n, err := DecodeRecord(enc[:i]); !errors.Is(err, ErrShortBuffer) || n != 0 {
				t.Fatalf("prefix %d/%d: got n=%d err=%v, want n=0 ErrShortBuffer", i, len(enc), n, err)
			}
		}
	}
}

// Flipping any single bit must never produce a successful decode (and never panic).
func TestDecodeBitFlips(t *testing.T) {
	enc := AppendRecord(nil, Record{KindPut, []byte("hello"), []byte("world")})
	for bit := 0; bit < len(enc)*8; bit++ {
		c := bytes.Clone(enc)
		c[bit/8] ^= 1 << (bit % 8)
		if rec, _, err := DecodeRecord(c); err == nil {
			t.Fatalf("flipping bit %d decoded successfully: %+v", bit, rec)
		}
	}
}

// Lengths come from untrusted bytes. Claiming absurd sizes must fail fast
// with an error, not panic, overflow, or try to allocate terabytes.
func TestDecodeHugeLengths(t *testing.T) {
	uv := func(x uint64) []byte {
		var b []byte
		for x >= 0x80 {
			b = append(b, byte(x)|0x80)
			x >>= 7
		}
		return append(b, byte(x))
	}
	crc := []byte{0, 0, 0, 0}
	build := func(keyLen, valLen uint64) []byte {
		b := append([]byte{}, crc...)
		b = append(b, uv(keyLen)...)
		b = append(b, uv(valLen)...)
		return append(b, byte(KindPut), 'x', 'y')
	}
	tests := []struct {
		name string
		data []byte
	}{
		{"keyLen 1<<40", build(1<<40, 0)},
		{"keyLen 1<<62", build(1<<62, 0)},
		{"keyLen 1<<63", build(1<<63, 0)},
		{"keyLen max", build(^uint64(0), 0)},
		{"valLen 1<<40", build(0, 1<<40)},
		{"valLen max", build(0, ^uint64(0))},
		{"sum wraps uint64", build(^uint64(0), 3)},
		{"sum wraps uint64 (2)", build(1<<63, 1<<63)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := DecodeRecord(tc.data); err == nil {
				t.Fatal("expected an error")
			}
		})
	}

	t.Run("varint overflow", func(t *testing.T) {
		data := append([]byte{0, 0, 0, 0}, bytes.Repeat([]byte{0xFF}, 12)...)
		if _, _, err := DecodeRecord(data); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("got %v, want ErrCorrupt", err)
		}
	})
}

func TestDecodeUnknownKind(t *testing.T) {
	for _, k := range []Kind{0, 3, 9, 255} {
		enc := AppendRecord(nil, Record{k, []byte("k"), []byte("v")})
		if _, _, err := DecodeRecord(enc); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("kind %d: got %v, want ErrCorrupt", k, err)
		}
	}
}

func TestDecodeEmptyAndTiny(t *testing.T) {
	for n := 0; n <= 5; n++ {
		if _, _, err := DecodeRecord(make([]byte, n)); err == nil {
			t.Fatalf("%d zero bytes decoded successfully", n)
		}
	}
	if _, _, err := DecodeRecord(nil); !errors.Is(err, ErrShortBuffer) {
		t.Fatalf("nil input: got %v, want ErrShortBuffer", err)
	}
}

func FuzzDecodeRecord(f *testing.F) {
	f.Add(AppendRecord(nil, Record{KindPut, []byte("k"), []byte("v")}))
	f.Add(AppendRecord(nil, Record{KindDelete, []byte("key"), nil}))
	f.Add(AppendRecord(nil, Record{KindPut, nil, nil}))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		rec, n, err := DecodeRecord(data)
		if err != nil {
			if n != 0 {
				t.Fatalf("error with n=%d", n)
			}
			return
		}
		if n <= 0 || n > len(data) {
			t.Fatalf("bad n=%d for len %d", n, len(data))
		}
		// Anything that decodes must re-encode to exactly the bytes consumed.
		if !bytes.Equal(AppendRecord(nil, rec), data[:n]) {
			t.Fatalf("round trip mismatch")
		}
	})
}
