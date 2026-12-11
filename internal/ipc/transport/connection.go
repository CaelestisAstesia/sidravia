// Package transport carries IPC messages independently of their contents.
package transport

import "context"

// Connection carries complete messages. One read and one write may run
// concurrently. Close must be safe to call concurrently and unblock I/O.
type Connection interface {
	Read(ctx context.Context, limit int64) ([]byte, error)
	Write(ctx context.Context, data []byte) error
	Close() error
}
