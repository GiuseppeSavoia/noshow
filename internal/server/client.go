package server

import (
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/GiuseppeSavoia/noshow/internal/resp"
)

// client is a connection.
type client struct {
	id      int64
	conn    net.Conn
	trusted atomic.Bool   // it knows the password, or there is none
	gone    chan struct{} // closed when nothing more will be written

	// This belongs to Server.run.
	name       string
	resp3      bool
	channels   []string
	leaving    bool // nothing more is read from it
	inMulti    bool
	spoiled    bool // one of the queued commands was wrong
	queued     [][]string
	queuedSize int

	mu      sync.Mutex
	changed sync.Cond // any of the following
	items   []any     // to be written, in order
	flying  int       // commands that have not been answered
	weight  int       // and their size
	closed  bool
}

// What else can be in client.items, besides replies.
type (
	setProtocol int
	answered    int // a command of this size
	hangUp      struct{}
)

const (
	maxFlying  = 1024    // commands of one client that are read ahead
	maxWeight  = 1 << 20 // and bytes
	maxItems   = 1 << 18 // a client that does not read its messages is cut off
	writeLimit = 10 * time.Second
)

func newClient(id int64, conn net.Conn) *client {
	c := &client{id: id, conn: conn, gone: make(chan struct{})}
	c.changed.L = &c.mu
	return c
}

// answered waits until every command has been answered.
func (c *client) answered() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for !c.closed && c.flying > 0 {
		c.changed.Wait()
	}
}

// admit waits until there is room for one more command. It returns false if the client is gone.
func (c *client) admit(size int) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for !c.closed && c.flying > 0 && (c.flying == maxFlying || c.weight+size > maxWeight) {
		c.changed.Wait()
	}
	c.flying++
	c.weight += size
	return !c.closed
}

// send never waits.
func (c *client) send(items ...any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	c.items = append(c.items, items...)
	if len(c.items) > maxItems {
		c.shut()
	}
	c.changed.Broadcast()
}

// shut is called with the mutex held.
func (c *client) shut() {
	c.closed, c.items = true, nil
	c.conn.Close()
	c.changed.Broadcast()
}

// write writes what send gets, until the client leaves or something goes wrong.
func (c *client) write() {
	defer close(c.gone)
	out := resp.NewWriter(c.conn)
	for {
		c.mu.Lock()
		for len(c.items) == 0 && !c.closed {
			c.changed.Wait()
		}
		items, closed := c.items, c.closed
		c.items = nil
		c.mu.Unlock()
		if closed {
			return
		}
		commands, weight := 0, 0
		c.conn.SetWriteDeadline(time.Now().Add(writeLimit))
		for _, item := range items {
			switch item := item.(type) {
			case setProtocol:
				out.Resp3 = item == 3
			case answered:
				commands++
				weight += int(item)
			case hangUp:
				closed = true
			default:
				out.Value(item)
			}
			if closed {
				break
			}
		}
		err := out.Flush()
		c.mu.Lock()
		c.flying -= commands
		c.weight -= weight
		if closed || err != nil {
			c.shut()
		}
		c.changed.Broadcast()
		c.mu.Unlock()
	}
}
