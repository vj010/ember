package ember

import (
	"bytes"
	"fmt"
	"math/rand"
	"sort"
	"testing"
	"time"
)

func TestSkipListDev(t *testing.T) {
	s := NewSkipList()
	if s.Len() != 0 {
		t.Fatalf("Len = %d, want 0", s.Len())
	}
	if _, ok := s.Get([]byte("x")); ok {
		t.Fatal("Get on empty list found something")
	}
	if _, ok := s.Get(nil); ok {
		t.Fatal("Get(nil) on empty list found something")
	}
	s.Put([]byte{}, []byte("1"))
	// s.Put([]byte("vj1"), []byte("2"))
	// s.Put([]byte("vj3"), []byte("2"))

}

func TestSkipListEmpty(t *testing.T) {
	s := NewSkipList()
	if s.Len() != 0 {
		t.Fatalf("Len = %d, want 0", s.Len())
	}
	if _, ok := s.Get([]byte("x")); ok {
		t.Fatal("Get on empty list found something")
	}
	if _, ok := s.Get(nil); ok {
		t.Fatal("Get(nil) on empty list found something")
	}
}

func TestSkipListPutGet(t *testing.T) {
	tests := []struct {
		name       string
		key, value []byte
	}{
		{"simple", []byte("k"), []byte("v")},
		{"empty value", []byte("k"), []byte{}},
		{"nil value", []byte("k"), nil},
		{"empty key", []byte{}, []byte("v")},
		{"binary", []byte{0, 255, 1}, []byte{0, 0}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := NewSkipList()
			s.Put(tc.key, tc.value)
			got, ok := s.Get(tc.key)
			if !ok {
				t.Fatal("key not found")
			}
			if !bytes.Equal(got, tc.value) {
				t.Fatalf("got %q, want %q", got, tc.value)
			}
			if got == nil {
				t.Fatal("present key returned a nil value; want non-nil (empty) slice")
			}
			if s.Len() != 1 {
				t.Fatalf("Len = %d, want 1", s.Len())
			}
		})
	}
}

func TestSkipListOverwrite(t *testing.T) {
	s := NewSkipList()
	s.Put([]byte("k"), []byte("one"))
	s.Put([]byte("k"), []byte("two"))
	if got, _ := s.Get([]byte("k")); string(got) != "two" {
		t.Fatalf("got %q, want two", got)
	}
	if s.Len() != 1 {
		t.Fatalf("overwrite changed Len to %d, want 1", s.Len())
	}
}

func TestSkipListMissingKeys(t *testing.T) {
	s := NewSkipList()
	for _, k := range []string{"b", "d", "f"} {
		s.Put([]byte(k), []byte(k))
	}
	// keys before, between, and after the stored ones, and prefixes of stored keys
	for _, k := range []string{"a", "c", "e", "g", "", "bb", "dd"} {
		if _, ok := s.Get([]byte(k)); ok {
			t.Fatalf("Get(%q) found a key that was never stored", k)
		}
	}
}

func TestSkipListCopiesKeyAndValue(t *testing.T) {
	s := NewSkipList()
	k, v := []byte("key"), []byte("value")
	s.Put(k, v)
	k[0], v[0] = 'X', 'X' // caller reuses its buffers
	got, ok := s.Get([]byte("key"))
	if !ok || string(got) != "value" {
		t.Fatalf("stored data changed after caller mutated inputs: %q %v", got, ok)
	}
	got[0] = 'Z' // caller mutates what Get returned
	again, _ := s.Get([]byte("key"))
	if string(again) != "value" {
		t.Fatalf("Get leaked internal slice: %q", again)
	}
}

// Keys must be ordered bytewise, not numerically or by length.
func TestSkipListByteOrdering(t *testing.T) {
	s := NewSkipList()
	keys := [][]byte{{0xFF}, {}, {0x00}, {0x00, 0x00}, []byte("10"), []byte("9"), []byte("a"), []byte("ab"), []byte("b")}
	for i, k := range keys {
		s.Put(k, []byte{byte(i)})
		// s.Print()
	}
	for i, k := range keys {
		got, ok := s.Get(k)
		if !ok || !bytes.Equal(got, []byte{byte(i)}) {
			t.Fatalf("key %v: got %v ok=%v", k, got, ok)
		}
	}
	if s.Len() != len(keys) {
		t.Fatalf("Len = %d, want %d", s.Len(), len(keys))
	}
}

// Compare against a plain Go map under random operations.
func TestSkipListMatchesMap(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	s := NewSkipList()
	model := map[string][]byte{}
	for i := 0; i < 20; i++ {
		k := []byte(fmt.Sprintf("key-%d", rng.Intn(20))) // many overwrites
		if rng.Intn(3) > 0 {
			v := make([]byte, rng.Intn(20))
			rng.Read(v)
			s.Put(k, v)
			model[string(k)] = v
		} else {
			got, ok := s.Get(k)
			want, wantOK := model[string(k)]
			if ok != wantOK || !bytes.Equal(got, want) {
				s.Print()
				t.Fatalf("op %d: Get(%q) = %v,%v want %v,%v", i, k, got, ok, want, wantOK)
			}
		}
	}
	if s.Len() != len(model) {
		t.Fatalf("Len = %d, model has %d", s.Len(), len(model))
	}
	for k, want := range model {
		got, ok := s.Get([]byte(k))
		if !ok || !bytes.Equal(got, want) {
			t.Fatalf("final check %q: got %v ok=%v want %v", k, got, ok, want)
		}
	}
}

// Sorted and reverse-sorted insertion are the worst cases for naive structures.
// A skiplist must stay O(log n), so 200k inserts should take well under a few seconds.
func TestSkipListScalesLogarithmically(t *testing.T) {
	const n = 200_000
	orders := map[string]func(i int) int{
		"ascending":  func(i int) int { return i },
		"descending": func(i int) int { return n - i },
	}
	for name, order := range orders {
		t.Run(name, func(t *testing.T) {
			s := NewSkipList()
			start := time.Now()
			for i := 0; i < n; i++ {
				s.Put([]byte(fmt.Sprintf("%09d", order(i))), []byte("v"))
			}
			for i := 0; i < n; i += 97 {
				if _, ok := s.Get([]byte(fmt.Sprintf("%09d", order(i)))); !ok {
					t.Fatalf("missing key %d", order(i))
				}
			}
			if s.Len() != n {
				t.Fatalf("Len = %d, want %d", s.Len(), n)
			}
			if d := time.Since(start); d > 5*time.Second {
				t.Fatalf("%d inserts took %v; is lookup O(n) instead of O(log n)?", n, d)
			}
		})
	}
}

func TestSkipListApproxSize(t *testing.T) {
	s := NewSkipList()
	if s.ApproxSize() != 0 {
		t.Fatalf("empty ApproxSize = %d, want 0", s.ApproxSize())
	}
	s.Put([]byte("aaaa"), bytes.Repeat([]byte("v"), 100))
	one := s.ApproxSize()
	if one < 104 {
		t.Fatalf("ApproxSize = %d, must be at least key+value bytes (104)", one)
	}
	s.Put([]byte("bbbb"), bytes.Repeat([]byte("v"), 100))
	two := s.ApproxSize()
	if two < one+104 {
		t.Fatalf("ApproxSize grew from %d to %d; want at least +104", one, two)
	}
	// Overwriting with a bigger value must grow the estimate by the difference.
	s.Put([]byte("bbbb"), bytes.Repeat([]byte("v"), 500))
	if three := s.ApproxSize(); three < two+400 {
		t.Fatalf("ApproxSize after bigger overwrite = %d, want >= %d", three, two+400)
	}
	// The estimate is used to decide when to flush: it must never exceed a sane bound.
	if bound := 3 * (4 + 500 + 100) * 3; s.ApproxSize() > bound {
		t.Fatalf("ApproxSize = %d looks wildly inflated (bound %d)", s.ApproxSize(), bound)
	}
}

func TestSkipListManyKeysSorted(t *testing.T) {
	// Insert shuffled keys, then verify every key is retrievable (a broken
	// level-pointer update typically loses keys only for some insertion orders).
	for seed := int64(0); seed < 20; seed++ {
		rng := rand.New(rand.NewSource(seed))
		keys := make([]string, 500)
		for i := range keys {
			keys[i] = fmt.Sprintf("%04d", i)
		}
		rng.Shuffle(len(keys), func(i, j int) { keys[i], keys[j] = keys[j], keys[i] })
		s := NewSkipList()
		for _, k := range keys {
			s.Put([]byte(k), []byte(k))
		}
		sort.Strings(keys)
		for _, k := range keys {
			if got, ok := s.Get([]byte(k)); !ok || string(got) != k {
				t.Fatalf("seed %d: key %s lost (got %q ok=%v)", seed, k, got, ok)
			}
		}
	}
}

func BenchmarkSkipListPut(b *testing.B) {
	keys := make([][]byte, b.N)
	for i := range keys {
		keys[i] = []byte(fmt.Sprintf("%016d", rand.Int63()))
	}
	s := NewSkipList()
	v := bytes.Repeat([]byte("v"), 100)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s.Put(keys[i], v)
	}
}

func BenchmarkSkipListGet(b *testing.B) {
	const n = 100_000
	s := NewSkipList()
	keys := make([][]byte, n)
	for i := range keys {
		keys[i] = []byte(fmt.Sprintf("%016d", rand.Int63()))
		s.Put(keys[i], []byte("v"))
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s.Get(keys[i%n])
	}
}
