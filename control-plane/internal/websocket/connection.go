package websocket

import (
	"net/http"
	"sync"
	"time"

	gorilla "github.com/gorilla/websocket"
)

const MaxControlMessageSize = 64 * 1024

var upgrader = gorilla.Upgrader{}

type Connection struct {
	conn    *gorilla.Conn
	writeMu sync.Mutex
}

func Upgrade(w http.ResponseWriter, r *http.Request) (*Connection, error) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return nil, err
	}
	conn.SetReadLimit(MaxControlMessageSize)
	return &Connection{conn: conn}, nil
}

func (c *Connection) ReadJSON(deadline time.Time, value any) error {
	if err := c.conn.SetReadDeadline(deadline); err != nil {
		return err
	}
	return c.conn.ReadJSON(value)
}

func (c *Connection) WriteJSON(deadline time.Time, value any) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if err := c.conn.SetWriteDeadline(deadline); err != nil {
		return err
	}
	return c.conn.WriteJSON(value)
}

func (c *Connection) Close() error {
	return c.conn.Close()
}
