package ember

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

// Compile-time check: the skiplist iterator can feed the writer directly.
var _ EntryIterator = (*Iterator)(nil)

// sliceIter feeds the writer from a plain slice, so these tests do not depend on the skiplist.
type sliceIter struct {
	recs []Record
	i    int
}

func (s *sliceIter) Valid() bool   { return s.i < len(s.recs) }
func (s *sliceIter) Next()         { s.i++ }
func (s *sliceIter) Key() []byte   { return s.recs[s.i].Key }
func (s *sliceIter) Value() []byte { return s.recs[s.i].Value }
func (s *sliceIter) Kind() Kind    { return s.recs[s.i].Kind }

func sampleEntries() []Record {
	return []Record{
		{KindPut, []byte(""), []byte("empty key")},
		{KindPut, []byte("a"), []byte("1")},
		{KindPut, []byte("b"), []byte{}},
		{KindPut, []byte("bb"), bytes.Repeat([]byte("x"), 300)}, // 2-byte varint length
		{KindDelete, []byte("c"), nil},
		{KindPut, []byte("d"), []byte{0, 1, 2, 255}},
		{KindDelete, []byte("e"), nil},
		{KindPut, []byte{0xFF}, []byte("last")},
	}
}

func writeSST(t *testing.T, path string, recs []Record) SSTableInfo {
	t.Helper()
	info, err := WriteSSTable(path, &sliceIter{recs: recs})
	if err != nil {
		t.Fatalf("WriteSSTable: %v", err)
	}
	return info
}

var sstMagic = []byte("EMBERSST")

// parsed is the file decoded by hand, straight from the format in the lesson. It does not use
// your reader (that is Day 10), so these tests check the bytes your writer really produced.
type parsed struct {
	records     []Record
	offsets     []int // start offset of every data record
	indexKeys   [][]byte
	indexOffs   []int
	indexOffset int
	count       int
}

func parseSST(t *testing.T, raw []byte) parsed {
	t.Helper()
	if len(raw) < footerSize {
		t.Fatalf("file is %d bytes, shorter than the %d-byte footer", len(raw), footerSize)
	}
	f := raw[len(raw)-footerSize:]
	if !bytes.Equal(f[24:32], sstMagic) {
		t.Fatalf("footer magic = %q, want %q", f[24:32], sstMagic)
	}
	if got, want := binary.LittleEndian.Uint32(f[20:24]), crc32.Checksum(f[:20], crc32Table); got != want {
		t.Fatalf("footer crc = %08x, want %08x", got, want)
	}
	p := parsed{
		indexOffset: int(binary.LittleEndian.Uint64(f[0:8])),
		count:       int(binary.LittleEndian.Uint64(f[8:16])),
	}
	indexEnd := len(raw) - footerSize
	if p.indexOffset < 0 || p.indexOffset > indexEnd {
		t.Fatalf("index offset %d is outside the file (index must end at %d)", p.indexOffset, indexEnd)
	}
	// fmt.Printf("indexOffset=%d, indexEnd=%d\n", p.indexOffset, indexEnd)
	index := raw[p.indexOffset:indexEnd]
	// fmt.Printf("index bytes(test): %d\n", len(index))
	if got, want := binary.LittleEndian.Uint32(f[16:20]), crc32.Checksum(index, crc32Table); got != want {
		t.Fatalf("index crc = %08x, want %08x", got, want)
	}

	// Data section: records back to back, ending exactly at indexOffset.
	pos := 0
	for pos < p.indexOffset {
		rec, n, err := DecodeRecord(raw[pos:p.indexOffset])
		if err != nil {
			t.Fatalf("data section: record %d at offset %d: %v", len(p.records), pos, err)
		}
		p.records = append(p.records, rec)
		p.offsets = append(p.offsets, pos)
		pos += n
	}
	if pos != p.indexOffset {
		t.Fatalf("data section ends at %d, index offset says %d", pos, p.indexOffset)
	}

	// Index section: [uvarint keyLen][key][uvarint offset] per entry, ending exactly at the footer.
	for len(index) > 0 {
		kl, n := binary.Uvarint(index)
		if n <= 0 || uint64(len(index)-n) < kl {
			t.Fatalf("index entry %d: bad key length", len(p.indexKeys))
		}
		key := index[n : n+int(kl)]
		index = index[n+int(kl):]
		off, m := binary.Uvarint(index)
		if m <= 0 {
			t.Fatalf("index entry %d: bad offset", len(p.indexKeys))
		}
		index = index[m:]
		p.indexKeys = append(p.indexKeys, key)
		p.indexOffs = append(p.indexOffs, int(off))
	}
	return p
}

func checkParsed(t *testing.T, p parsed, want []Record) {
	t.Helper()
	if p.count != len(want) || len(p.records) != len(want) || len(p.indexKeys) != len(want) {
		t.Fatalf("entries: footer says %d, data has %d, index has %d, want %d",
			p.count, len(p.records), len(p.indexKeys), len(want))
	}
	for i := range want {
		if !recEqual(p.records[i], want[i]) {
			t.Fatalf("data record %d = %+v, want %+v", i, p.records[i], want[i])
		}
		if !bytes.Equal(p.indexKeys[i], want[i].Key) {
			t.Fatalf("index key %d = %q, want %q", i, p.indexKeys[i], want[i].Key)
		}
		if p.indexOffs[i] != p.offsets[i] {
			t.Fatalf("index offset %d = %d, but the record starts at %d", i, p.indexOffs[i], p.offsets[i])
		}
	}
}

func TestSSTableLayout(t *testing.T) {
	path := filepath.Join(t.TempDir(), "000001.sst")
	want := sampleEntries()
	writeSST(t, path, want)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	checkParsed(t, parseSST(t, raw), want)
}

func TestSSTableInfo(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.sst")
	info := writeSST(t, path, sampleEntries())
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Entries != 8 {
		t.Fatalf("Entries = %d, want 8", info.Entries)
	}
	if info.Size != st.Size() {
		t.Fatalf("Size = %d, file is %d bytes", info.Size, st.Size())
	}
	if len(info.SmallestKey) != 0 || !bytes.Equal(info.LargestKey, []byte{0xFF}) {
		t.Fatalf("Smallest = %q, Largest = %q; want empty and 0xFF", info.SmallestKey, info.LargestKey)
	}
}

func TestSSTableEmptyInput(t *testing.T) {
	path := filepath.Join(t.TempDir(), "empty.sst")
	info := writeSST(t, path, nil)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) != footerSize {
		t.Fatalf("empty table is %d bytes, want just the %d-byte footer", len(raw), footerSize)
	}
	checkParsed(t, parseSST(t, raw), nil)
	if info.Entries != 0 || info.Size != footerSize || info.SmallestKey != nil || info.LargestKey != nil {
		t.Fatalf("info for empty table = %+v", info)
	}
}

func TestSSTableFromSkipListIncludesTombstones(t *testing.T) {
	s := NewSkipList()
	for i := 0; i < 200; i++ {
		s.Put([]byte(fmt.Sprintf("key-%03d", i)), []byte(fmt.Sprintf("value-%d", i)))
	}
	for i := 0; i < 200; i += 7 {
		s.Delete([]byte(fmt.Sprintf("key-%03d", i)))
	}
	s.Delete([]byte("key-never-written"))

	it := s.NewIterator()
	it.SeekToFirst()
	path := filepath.Join(t.TempDir(), "mem.sst")
	info, err := WriteSSTable(path, it)
	if err != nil {
		t.Fatal(err)
	}
	if info.Entries != s.Len() {
		t.Fatalf("Entries = %d, memtable has %d (tombstones count)", info.Entries, s.Len())
	}
	raw, _ := os.ReadFile(path)
	checkParsed(t, parseSST(t, raw), collect(s))
}

func TestSSTableRandomInputsRoundTrip(t *testing.T) {
	for seed := int64(0); seed < 40; seed++ {
		rng := rand.New(rand.NewSource(seed))
		set := map[string]bool{}
		for i, n := 0, rng.Intn(150); i < n; i++ {
			k := make([]byte, rng.Intn(12))
			rng.Read(k)
			set[string(k)] = true
		}
		keys := make([]string, 0, len(set))
		for k := range set {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var want []Record
		for _, k := range keys {
			if rng.Intn(4) == 0 {
				want = append(want, Record{Kind: KindDelete, Key: []byte(k)})
				continue
			}
			v := make([]byte, rng.Intn(400))
			rng.Read(v)
			want = append(want, Record{KindPut, []byte(k), v})
		}
		path := filepath.Join(t.TempDir(), "r.sst")
		writeSST(t, path, want)
		raw, _ := os.ReadFile(path)
		checkParsed(t, parseSST(t, raw), want)
	}
}

func TestSSTableLargeValues(t *testing.T) {
	var want []Record
	for i := 0; i < 20; i++ {
		want = append(want, Record{KindPut, []byte(fmt.Sprintf("k%02d", i)), bytes.Repeat([]byte{byte(i)}, 1<<20)})
	}
	path := filepath.Join(t.TempDir(), "big.sst")
	writeSST(t, path, want)
	raw, _ := os.ReadFile(path)
	checkParsed(t, parseSST(t, raw), want)
}

func TestSSTableIsDeterministic(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.sst"), filepath.Join(dir, "b.sst")
	writeSST(t, a, sampleEntries())
	writeSST(t, b, sampleEntries())
	ra, _ := os.ReadFile(a)
	rb, _ := os.ReadFile(b)
	if !bytes.Equal(ra, rb) {
		t.Fatal("same input produced different files (no timestamps or randomness allowed in the format)")
	}
}

func TestSSTableRejectsUnsortedOrDuplicateKeys(t *testing.T) {
	tests := []struct {
		name string
		keys []string
	}{
		{"descending pair", []string{"b", "a"}},
		{"duplicate", []string{"a", "a"}},
		{"unsorted in the middle", []string{"a", "c", "b", "d"}},
		{"duplicate at the end", []string{"a", "b", "b"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "bad.sst")
			var recs []Record
			for _, k := range tc.keys {
				recs = append(recs, Record{KindPut, []byte(k), []byte("v")})
			}
			if _, err := WriteSSTable(path, &sliceIter{recs: recs}); !errors.Is(err, ErrNotSorted) {
				t.Fatalf("err = %v, want ErrNotSorted", err)
			}
			entries, _ := os.ReadDir(dir)
			if len(entries) != 0 {
				t.Fatalf("a failed write left files behind: %v", entries)
			}
		})
	}
}

// The reason for write-to-temp-then-rename: a failed or interrupted write must never
// damage a table that already exists.
func TestSSTableFailedWriteLeavesExistingFileUntouched(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "keep.sst")
	writeSST(t, path, sampleEntries())
	before, _ := os.ReadFile(path)

	bad := []Record{{KindPut, []byte("z"), []byte("1")}, {KindPut, []byte("a"), []byte("2")}}
	if _, err := WriteSSTable(path, &sliceIter{recs: bad}); err == nil {
		t.Fatal("expected an error for unsorted input")
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("existing table was damaged by a failed write (err %v)", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Fatalf("expected only keep.sst in the directory, got %v", entries)
	}
	os.Remove(path)
}

func TestSSTableLeavesNoTempFileAndReplacesStaleOne(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "t.sst")
	// A previous crash may have left a half-written temp file behind.
	if err := os.WriteFile(path+".tmp", bytes.Repeat([]byte("garbage"), 1000), 0o644); err != nil {
		t.Fatal(err)
	}
	writeSST(t, path, sampleEntries())
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "t.sst" {
		t.Fatalf("directory contains %v, want only t.sst", entries)
	}
	raw, _ := os.ReadFile(path)
	checkParsed(t, parseSST(t, raw), sampleEntries())
}

func TestSSTableReplacesExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.sst")
	writeSST(t, path, sampleEntries())
	second := []Record{{KindPut, []byte("only"), []byte("one")}}
	writeSST(t, path, second)
	raw, _ := os.ReadFile(path)
	checkParsed(t, parseSST(t, raw), second)
}

func TestSSTableMissingDirectoryIsAnError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "no", "such", "dir", "t.sst")
	if _, err := WriteSSTable(path, &sliceIter{recs: sampleEntries()}); err == nil {
		t.Fatal("expected an error when the directory does not exist")
	}
}

func BenchmarkWriteSSTable(b *testing.B) {
	s := NewSkipList()
	v := bytes.Repeat([]byte("v"), 100)
	for i := 0; i < 100_000; i++ {
		s.Put([]byte(fmt.Sprintf("key-%08d", i)), v)
	}
	dir := b.TempDir()
	path := filepath.Join(dir, "bench.sst")
	b.ReportAllocs()
	info := SSTableInfo{}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		it := s.NewIterator()
		it.SeekToFirst()
		var err error
		if info, err = WriteSSTable(path, it); err != nil {
			b.Fatal(err)
		}
	}
	b.SetBytes(info.Size)
}

func TestSSTableInfoReportsNonEmptySmallestKey(t *testing.T) {
	s := NewSkipList()
	for _, k := range []string{"b", "a", "c"} {
		s.Put([]byte(k), []byte("v"))
	}
	it := s.NewIterator()
	it.SeekToFirst()
	info, err := WriteSSTable(filepath.Join(t.TempDir(), "t.sst"), it)
	if err != nil {
		t.Fatal(err)
	}
	if string(info.SmallestKey) != "a" || string(info.LargestKey) != "c" {
		t.Fatalf("SmallestKey, LargestKey = %q, %q; want \"a\", \"c\"", info.SmallestKey, info.LargestKey)
	}
}
