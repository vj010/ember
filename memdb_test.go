package ember

import (
	"bytes"
	"errors"
	"testing"
)

func TestMemDB(t *testing.T) {
	testDB(t, func(t *testing.T) DB { return NewMemDB() })
}

// testDB is the conformance suite: every engine in this project must pass it.
func testDB(t *testing.T, newDB func(t *testing.T) DB) {
	t.Run("PutGet", func(t *testing.T) {
		tests := []struct {
			name       string
			key, value []byte
		}{
			{"simple", []byte("k"), []byte("v")},
			{"empty value", []byte("k"), []byte{}},
			{"nil value", []byte("k"), nil},
			{"binary", []byte{0, 255, 1}, []byte{0, 0, 255}},
			{"large", []byte("big"), bytes.Repeat([]byte("x"), 1<<20)},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				db := newDB(t)
				defer db.Close()
				mustPut(t, db, tc.key, tc.value)
				got, err := db.Get(tc.key)
				if err != nil {
					t.Fatalf("Get: %v", err)
				}
				if !bytes.Equal(got, tc.value) {
					t.Fatalf("got %q, want %q", got, tc.value)
				}
				if got == nil {
					t.Fatal("Get returned nil slice for a present key")
				}
			})
		}
	})

	t.Run("MissingKey", func(t *testing.T) {
		db := newDB(t)
		defer db.Close()
		if _, err := db.Get([]byte("nope")); !errors.Is(err, ErrNotFound) {
			t.Fatalf("got %v, want ErrNotFound", err)
		}
	})

	t.Run("Overwrite", func(t *testing.T) {
		db := newDB(t)
		defer db.Close()
		mustPut(t, db, []byte("k"), []byte("one"))
		mustPut(t, db, []byte("k"), []byte("two"))
		assertGet(t, db, []byte("k"), []byte("two"))
	})

	t.Run("Delete", func(t *testing.T) {
		db := newDB(t)
		defer db.Close()
		mustPut(t, db, []byte("k"), []byte("v"))
		if err := db.Delete([]byte("k")); err != nil {
			t.Fatalf("Delete: %v", err)
		}
		if _, err := db.Get([]byte("k")); !errors.Is(err, ErrNotFound) {
			t.Fatalf("got %v, want ErrNotFound after delete", err)
		}
	})

	t.Run("DeleteMissingIsNotAnError", func(t *testing.T) {
		db := newDB(t)
		defer db.Close()
		if err := db.Delete([]byte("never-existed")); err != nil {
			t.Fatalf("got %v, want nil", err)
		}
	})

	t.Run("PutCopiesValue", func(t *testing.T) {
		db := newDB(t)
		defer db.Close()
		v := []byte("hello")
		mustPut(t, db, []byte("k"), v)
		v[0] = 'J' // caller mutates its slice after Put
		assertGet(t, db, []byte("k"), []byte("hello"))
	})

	t.Run("PutCopiesKey", func(t *testing.T) {
		db := newDB(t)
		defer db.Close()
		k := []byte("key")
		mustPut(t, db, k, []byte("v"))
		k[0] = 'X'
		assertGet(t, db, []byte("key"), []byte("v"))
	})

	t.Run("GetReturnsCopy", func(t *testing.T) {
		db := newDB(t)
		defer db.Close()
		mustPut(t, db, []byte("k"), []byte("hello"))
		first, _ := db.Get([]byte("k"))
		first[0] = 'J' // caller mutates what Get returned
		assertGet(t, db, []byte("k"), []byte("hello"))
	})

	t.Run("UseAfterClose", func(t *testing.T) {
		db := newDB(t)
		if err := db.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if err := db.Put([]byte("k"), []byte("v")); !errors.Is(err, ErrClosed) {
			t.Fatalf("Put after Close: got %v, want ErrClosed", err)
		}
		if _, err := db.Get([]byte("k")); !errors.Is(err, ErrClosed) {
			t.Fatalf("Get after Close: got %v, want ErrClosed", err)
		}
		if err := db.Close(); err != nil {
			t.Fatalf("second Close: got %v, want nil", err)
		}
	})
}

func mustPut(t *testing.T, db DB, k, v []byte) {
	t.Helper()
	if err := db.Put(k, v); err != nil {
		t.Fatalf("Put(%q): %v", k, err)
	}
}

func assertGet(t *testing.T, db DB, k, want []byte) {
	t.Helper()
	got, err := db.Get(k)
	if err != nil {
		t.Fatalf("Get(%q): %v", k, err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("Get(%q) = %q, want %q", k, got, want)
	}
}
