package ember

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

// The engine keeps its write-ahead log at <dir>/wal.log. Several tests below
// read and damage that file directly to simulate crashes.
func walPath(dir string) string { return filepath.Join(dir, "wal.log") }

func openEngine(t *testing.T, dir string, policy SyncPolicy) *Engine {
	t.Helper()
	e, err := Open(dir, Options{Sync: policy})
	if err != nil {
		t.Fatalf("Open(%s): %v", dir, err)
	}
	return e
}

// expectState checks every key in want (nil value = must be absent), and nothing else.
func expectState(t *testing.T, e *Engine, want map[string][]byte) {
	t.Helper()
	for k, v := range want {
		got, err := e.Get([]byte(k))
		if v == nil {
			if !errors.Is(err, ErrNotFound) {
				t.Fatalf("Get(%q) = %q, %v; want ErrNotFound", k, got, err)
			}
			continue
		}
		if err != nil || !bytes.Equal(got, v) {
			t.Fatalf("Get(%q) = %q, %v; want %q", k, got, err, v)
		}
	}
}

// The Day 1 conformance suite: the new engine must behave like the in-memory map.
func TestEngineConformance(t *testing.T) {
	testDB(t, func(t *testing.T) DB { return openEngine(t, t.TempDir(), SyncNever) })
}

func TestOpenCreatesMissingDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a", "b", "db")
	e := openEngine(t, dir, SyncNever)
	if err := e.Put([]byte("k"), []byte("v")); err != nil {
		t.Fatal(err)
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(walPath(dir)); err != nil {
		t.Fatalf("expected a wal file: %v", err)
	}
}

// Every write must be in the log (this is what makes it recoverable), including a
// delete of a key that was never written: a later SSTable stage needs that tombstone.
func TestEngineWritesEveryOperationToTheLog(t *testing.T) {
	dir := t.TempDir()
	e := openEngine(t, dir, SyncAlways)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(e.Put([]byte("a"), []byte("1")))
	must(e.Put([]byte("b"), []byte{}))
	must(e.Delete([]byte("a")))
	must(e.Delete([]byte("never-written")))
	must(e.Put([]byte("a"), []byte("2")))
	must(e.Close())

	res, err := ReplayLog(walPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	want := []Record{
		{KindPut, []byte("a"), []byte("1")},
		{KindPut, []byte("b"), []byte{}},
		{KindDelete, []byte("a"), nil},
		{KindDelete, []byte("never-written"), nil},
		{KindPut, []byte("a"), []byte("2")},
	}
	if len(res.Records) != len(want) {
		t.Fatalf("log has %d records, want %d: %+v", len(res.Records), len(want), res.Records)
	}
	for i := range want {
		if !recEqual(res.Records[i], want[i]) {
			t.Fatalf("log record %d = %+v, want %+v", i, res.Records[i], want[i])
		}
	}
}

func TestEngineReopenRestoresState(t *testing.T) {
	dir := t.TempDir()
	e := openEngine(t, dir, SyncNever)
	e.Put([]byte("keep"), []byte("1"))
	e.Put([]byte("overwritten"), []byte("old"))
	e.Put([]byte("overwritten"), []byte("new"))
	e.Put([]byte("deleted"), []byte("x"))
	e.Delete([]byte("deleted"))
	e.Put([]byte("empty"), []byte{})
	e.Put([]byte("revived"), []byte("a"))
	e.Delete([]byte("revived"))
	e.Put([]byte("revived"), []byte("b"))
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}

	want := map[string][]byte{
		"keep": []byte("1"), "overwritten": []byte("new"),
		"deleted": nil,
		"empty":   []byte{}, "revived": []byte("b"), "never": nil,
	}
	for round := 0; round < 3; round++ { // reopening repeatedly must not change anything
		e = openEngine(t, dir, SyncNever)
		expectState(t, e, want)
		if got, err := e.Get([]byte("empty")); err != nil || got == nil {
			t.Fatalf("empty value came back as %v, %v; want non-nil empty", got, err)
		}
		if err := e.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

// A crash is a process that never calls Close. With SyncAlways every acknowledged
// write is already on disk.
func TestEngineSurvivesProcessDeathWithoutClose(t *testing.T) {
	dir := t.TempDir()
	first := openEngine(t, dir, SyncAlways)
	for i := 0; i < 20; i++ {
		if err := first.Put([]byte(fmt.Sprintf("k%02d", i)), []byte(fmt.Sprintf("v%02d", i))); err != nil {
			t.Fatal(err)
		}
	}
	first.Delete([]byte("k05"))
	// no first.Close(): the "process" died here

	second := openEngine(t, dir, SyncAlways)
	defer second.Close()
	defer first.Close() // test hygiene only: release the leaked file handle
	want := map[string][]byte{"k05": nil, "k00": []byte("v00"), "k19": []byte("v19")}
	expectState(t, second, want)
}

type step struct {
	del      bool
	key, val string
}

// Run a fixed sequence, then cut the log at EVERY byte offset. For each cut the engine
// must come up with exactly the operations whose records were complete, accept a new
// write, and keep that write across another restart.
func TestEngineRecoversFromEveryTruncationPoint(t *testing.T) {
	steps := []step{
		{false, "a", "1"}, {false, "b", "2"}, {true, "a", ""}, {false, "c", ""},
		{false, "b", "22"}, {true, "zzz", ""}, {false, "a", "3"},
	}
	src := t.TempDir()
	e := openEngine(t, src, SyncNever)
	var offsets []int
	end := 0
	for _, s := range steps {
		rec := Record{Kind: KindPut, Key: []byte(s.key), Value: []byte(s.val)}
		if s.del {
			rec = Record{Kind: KindDelete, Key: []byte(s.key)}
			e.Delete([]byte(s.key))
		} else {
			e.Put([]byte(s.key), []byte(s.val))
		}
		end += len(AppendRecord(nil, rec))
		offsets = append(offsets, end)
	}
	e.Close()
	raw, err := os.ReadFile(walPath(src))
	if err != nil || len(raw) != end {
		t.Fatalf("wal has %d bytes (err %v), want %d", len(raw), err, end)
	}

	for cut := 0; cut <= len(raw); cut++ {
		complete := 0
		for i, o := range offsets {
			if o <= cut {
				complete = i + 1
			}
		}
		model := map[string][]byte{"a": nil, "b": nil, "c": nil, "zzz": nil}
		for _, s := range steps[:complete] {
			if s.del {
				model[s.key] = nil
			} else {
				model[s.key] = []byte(s.val)
			}
		}

		dir := t.TempDir()
		if err := os.WriteFile(walPath(dir), raw[:cut], 0o644); err != nil {
			t.Fatal(err)
		}
		e := openEngine(t, dir, SyncNever)
		expectState(t, e, model)
		if err := e.Put([]byte("after-crash"), []byte("ok")); err != nil {
			t.Fatalf("cut %d: Put after recovery: %v", cut, err)
		}
		e.Close()

		again := openEngine(t, dir, SyncNever)
		model["after-crash"] = []byte("ok")
		expectState(t, again, model)
		again.Close()
		if res, _ := ReplayLog(walPath(dir)); res.DiscardedBytes != 0 {
			t.Fatalf("cut %d: log still has %d garbage bytes after recover+write", cut, res.DiscardedBytes)
		}
	}
}

// Damage in the MIDDLE of the log: everything from the damaged record onward is dropped
// (the documented Day 4 policy), and the engine still opens.
func TestEngineStopsReplayAtCorruptRecord(t *testing.T) {
	dir := t.TempDir()
	e := openEngine(t, dir, SyncNever)
	e.Put([]byte("first"), []byte("1"))
	e.Put([]byte("second"), []byte("2"))
	e.Put([]byte("third"), []byte("3"))
	e.Close()

	raw, _ := os.ReadFile(walPath(dir))
	firstEnd := len(AppendRecord(nil, Record{KindPut, []byte("first"), []byte("1")}))
	raw[firstEnd+6] ^= 0xFF // inside the second record
	os.WriteFile(walPath(dir), raw, 0o644)

	e = openEngine(t, dir, SyncNever)
	defer e.Close()
	expectState(t, e, map[string][]byte{"first": []byte("1"), "second": nil, "third": nil})
}

func TestEngineClosedRejectsAllOperationsAndWritesNothing(t *testing.T) {
	dir := t.TempDir()
	e := openEngine(t, dir, SyncNever)
	e.Put([]byte("k"), []byte("v"))
	e.Close()
	if err := e.Put([]byte("x"), []byte("y")); !errors.Is(err, ErrClosed) {
		t.Fatalf("Put after Close = %v, want ErrClosed", err)
	}
	if err := e.Delete([]byte("k")); !errors.Is(err, ErrClosed) {
		t.Fatalf("Delete after Close = %v, want ErrClosed", err)
	}
	if _, err := e.Get([]byte("k")); !errors.Is(err, ErrClosed) {
		t.Fatalf("Get after Close = %v, want ErrClosed", err)
	}
	if res, _ := ReplayLog(walPath(dir)); len(res.Records) != 1 {
		t.Fatalf("log has %d records, want 1: rejected writes must not reach the log", len(res.Records))
	}
}

// Random operations with clean restarts at random moments, checked against a map.
func TestEngineRandomOpsWithRestartsMatchModel(t *testing.T) {
	for seed := int64(0); seed < 15; seed++ {
		rng := rand.New(rand.NewSource(seed))
		dir := t.TempDir()
		e := openEngine(t, dir, SyncNever)
		model := map[string][]byte{}
		for i := 0; i < 400; i++ {
			k := fmt.Sprintf("k%02d", rng.Intn(25))
			switch rng.Intn(6) {
			case 0, 1, 2:
				v := make([]byte, rng.Intn(10))
				rng.Read(v)
				if err := e.Put([]byte(k), v); err != nil {
					t.Fatal(err)
				}
				model[k] = v
			case 3:
				if err := e.Delete([]byte(k)); err != nil {
					t.Fatal(err)
				}
				model[k] = nil
			case 4:
				got, err := e.Get([]byte(k))
				want, ok := model[k]
				if want == nil {
					ok = false
				}
				if ok && (err != nil || !bytes.Equal(got, want)) || !ok && !errors.Is(err, ErrNotFound) {
					t.Fatalf("seed %d op %d: Get(%s) = %v,%v want %v,%v", seed, i, k, got, err, want, ok)
				}
			case 5:
				if err := e.Close(); err != nil {
					t.Fatal(err)
				}
				e = openEngine(t, dir, SyncNever)
			}
		}
		for k := range model {
			expectState(t, e, map[string][]byte{k: model[k]})
		}
		e.Close()
	}
}

func BenchmarkEnginePut(b *testing.B) {
	e, err := Open(b.TempDir(), Options{Sync: SyncNever})
	if err != nil {
		b.Fatal(err)
	}
	defer e.Close()
	keys := make([][]byte, b.N)
	for i := range keys {
		keys[i] = []byte(fmt.Sprintf("%016d", rand.Int63()))
	}
	v := bytes.Repeat([]byte("v"), 100)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		e.Put(keys[i], v)
	}
}

// How long does startup take for a log of 100k records?
func BenchmarkEngineOpenReplay(b *testing.B) {
	dir := b.TempDir()
	e, err := Open(dir, Options{Sync: SyncNever})
	if err != nil {
		b.Fatal(err)
	}
	v := bytes.Repeat([]byte("v"), 100)
	for i := 0; i < 100_000; i++ {
		e.Put([]byte(fmt.Sprintf("%016d", rand.Int63())), v)
	}
	e.Close()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		e, err := Open(dir, Options{Sync: SyncNever})
		if err != nil {
			b.Fatal(err)
		}
		e.Close()
	}
}
