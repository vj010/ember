package ember

var _ DB = (*MemDB)(nil)

// MemDB is a simple in-memory DB. Not safe for concurrent use yet (Day 20).
type MemDB struct {
	store map[string][]byte
}

func NewMemDB() *MemDB {
	return &MemDB{store: make(map[string][]byte)}
}

func (db *MemDB) Put(key, value []byte) error {
	if db.store == nil {
		return ErrClosed
	}
	db.store[string(key)] = clone(value)
	return nil
}

func (db *MemDB) Get(key []byte) ([]byte, error) {
	if db.store == nil {
		return nil, ErrClosed
	}
	value, ok := db.store[string(key)]
	if !ok {
		return nil, ErrNotFound
	}
	return clone(value), nil
}

func (db *MemDB) Delete(key []byte) error {
	if db.store == nil {
		return ErrClosed
	}
	delete(db.store, string(key))
	return nil
}

func (db *MemDB) Close() error {
	db.store = nil
	return nil
}

// clone returns a non-nil copy, so an empty value stays distinct from a missing key.
func clone(b []byte) []byte {
	c := make([]byte, len(b))
	copy(c, b)
	return c
}
