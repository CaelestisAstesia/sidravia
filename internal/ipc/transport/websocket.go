package transport

import (
	"context"
	"errors"

	"github.com/coder/websocket"
)

// WebSocket wraps an established WebSocket connection. Read accepts the
// existing server's binary request messages when acceptBinary is true.
func WebSocket(conn *websocket.Conn, acceptBinary bool) Connection {
	return &webSocket{conn: conn, acceptBinary: acceptBinary}
}

type webSocket struct {
	conn         *websocket.Conn
	acceptBinary bool
}

func (s *webSocket) Read(ctx context.Context, limit int64) ([]byte, error) {
	s.conn.SetReadLimit(limit)
	kind, data, err := s.conn.Read(ctx)
	if err != nil {
		return nil, err
	}
	if !s.acceptBinary && kind != websocket.MessageText {
		return nil, errors.New("ipc websocket: expected a text message")
	}
	return data, nil
}

func (s *webSocket) Write(ctx context.Context, data []byte) error {
	return s.conn.Write(ctx, websocket.MessageText, data)
}

func (s *webSocket) Close() error {
	return s.conn.CloseNow()
}
