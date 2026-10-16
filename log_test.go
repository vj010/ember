package ember

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// readAllRecords decodes every record in the file using only DecodeRecord,
// so these tests don't depend on a log reader (that's Day 4).
func readAllRecords(t *testing.T, path string) []Record {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	var recs []Record
	for len(data) > 0 {
		r, n, err := DecodeRecord(data)
		if err != nil {
			t.Fatalf("decode record %d: %v", len(recs), err)
		}
		recs = append(recs, r)
		data = data[n:]
	}
	return recs
}

func TestLogAppendAndReadBack(t *testing.T) {
	for _, policy := range []SyncPolicy{SyncNever, SyncAlways} {
		t.Run(fmt.Sprintf("policy=%d", policy), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "wal.log")
			w, err := OpenLogWriter(path, policy)
			if err != nil {
				t.Fatal(err)
			}
			var want []Record
			for i := 0; i < 100; i++ {
				r := Record{KindPut, []byte(fmt.Sprintf("key-%03d", i)), bytes.Repeat([]byte{byte(i)}, i)}
				if i%10 == 0 {
					r = Record{KindDelete, []byte(fmt.Sprintf("key-%03d", i)), nil}
				}
				want = append(want, r)
				if err := w.Append(r); err != nil {
					t.Fatalf("Append %d: %v", i, err)
				}
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}

			got := readAllRecords(t, path)
			if len(got) != len(want) {
				t.Fatalf("got %d records, want %d", len(got), len(want))
			}
			for i := range want {
				if !recEqual(got[i], want[i]) {
					t.Fatalf("record %d: got %+v, want %+v", i, got[i], want[i])
				}
			}
		})
	}
}

func TestLogReopenAppends(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wal.log")
	a := Record{KindPut, []byte("a"), []byte("1")}
	b := Record{KindPut, []byte("b"), []byte("2")}

	w, err := OpenLogWriter(path, SyncAlways)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Append(a); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	w, err = OpenLogWriter(path, SyncAlways) // must NOT truncate
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Append(b); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	got := readAllRecords(t, path)
	if len(got) != 2 || !recEqual(got[0], a) || !recEqual(got[1], b) {
		t.Fatalf("got %+v, want [a b]", got)
	}
}

func TestLogCloseSemantics(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wal.log")
	w, err := OpenLogWriter(path, SyncNever)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Append(Record{KindPut, []byte("k"), []byte("v")}); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("second Close: got %v, want nil", err)
	}
	if err := w.Append(Record{KindPut, []byte("k"), []byte("v")}); !errors.Is(err, ErrClosed) {
		t.Fatalf("Append after Close: got %v, want ErrClosed", err)
	}
	if err := w.Sync(); !errors.Is(err, ErrClosed) {
		t.Fatalf("Sync after Close: got %v, want ErrClosed", err)
	}
	// Closing must not lose the record appended before it.
	if got := readAllRecords(t, path); len(got) != 1 {
		t.Fatalf("got %d records, want 1", len(got))
	}
}

func TestLogOpenBadPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "no-such-dir", "wal.log")
	if w, err := OpenLogWriter(path, SyncNever); err == nil {
		w.Close()
		t.Fatal("expected an error for a missing directory")
	}
}

func TestLogLargeRecord(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wal.log")
	w, err := OpenLogWriter(path, SyncNever)
	if err != nil {
		t.Fatal(err)
	}
	r := Record{KindPut, []byte("big"), bytes.Repeat([]byte("x"), 8<<20)}
	if err := w.Append(r); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	got := readAllRecords(t, path)
	if len(got) != 1 || !recEqual(got[0], r) {
		t.Fatal("8 MB record did not round trip")
	}
}

func BenchmarkAppend(b *testing.B) {
	for _, tc := range []struct {
		name   string
		policy SyncPolicy
	}{{"SyncNever", SyncNever}, {"SyncAlways", SyncAlways}} {
		b.Run(tc.name, func(b *testing.B) {
			w, err := OpenLogWriter(filepath.Join(b.TempDir(), "wal.log"), tc.policy)
			if err != nil {
				b.Fatal(err)
			}
			defer w.Close()
			rec := Record{KindPut, []byte("benchmark-key"), bytes.Repeat([]byte("v"), 100)}
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if err := w.Append(rec); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
