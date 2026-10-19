package ember

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// writeLog writes recs to a fresh log file and returns its path, the raw
// bytes, and the end offset of every record (offsets[i] = end of record i).
func writeLog(t *testing.T, recs []Record) (path string, raw []byte, offsets []int) {
	t.Helper()
	path = filepath.Join(t.TempDir(), "wal.log")
	w, err := OpenLogWriter(path, SyncNever)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range recs {
		if err := w.Append(r); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	end := 0
	for _, r := range recs {
		end += len(AppendRecord(nil, r))
		offsets = append(offsets, end)
	}
	if end != len(raw) {
		t.Fatalf("test setup: expected %d bytes, file has %d", end, len(raw))
	}
	return path, raw, offsets
}

func sampleRecords() []Record {
	return []Record{
		{KindPut, []byte("alpha"), []byte("1")},
		{KindPut, []byte("beta"), bytes.Repeat([]byte("b"), 200)}, // 2-byte varint length
		{KindDelete, []byte("alpha"), nil},
		{KindPut, []byte("gamma"), []byte{}},
		{KindPut, []byte(""), []byte("empty key")},
		{KindPut, []byte("delta"), bytes.Repeat([]byte("d"), 1000)},
	}
}

func TestReplayCleanLog(t *testing.T) {
	recs := sampleRecords()
	path, raw, _ := writeLog(t, recs)
	res, err := ReplayLog(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Records) != len(recs) {
		t.Fatalf("got %d records, want %d", len(res.Records), len(recs))
	}
	for i := range recs {
		if !recEqual(res.Records[i], recs[i]) {
			t.Fatalf("record %d: got %+v, want %+v", i, res.Records[i], recs[i])
		}
	}
	if res.ValidBytes != int64(len(raw)) || res.DiscardedBytes != 0 || res.Reason != nil {
		t.Fatalf("clean log reported %+v", res)
	}
}

func TestReplayMissingAndEmptyFile(t *testing.T) {
	dir := t.TempDir()
	res, err := ReplayLog(filepath.Join(dir, "does-not-exist.log"))
	if err != nil || len(res.Records) != 0 || res.ValidBytes != 0 || res.DiscardedBytes != 0 {
		t.Fatalf("missing file: res=%+v err=%v", res, err)
	}
	empty := filepath.Join(dir, "empty.log")
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	res, err = ReplayLog(empty)
	if err != nil || len(res.Records) != 0 || res.DiscardedBytes != 0 {
		t.Fatalf("empty file: res=%+v err=%v", res, err)
	}
}

// The core crash test: a power cut can land after ANY byte. Cut the log at every
// offset and check we recover exactly the records that were completely written.
func TestReplayEveryTruncationPoint(t *testing.T) {
	recs := sampleRecords()
	_, raw, offsets := writeLog(t, recs)

	for cut := 0; cut <= len(raw); cut++ {
		path := filepath.Join(t.TempDir(), "cut.log")
		if err := os.WriteFile(path, raw[:cut], 0o644); err != nil {
			t.Fatal(err)
		}
		wantRecs, wantValid := 0, 0
		for i, end := range offsets {
			if end <= cut {
				wantRecs, wantValid = i+1, end
			}
		}
		res, err := ReplayLog(path)
		if err != nil {
			t.Fatalf("cut %d: %v", cut, err)
		}
		if len(res.Records) != wantRecs {
			t.Fatalf("cut %d: got %d records, want %d", cut, len(res.Records), wantRecs)
		}
		for i := 0; i < wantRecs; i++ {
			if !recEqual(res.Records[i], recs[i]) {
				t.Fatalf("cut %d: record %d differs", cut, i)
			}
		}
		if res.ValidBytes != int64(wantValid) || res.DiscardedBytes != int64(cut-wantValid) {
			t.Fatalf("cut %d: valid=%d discarded=%d, want %d and %d",
				cut, res.ValidBytes, res.DiscardedBytes, wantValid, cut-wantValid)
		}
		if res.DiscardedBytes > 0 && !errors.Is(res.Reason, ErrShortBuffer) {
			t.Fatalf("cut %d: reason %v, want ErrShortBuffer", cut, res.Reason)
		}
		if res.DiscardedBytes == 0 && res.Reason != nil {
			t.Fatalf("cut %d: clean ending but reason %v", cut, res.Reason)
		}
	}
}

// Damage inside record k: replay must return exactly records 0..k-1 and never panic.
func TestReplayStopsAtCorruptRecord(t *testing.T) {
	recs := sampleRecords()
	_, raw, offsets := writeLog(t, recs)
	const k = 2
	start := offsets[k-1]

	for bit := 0; bit < (offsets[k]-start)*8; bit++ {
		c := bytes.Clone(raw)
		c[start+bit/8] ^= 1 << (bit % 8)
		path := filepath.Join(t.TempDir(), "flip.log")
		if err := os.WriteFile(path, c, 0o644); err != nil {
			t.Fatal(err)
		}
		res, err := ReplayLog(path)
		if err != nil {
			t.Fatalf("bit %d: %v", bit, err)
		}
		if len(res.Records) != k {
			t.Fatalf("bit %d: got %d records, want %d", bit, len(res.Records), k)
		}
		if res.ValidBytes != int64(start) || res.DiscardedBytes != int64(len(raw)-start) || res.Reason == nil {
			t.Fatalf("bit %d: bad accounting %+v", bit, res)
		}
	}
}

func TestReplayDoesNotModifyFile(t *testing.T) {
	_, raw, _ := writeLog(t, sampleRecords())
	path := filepath.Join(t.TempDir(), "torn.log")
	torn := raw[:len(raw)-3]
	if err := os.WriteFile(path, torn, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReplayLog(path); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(after, torn) {
		t.Fatal("ReplayLog modified the file")
	}
}

// Demonstrates WHY recovery must truncate: appending after a torn tail hides the new record.
func TestAppendAfterTornTailWithoutTruncationLosesData(t *testing.T) {
	recs := sampleRecords()
	_, raw, _ := writeLog(t, recs)
	path := filepath.Join(t.TempDir(), "torn.log")
	if err := os.WriteFile(path, raw[:len(raw)-5], 0o644); err != nil { // torn last record
		t.Fatal(err)
	}
	before, err := ReplayLog(path)
	if err != nil {
		t.Fatal(err)
	}

	w, err := OpenLogWriter(path, SyncAlways) // NOTE: no RecoverLog first
	if err != nil {
		t.Fatal(err)
	}
	acked := Record{KindPut, []byte("acknowledged"), []byte("write")}
	if err := w.Append(acked); err != nil { // the user was told this succeeded
		t.Fatal(err)
	}
	w.Close()

	after, err := ReplayLog(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Records) != len(before.Records) {
		t.Fatal("expected the appended record to be unreachable behind the torn tail")
	}
}

func TestRecoverThenAppend(t *testing.T) {
	recs := sampleRecords()
	_, raw, offsets := writeLog(t, recs)

	for _, cut := range []int{offsets[0] + 1, offsets[2] + 3, len(raw) - 1} {
		t.Run(fmt.Sprintf("cut=%d", cut), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "torn.log")
			if err := os.WriteFile(path, raw[:cut], 0o644); err != nil {
				t.Fatal(err)
			}
			res, err := RecoverLog(path)
			if err != nil {
				t.Fatal(err)
			}
			if res.DiscardedBytes == 0 {
				t.Fatal("test setup: expected a torn tail")
			}
			if st, _ := os.Stat(path); st.Size() != res.ValidBytes {
				t.Fatalf("file size %d, want truncated to %d", st.Size(), res.ValidBytes)
			}

			w, err := OpenLogWriter(path, SyncAlways)
			if err != nil {
				t.Fatal(err)
			}
			acked := Record{KindPut, []byte("acknowledged"), []byte("write")}
			if err := w.Append(acked); err != nil {
				t.Fatal(err)
			}
			w.Close()

			again, err := ReplayLog(path)
			if err != nil {
				t.Fatal(err)
			}
			if again.DiscardedBytes != 0 || again.Reason != nil {
				t.Fatalf("log still damaged after recovery: %+v", again)
			}
			if n := len(again.Records); n != len(res.Records)+1 || !recEqual(again.Records[n-1], acked) {
				t.Fatalf("acknowledged record missing after recovery: %d records", n)
			}
		})
	}
}

func TestRecoverCleanLogIsNoOpAndIdempotent(t *testing.T) {
	path, raw, _ := writeLog(t, sampleRecords())
	for i := 0; i < 2; i++ {
		res, err := RecoverLog(path)
		if err != nil || res.DiscardedBytes != 0 {
			t.Fatalf("run %d: res=%+v err=%v", i, res, err)
		}
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(after, raw) {
		t.Fatal("RecoverLog changed a clean log")
	}
	// Missing file must also be fine, and must not create one.
	missing := filepath.Join(t.TempDir(), "nope.log")
	if _, err := RecoverLog(missing); err != nil {
		t.Fatalf("missing file: %v", err)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatal("RecoverLog created a file that did not exist")
	}
}
