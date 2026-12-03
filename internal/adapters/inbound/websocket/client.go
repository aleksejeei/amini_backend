package websocket

import (
	"sync"
	"time"

	"amini/internal/domain"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

const (
	wsWriteWait  = 10 * time.Second
	wsPongWait   = 60 * time.Second
	wsPingPeriod = 30 * time.Second
)

type wsClient struct {
	sessionID string
	conn      *websocket.Conn
	user      domain.User
	send      chan wsOutboundEnvelope
	sendMu    sync.RWMutex
	closed    bool
	closeOnce sync.Once
}

func newWSClient(conn *websocket.Conn, user domain.User) *wsClient {
	return &wsClient{
		sessionID: uuid.NewString(),
		conn:      conn,
		user:      user,
		send:      make(chan wsOutboundEnvelope, 64),
	}
}

func (c *wsClient) enqueue(envelope wsOutboundEnvelope) bool {
	c.sendMu.RLock()
	if c.closed {
		c.sendMu.RUnlock()
		return false
	}
	select {
	case c.send <- envelope:
		c.sendMu.RUnlock()
		return true
	default:
		c.sendMu.RUnlock()
		c.close()
		return false
	}
}

func (c *wsClient) close() {
	c.closeOnce.Do(func() {
		c.sendMu.Lock()
		c.closed = true
		close(c.send)
		c.sendMu.Unlock()
		_ = c.conn.Close()
	})
}

func (c *wsClient) writePump() {
	ticker := time.NewTicker(wsPingPeriod)
	defer func() {
		ticker.Stop()
		_ = c.conn.Close()
	}()

	for {
		select {
		case envelope, ok := <-c.send:
			_ = c.conn.SetWriteDeadline(time.Now().Add(wsWriteWait))
			if !ok {
				_ = c.conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
				return
			}
			if err := c.conn.WriteJSON(envelope); err != nil {
				c.close()
				return
			}
		case <-ticker.C:
			_ = c.conn.SetWriteDeadline(time.Now().Add(wsWriteWait))
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				c.close()
				return
			}
		}
	}
}
