package transport

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"net"
	"sync"
	"time"
)

const streamHeaderSize = 4

// Stream wraps a trusted byte connection. Each message starts with its length
// in a four-byte unsigned big-endian header, followed by the message bytes.
func Stream(conn net.Conn) Connection {
	return &stream{conn: conn}
}

type stream struct {
	conn      net.Conn
	closeOnce sync.Once
	closeErr  error
}

func (s *stream) Read(ctx context.Context, limit int64) ([]byte, error) {
	end, err := armDeadline(ctx, s.conn.SetReadDeadline)
	if err != nil {
		return nil, err
	}
	defer end()

	var header [streamHeaderSize]byte
	if _, err := io.ReadFull(s.conn, header[:]); err != nil {
		return nil, err
	}
	length := int64(binary.BigEndian.Uint32(header[:]))
	if length > limit || length > math.MaxInt {
		return nil, fmt.Errorf("ipc stream: message exceeds limit %d", limit)
	}
	message := make([]byte, int(length))
	if _, err := io.ReadFull(s.conn, message); err != nil {
		return nil, err
	}
	return message, nil
}

func (s *stream) Write(ctx context.Context, data []byte) error {
	if uint64(len(data)) > math.MaxUint32 {
		return fmt.Errorf("ipc stream: message length %d is not representable", len(data))
	}
	end, err := armDeadline(ctx, s.conn.SetWriteDeadline)
	if err != nil {
		return err
	}
	defer end()

	var header [streamHeaderSize]byte
	binary.BigEndian.PutUint32(header[:], uint32(len(data)))
	buffers := net.Buffers{header[:]}
	if len(data) != 0 {
		buffers = append(buffers, data)
	}
	written, err := buffers.WriteTo(s.conn)
	if err == nil && written != streamHeaderSize+int64(len(data)) {
		return io.ErrShortWrite
	}
	return err
}

func (s *stream) Close() error {
	s.closeOnce.Do(func() { s.closeErr = s.conn.Close() })
	return s.closeErr
}

// The next call resets this side's deadline. Waiting for a cancellation that
// has already started keeps it from setting a deadline on the next operation.
func armDeadline(ctx context.Context, set func(time.Time) error) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	deadline, _ := ctx.Deadline()
	if err := set(deadline); err != nil {
		return nil, err
	}
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_ = set(time.Now())
		close(done)
	})
	return func() {
		if !stop() {
			<-done
		}
	}, nil
}
