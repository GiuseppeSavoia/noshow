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
	name        string
	resp3       bool
	channels    []string
	leaving     bool // nothing more is read from it
	inMulti     bool
	spoiled     bool // one of the queued commands was wrong
	queued      [][]string
	queuedSize  int
	queuedHeavy int

	mu        sync.Mutex
	changed   sync.Cond // any of the following
	items     []any     // to be written, in order
	messages  int       // how many of them nobody has asked for
	unwritten int       // their size, more or less
	flying    int       // commands that have not been answered
	weight    int       // and their size
	closed    bool
}

// What else can be in client.items, besides replies.
type (
	setProtocol int
	answered    int // a command of this size
	hangUp      struct{}
)

const (
	maxFlying    = 1024     // commands of one client that are read ahead
	maxWeight    = 1 << 20  // and bytes
	maxUnwritten = 64 << 20 // bytes of replies after which no more commands are read: some clients send a long pipeline before they read
	maxMessages  = 1 << 18  // a client that does not read its messages is cut off
	writeLimit   = time.Minute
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

// admit waits until there is room for one more command. Long replies are prepared one at a time, each when the one before has left. It
// returns false if the client is gone.
func (c *client) admit(size int, heavy bool) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for !c.closed && (c.flying == maxFlying || c.flying > 0 && c.weight+size > maxWeight || c.unwritten > maxUnwritten || heavy && c.flying+c.unwritten > 0) {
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
	for _, x := range items {
		if size, ok := x.(answered); ok {
			c.flying--
			c.weight -= int(size)
			continue
		}
		if _, ok := x.(resp.Push); ok {
			c.messages++
		}
		c.items = append(c.items, x)
		c.unwritten += length(x)
	}
	if c.messages > maxMessages {
		c.shut()
	}
	c.changed.Broadcast()
}

// length is about what a reply takes.
func length(x any) (n int) {
	n = 16
	switch x := x.(type) {
	case string:
		n += len(x)
	case []string:
		n += size(x)
	case []any:
		for _, y := range x {
			n += length(y)
		}
	case resp.Push:
		n += length([]any(x))
	case resp.Map:
		n += length([]any(x))
	}
	return n
}

// patient is a connection that gives up when nothing gets through for a while, and not because a lot takes long.
type patient struct{ net.Conn }

func (p patient) Write(b []byte) (int, error) {
	p.SetWriteDeadline(time.Now().Add(writeLimit))
	return p.Conn.Write(b)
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
	out := resp.NewWriter(patient{c.conn})
	for {
		c.mu.Lock()
		for len(c.items) == 0 && !c.closed {
			c.changed.Wait()
		}
		items, closed, written := c.items, c.closed, c.unwritten
		c.items, c.messages = nil, 0
		c.mu.Unlock()
		if closed {
			return
		}
		for _, item := range items {
			switch item := item.(type) {
			case setProtocol:
				out.Resp3 = item == 3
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
		c.unwritten -= written
		if closed || err != nil {
			c.shut()
		}
		c.changed.Broadcast()
		c.mu.Unlock()
	}
}
