package websocket

import (
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	gorilla "github.com/gorilla/websocket"
)

const (
	MaxControlMessageSize  = 64 * 1024
	MaxTerminalMessageSize = 66 * 1024
)

var upgrader = gorilla.Upgrader{}

type Connection struct {
	conn    *gorilla.Conn
	writeMu sync.Mutex
}

func Upgrade(w http.ResponseWriter, r *http.Request) (*Connection, error) {
	return upgrade(w, r, &upgrader, MaxTerminalMessageSize)
}

func UpgradeBrowser(w http.ResponseWriter, r *http.Request) (*Connection, error) {
	browserUpgrader := gorilla.Upgrader{CheckOrigin: sameOrigin}
	return upgrade(w, r, &browserUpgrader, MaxTerminalMessageSize)
}

func upgrade(w http.ResponseWriter, r *http.Request, upgrader *gorilla.Upgrader, readLimit int64) (*Connection, error) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return nil, err
	}
	conn.SetReadLimit(readLimit)
	return &Connection{conn: conn}, nil
}

func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	parsed, err := url.Parse(origin)
	return err == nil && strings.EqualFold(parsed.Host, r.Host)
}

func (c *Connection) ReadMessage(deadline time.Time) (int, []byte, error) {
	if err := c.conn.SetReadDeadline(deadline); err != nil {
		return 0, nil, err
	}
	return c.conn.ReadMessage()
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

func (c *Connection) WriteBinary(deadline time.Time, data []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if err := c.conn.SetWriteDeadline(deadline); err != nil {
		return err
	}
	return c.conn.WriteMessage(gorilla.BinaryMessage, data)
}

func (c *Connection) Close() error {
	return c.conn.Close()
}
