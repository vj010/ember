package ember

import "errors"

var (
	ErrNotFound = errors.New("ember: key not found")
	ErrClosed   = errors.New("ember: database closed")
)

// DB is the contract every storage implementation in this course satisfies.
type DB interface {
	Put(key, value []byte) error
	Get(key []byte) ([]byte, error) // returns ErrNotFound if absent
	Delete(key []byte) error        // deleting a missing key is not an error
	Close() error                   // safe to call more than once
}
