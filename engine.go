package ember

import (
	"os"
	"path/filepath"
)

const logFileName = "wal.log"

// Options configures Open.
type Options struct {
	Sync SyncPolicy
}

// Engine is a DB backed by a write-ahead log and a skiplist memtable.
type Engine struct { /* wal, memtable, closed flag */
	log      *LogWriter
	memtable *SkipList
	closed   bool
}

var _ DB = (*Engine)(nil)

// Open creates dir if needed, recovers <dir>/wal.log, rebuilds the memtable from it
// and returns a ready engine.
func Open(dir string, opts Options) (*Engine, error) {
	dirPath := dir
	if err := os.MkdirAll(dirPath, 0755); err != nil {
		return nil, err
	}
	logFilePath := filepath.Join(dirPath, logFileName)

	recoveryResult, err := RecoverLog(logFilePath)
	if err != nil {
		return nil, err
	}

	log, err := OpenLogWriter(logFilePath, opts.Sync)
	if err != nil {
		return nil, err
	}

	memtable := NewSkipList()
	for _, record := range recoveryResult.Records {
		switch record.Kind {
		case KindPut:
			memtable.Put(record.Key, record.Value)
		case KindDelete:
			memtable.Delete(record.Key)
		}
	}
	return &Engine{
		log:      log,
		memtable: memtable,
		closed:   false,
	}, nil

}

func (e *Engine) Put(key, value []byte) error {
	err := e.write(key, value, KindPut)
	return err
}

func (e *Engine) Get(key []byte) ([]byte, error) {
	// e.memtable.Print()
	if e.closed {
		return nil, ErrClosed
	}

	val, kind, found := e.memtable.Lookup(key)
	// fmt.Printf("Get(%q) = %q, %v; want %q\n", key, val, kind, KindPut)
	if found && kind == KindPut {
		return val, nil
	}
	return nil, ErrNotFound
} // ErrNotFound if absent or deleted

func (e *Engine) Delete(key []byte) error {
	err := e.write(key, nil, KindDelete)
	return err
}

func (e *Engine) Close() error {
	if e.closed {
		return nil
	}

	err := e.log.Close()
	if err != nil {
		return err
	}
	e.closed = true
	return nil
}

func (e *Engine) write(key, value []byte, kind Kind) error {
	if e.closed {
		return ErrClosed
	}
	err := e.log.Append(Record{Key: key, Value: value, Kind: kind})
	if err != nil {
		return err
	}
	switch kind {
	case KindPut:
		e.memtable.Put(key, value)
	case KindDelete:
		e.memtable.Delete(key)
	}

	return nil
}
