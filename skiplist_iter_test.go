package ember

import (
	"bytes"
	"fmt"
	"math/rand"
	"sort"
	"testing"
	"time"
)

// collect walks the whole list with the iterator and returns every entry in order.
func collect(s *SkipList) []Record {
	var out []Record
	it := s.NewIterator()
	for it.SeekToFirst(); it.Valid(); it.Next() {
		out = append(out, Record{Kind: it.Kind(), Key: clone(it.Key()), Value: clone(it.Value())})
	}
	return out
}

func TestIteratorEmpty(t *testing.T) {
	s := NewSkipList()
	it := s.NewIterator()
	if it.Valid() {
		t.Fatal("new iterator must be invalid until positioned")
	}
	it.SeekToFirst()
	if it.Valid() {
		t.Fatal("SeekToFirst on empty list must be invalid")
	}
	it.Seek([]byte("a"))
	if it.Valid() {
		t.Fatal("Seek on empty list must be invalid")
	}
}

func TestIteratorVisitsKeysInSortedOrder(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	keys := make([]string, 300)
	for i := range keys {
		keys[i] = fmt.Sprintf("key-%04d", i)
	}
	rng.Shuffle(len(keys), func(i, j int) { keys[i], keys[j] = keys[j], keys[i] })

	s := NewSkipList()
	for _, k := range keys {
		s.Put([]byte(k), []byte("v-"+k))
	}
	sort.Strings(keys)

	got := collect(s)
	if len(got) != len(keys) {
		t.Fatalf("iterated %d entries, want %d", len(got), len(keys))
	}
	for i, k := range keys {
		if string(got[i].Key) != k || string(got[i].Value) != "v-"+k || got[i].Kind != KindPut {
			t.Fatalf("entry %d: got %q=%q kind %d, want %q=%q kind %d",
				i, got[i].Key, got[i].Value, got[i].Kind, k, "v-"+k, KindPut)
		}
	}
}

func TestIteratorBytewiseOrderIncludingEmptyKey(t *testing.T) {
	s := NewSkipList()
	keys := [][]byte{{0xFF}, []byte("b"), {}, {0x00, 0x00}, []byte("a"), {0x00}, []byte("ab")}
	for _, k := range keys {
		s.Put(k, []byte("x"))
	}
	got := collect(s)
	for i := 1; i < len(got); i++ {
		if bytes.Compare(got[i-1].Key, got[i].Key) >= 0 {
			t.Fatalf("not strictly increasing at %d: %v then %v", i, got[i-1].Key, got[i].Key)
		}
	}
	if len(got) != len(keys) || len(got[0].Key) != 0 {
		t.Fatalf("expected %d entries starting with the empty key, got %v", len(keys), got)
	}
}

func TestIteratorSeek(t *testing.T) {
	s := NewSkipList()
	for _, k := range []string{"b", "d", "f"} {
		s.Put([]byte(k), []byte(k+"!"))
	}
	tests := []struct {
		name   string
		target string
		want   string // "" with wantOK=false means exhausted
		wantOK bool
	}{
		{"before everything", "a", "b", true},
		{"empty target", "", "b", true},
		{"exact first", "b", "b", true},
		{"between", "c", "d", true},
		{"exact middle", "d", "d", true},
		{"just after a key (d + 0x00 sorts after d)", "d\x00", "f", true},
		{"exact last", "f", "f", true},
		{"after everything", "g", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			it := s.NewIterator()
			it.Seek([]byte(tc.target))
			if it.Valid() != tc.wantOK {
				t.Fatalf("Valid = %v, want %v", it.Valid(), tc.wantOK)
			}
			// s.Print()
			if tc.wantOK && (string(it.Key()) != tc.want || string(it.Value()) != tc.want+"!") {
				t.Fatalf("Seek(%q) landed on %q=%q, want %q", tc.target, it.Key(), it.Value(), tc.want)
			}
		})
	}
}

func TestIteratorSeekThenNextContinuesInOrder(t *testing.T) {
	s := NewSkipList()
	for i := 0; i < 10; i++ {
		s.Put([]byte{byte('a' + i)}, []byte{byte(i)})
	}
	it := s.NewIterator()
	it.Seek([]byte("d"))
	var got []byte
	for ; it.Valid(); it.Next() {
		got = append(got, it.Key()...)
	}
	if string(got) != "defghij" {
		t.Fatalf("got %q, want defghij", got)
	}
	// An exhausted iterator stays exhausted, and can be re-seeked.
	it.Next()
	if it.Valid() {
		t.Fatal("Next past the end must stay invalid")
	}
	it.Seek([]byte("a"))
	if !it.Valid() || string(it.Key()) != "a" {
		t.Fatal("iterator must be reusable after exhaustion")
	}
}

func TestIteratorIsIndependentOfOtherIterators(t *testing.T) {
	s := NewSkipList()
	for _, k := range []string{"a", "b", "c"} {
		s.Put([]byte(k), []byte(k))
	}
	x, y := s.NewIterator(), s.NewIterator()
	x.SeekToFirst()
	y.Seek([]byte("c"))
	x.Next()
	if string(x.Key()) != "b" || string(y.Key()) != "c" {
		t.Fatalf("iterators interfered: x=%q y=%q", x.Key(), y.Key())
	}
}

func TestDeleteWritesTombstone(t *testing.T) {
	s := NewSkipList()
	s.Put([]byte("k"), []byte("v"))
	s.Delete([]byte("k"))

	if v, ok := s.Get([]byte("k")); ok || v != nil {
		t.Fatalf("Get after Delete = %q,%v; want nil,false", v, ok)
	}
	// Lookup is how the database (later, the read path) tells "deleted" from "never heard of it".
	v, kind, found := s.Lookup([]byte("k"))
	if !found || kind != KindDelete || len(v) != 0 {
		t.Fatalf("Lookup = %q,%v,%v; want empty,KindDelete,true", v, kind, found)
	}
	if s.Len() != 1 {
		t.Fatalf("Len = %d; the tombstone is an entry, want 1", s.Len())
	}
	got := collect(s)
	if len(got) != 1 || got[0].Kind != KindDelete || string(got[0].Key) != "k" {
		t.Fatalf("iterator must expose the tombstone, got %+v", got)
	}
}

func TestLookupDistinguishesAbsentEmptyValueAndTombstone(t *testing.T) {
	s := NewSkipList()
	s.Put([]byte("empty"), []byte{})
	s.Delete([]byte("gone"))

	if _, _, found := s.Lookup([]byte("never")); found {
		t.Fatal("Lookup of an unknown key must report found=false")
	}
	v, kind, found := s.Lookup([]byte("empty"))
	if !found || kind != KindPut || v == nil || len(v) != 0 {
		t.Fatalf("empty value: got %v,%v,%v; want non-nil empty,KindPut,true", v, kind, found)
	}
	if _, kind, found := s.Lookup([]byte("gone")); !found || kind != KindDelete {
		t.Fatalf("tombstone: got kind %v found %v", kind, found)
	}
	// A Put with an empty value is NOT a delete.
	if _, ok := s.Get([]byte("empty")); !ok {
		t.Fatal("Get must still find a key whose value is empty")
	}
}

// The reason tombstones exist: the key may live in an older file on disk, and the
// memtable has to remember "this was deleted" to hide it. So deleting an unknown key
// must still record something.
func TestDeleteOfMissingKeyStillRecordsTombstone(t *testing.T) {
	s := NewSkipList()
	s.Delete([]byte("never-written"))
	if _, kind, found := s.Lookup([]byte("never-written")); !found || kind != KindDelete {
		t.Fatalf("got kind %v found %v; want a tombstone", kind, found)
	}
	if s.Len() != 1 {
		t.Fatalf("Len = %d, want 1", s.Len())
	}
}

func TestDeleteIsIdempotent(t *testing.T) {
	s := NewSkipList()
	s.Put([]byte("k"), []byte("v"))
	s.Delete([]byte("k"))
	size, n := s.ApproxSize(), s.Len()
	s.Delete([]byte("k"))
	s.Delete([]byte("k"))
	if s.Len() != n || s.ApproxSize() != size {
		t.Fatalf("repeated Delete changed Len %d->%d or size %d->%d", n, s.Len(), size, s.ApproxSize())
	}
	if len(collect(s)) != 1 {
		t.Fatal("repeated Delete created duplicate entries")
	}
}

func TestPutAfterDeleteResurrectsKey(t *testing.T) {
	s := NewSkipList()
	s.Put([]byte("k"), []byte("one"))
	s.Delete([]byte("k"))
	s.Put([]byte("k"), []byte("two"))
	if got, ok := s.Get([]byte("k")); !ok || string(got) != "two" {
		t.Fatalf("Get = %q,%v; want two,true", got, ok)
	}
	if _, kind, _ := s.Lookup([]byte("k")); kind != KindPut {
		t.Fatalf("kind = %v, want KindPut", kind)
	}
	if s.Len() != 1 || len(collect(s)) != 1 {
		t.Fatalf("Len = %d, entries = %d; want 1 and 1", s.Len(), len(collect(s)))
	}
}

func TestTombstonesKeepSortedPosition(t *testing.T) {
	s := NewSkipList()
	for _, k := range []string{"a", "b", "c", "d", "e"} {
		s.Put([]byte(k), []byte(k))
	}
	s.Delete([]byte("b"))
	s.Delete([]byte("d"))
	s.Delete([]byte("zz")) // new key, sorts last
	got := collect(s)
	want := []struct {
		key  string
		kind Kind
	}{{"a", KindPut}, {"b", KindDelete}, {"c", KindPut}, {"d", KindDelete}, {"e", KindPut}, {"zz", KindDelete}}
	if len(got) != len(want) {
		t.Fatalf("got %d entries, want %d", len(got), len(want))
	}
	for i, w := range want {
		if string(got[i].Key) != w.key || got[i].Kind != w.kind {
			t.Fatalf("entry %d: got %q kind %d, want %q kind %d", i, got[i].Key, got[i].Kind, w.key, w.kind)
		}
	}
}

func TestApproxSizeWithTombstones(t *testing.T) {
	val := bytes.Repeat([]byte("v"), 100)
	s := NewSkipList()
	s.Put([]byte("aaaa"), val)
	full := s.ApproxSize()

	s.Delete([]byte("aaaa")) // the value is gone; key and node overhead stay
	if got := s.ApproxSize(); got != full-100 {
		t.Fatalf("after Delete size = %d, want %d (value bytes released)", got, full-100)
	}
	s.Put([]byte("aaaa"), val)
	if got := s.ApproxSize(); got != full {
		t.Fatalf("after re-Put size = %d, want %d", got, full)
	}

	// Deleting an unknown key costs exactly what an empty-valued Put of that key costs.
	a, b := NewSkipList(), NewSkipList()
	a.Delete([]byte("kkkk"))
	b.Put([]byte("kkkk"), nil)
	if a.ApproxSize() != b.ApproxSize() || a.ApproxSize() < 4 {
		t.Fatalf("tombstone size %d, empty-put size %d", a.ApproxSize(), b.ApproxSize())
	}
}

func TestSkipListApplyRecords(t *testing.T) {
	recs := []Record{
		{KindPut, []byte("alpha"), []byte("1")},
		{KindPut, []byte("beta"), []byte("2")},
		{KindDelete, []byte("alpha"), nil},
		{KindPut, []byte("gamma"), []byte{}},
		{KindPut, []byte("beta"), []byte("22")},
		{KindDelete, []byte("omega"), nil},
	}
	s := NewSkipList()
	for _, r := range recs {
		s.Apply(r)
	}
	want := []Record{
		{KindDelete, []byte("alpha"), nil},
		{KindPut, []byte("beta"), []byte("22")},
		{KindPut, []byte("gamma"), []byte{}},
		{KindDelete, []byte("omega"), nil},
	}
	got := collect(s)
	if len(got) != len(want) {
		t.Fatalf("got %d entries, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if !recEqual(got[i], want[i]) {
			t.Fatalf("entry %d: got %+v, want %+v", i, got[i], want[i])
		}
	}
}

// Model-based test: random Put/Delete/Get/Lookup against a plain map, then compare the
// complete ordered contents and random Seeks against a sorted copy of the model.
func TestSkipListWithDeletesMatchesModel(t *testing.T) {
	type entry struct {
		kind Kind
		val  []byte
	}
	for seed := int64(0); seed < 40; seed++ {
		rng := rand.New(rand.NewSource(seed))
		s := NewSkipList()
		model := map[string]entry{}
		for i := 0; i < 600; i++ {
			k := []byte(fmt.Sprintf("k%03d", rng.Intn(120)))
			switch rng.Intn(5) {
			case 0, 1:
				v := make([]byte, rng.Intn(12)) // often empty
				rng.Read(v)
				s.Put(k, v)
				model[string(k)] = entry{KindPut, v}
			case 2:
				s.Delete(k)
				model[string(k)] = entry{KindDelete, nil}
			default:
				got, kind, found := s.Lookup(k)
				want, ok := model[string(k)]
				if found != ok || (ok && (kind != want.kind || !bytes.Equal(got, want.val))) {
					t.Fatalf("seed %d op %d: Lookup(%s) = %v,%v,%v want %v,%v", seed, i, k, got, kind, found, want, ok)
				}
				gv, gok := s.Get(k)
				if gok != (ok && want.kind == KindPut) || (gok && !bytes.Equal(gv, want.val)) {
					t.Fatalf("seed %d op %d: Get(%s) = %v,%v", seed, i, k, gv, gok)
				}
			}
			if s.Len() != len(model) {
				t.Fatalf("seed %d op %d: Len = %d, want %d", seed, i, s.Len(), len(model))
			}
		}

		keys := make([]string, 0, len(model))
		for k := range model {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		got := collect(s)
		if len(got) != len(keys) {
			t.Fatalf("seed %d: iterated %d entries, want %d", seed, len(got), len(keys))
		}
		for i, k := range keys {
			w := model[k]
			if string(got[i].Key) != k || got[i].Kind != w.kind || !bytes.Equal(got[i].Value, w.val) {
				t.Fatalf("seed %d entry %d: got %+v, want %s %+v", seed, i, got[i], k, w)
			}
		}
		for j := 0; j < 100; j++ {
			target := fmt.Sprintf("k%03d", rng.Intn(140))
			if rng.Intn(4) == 0 {
				target += "\x00"
			}
			idx := sort.SearchStrings(keys, target)
			it := s.NewIterator()
			it.Seek([]byte(target))
			if it.Valid() != (idx < len(keys)) || (it.Valid() && string(it.Key()) != keys[idx]) {
				t.Fatalf("seed %d: Seek(%q) valid=%v, want index %d of %d", seed, target, it.Valid(), idx, len(keys))
			}
		}
	}
}

// Seek must use the express lanes. A linear scan from the first entry would need
// about 100k * 20k / 2 steps here.
func TestIteratorSeekScalesLogarithmically(t *testing.T) {
	const n = 100_000
	s := NewSkipList()
	for i := 0; i < n; i++ {
		s.Put([]byte(fmt.Sprintf("%09d", i)), []byte("v"))
	}
	rng := rand.New(rand.NewSource(1))
	it := s.NewIterator()
	start := time.Now()
	for i := 0; i < 20_000; i++ {
		target := rng.Intn(n)
		it.Seek([]byte(fmt.Sprintf("%09d", target)))
		if !it.Valid() || string(it.Key()) != fmt.Sprintf("%09d", target) {
			t.Fatalf("Seek(%d) landed on %q", target, it.Key())
		}
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("20k seeks took %v; is Seek scanning linearly?", d)
	}
}
