package ember

import (
	"fmt"
	"testing"
)

func filledSkipList(n int) *SkipList {
	s := NewSkipList()
	for i := 0; i < n; i++ {
		s.Put([]byte(fmt.Sprintf("key-%06d", i)), []byte("value"))
	}
	return s
}

// A flush walks every entry in the memtable. If reading an entry allocates, a 64 MB
// memtable means millions of short-lived objects for the garbage collector.
func TestIteratorDoesNotAllocate(t *testing.T) {
	s := filledSkipList(1000)
	allocs := testing.AllocsPerRun(20, func() {
		it := s.NewIterator()
		for it.SeekToFirst(); it.Valid(); it.Next() {
			_ = it.Key()
			_ = it.Value()
			_ = it.Kind()
		}
	})
	// One allocation is allowed for NewIterator itself.
	if allocs > 1 {
		t.Fatalf("iterating 1000 entries made %v allocations per run, want at most 1", allocs)
	}
}

func TestSeekDoesNotAllocate(t *testing.T) {
	s := filledSkipList(1000)
	it := s.NewIterator()
	target := []byte("key-000500")
	if allocs := testing.AllocsPerRun(100, func() { it.Seek(target) }); allocs != 0 {
		t.Fatalf("Seek made %v allocations per call, want 0", allocs)
	}
}

// Get is a public API and must hand out a copy (Day 5): exactly one allocation.
func TestGetAllocatesExactlyTheCopy(t *testing.T) {
	s := filledSkipList(1000)
	target := []byte("key-000500")
	if allocs := testing.AllocsPerRun(100, func() { s.Get(target) }); allocs != 1 {
		t.Fatalf("Get made %v allocations per call, want exactly 1 (the returned copy)", allocs)
	}
}

func BenchmarkSkipListIterate(b *testing.B) {
	s := filledSkipList(100_000)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		it := s.NewIterator()
		for it.SeekToFirst(); it.Valid(); it.Next() {
			_ = it.Key()
			_ = it.Value()
		}
	}
}

func BenchmarkSkipListSeek(b *testing.B) {
	s := filledSkipList(100_000)
	it := s.NewIterator()
	keys := make([][]byte, 1024)
	for i := range keys {
		keys[i] = []byte(fmt.Sprintf("key-%06d", (i*97)%100_000))
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		it.Seek(keys[i%len(keys)])
	}
}
