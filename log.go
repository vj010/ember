package ember

import (
	"os"
	"path/filepath"
)

type SyncPolicy int

const (
	SyncNever SyncPolicy = iota
	SyncAlways
)

type LogWriter struct {
	file           *os.File
	syncPolicy     SyncPolicy
	reusableBuffer []byte
	closed         bool
}

func OpenLogWriter(path string, policy SyncPolicy) (*LogWriter, error) {
	var file *os.File
	if _, err := os.Stat(path); os.IsNotExist(err) {
		file, err = os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
		if err != nil {
			return nil, err
		}

		err = syncDir(file)
		if err != nil {
			return nil, err
		}

	} else {
		file, err = os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0644)
		if err != nil {
			return nil, err
		}
	}

	return &LogWriter{
		file:           file,
		syncPolicy:     policy,
		reusableBuffer: make([]byte, 0, 4096), // Preallocate a buffer for efficiency
		closed:         false,
	}, nil
}

func (w *LogWriter) Append(record Record) error {
	if w.closed {
		return ErrClosed
	}
	w.reusableBuffer = AppendRecord(w.reusableBuffer[:0], record)
	_, err := w.file.Write(w.reusableBuffer)
	if err != nil {
		return err
	}
	if w.syncPolicy == SyncAlways {
		err = w.Sync()
		if err != nil {
			return err
		}
	}
	return nil
}

func (w *LogWriter) Sync() error {
	if w.closed {
		return ErrClosed
	}

	err := w.file.Sync()
	if err != nil {
		return err
	}
	return nil
}

func (w *LogWriter) Close() error {
	if w.closed {
		return nil
	}
	syncError := w.Sync()
	closeError := w.file.Close()
	if closeError == nil {
		w.closed = true
	}
	if syncError != nil {
		return syncError
	}
	return closeError
}

func syncDir(file *os.File) error {

	filePath := file.Name()
	d, err := os.Open(filepath.Dir(filePath))
	if err != nil {
		return err
	}
	syncError := d.Sync()

	closeError := d.Close()
	if syncError != nil {
		return syncError
	}
	if closeError != nil {
		return closeError
	}
	return nil
}
