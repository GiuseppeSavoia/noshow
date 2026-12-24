package server

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/GiuseppeSavoia/noshow/internal/resp"
)

func launch(t *testing.T, cfg Config) *Server {
	t.Helper()
	if cfg.Path == "" {
		cfg.Path = filepath.Join(t.TempDir(), "noshow.db")
	}
	cfg.Addr, cfg.Version = "127.0.0.1:0", "test"
	s, err := Start(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Stop(); s.Wait() })
	return s
}

type peer struct {
	t    *testing.T
	conn net.Conn
	r    *resp.Reader
	w    *resp.Writer
}

func dial(t *testing.T, s *Server) *peer {
	t.Helper()
	conn, err := net.Dial("tcp", s.Addr())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	conn.SetDeadline(time.Now().Add(20 * time.Second))
	return &peer{t, conn, resp.NewReader(conn), resp.NewWriter(conn)}
}

func (p *peer) ask(args ...string) any {
	p.w.Command(args...)
	p.w.Flush()
	return p.next()
}

func (p *peer) next() any {
	v, err := p.r.Reply()
	if err != nil {
		return err
	}
	return v
}

func TestManyClients(t *testing.T) {
	before := runtime.NumGoroutine()
	path := filepath.Join(t.TempDir(), "noshow.db")
	s := launch(t, Config{Path: path})
	listener := dial(t, s)
	listener.ask("SUBSCRIBE", "missing", "cleared") // and never reads again
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Go(func() {
			p := dial(t, s)
			for j := range 20 {
				if got := p.ask("SEEN", fmt.Sprintf("a:%d:%d", i, j)); got != int64(1) {
					t.Errorf("got %v", got)
				}
			}
			for j := range 500 { // a pipeline, longer than what is read ahead
				p.w.Command("SEEN", fmt.Sprintf("b:%d:%d", i, j), fmt.Sprintf("c:%d:%d", i, j))
			}
			p.w.Flush()
			for range 500 {
				if got := p.next(); got != int64(2) {
					t.Errorf("got %v", got)
				}
			}
			p.conn.Close()
		})
	}
	wg.Wait()
	s.Stop()
	if err := s.Wait(); err != nil {
		t.Fatal(err)
	}
	if err := listener.next(); err == nil {
		t.Error("the connection was not closed")
	}
	s = launch(t, Config{Path: path})
	if got := dial(t, s).ask("KEYS"); len(got.([]any)) != 40*(20+1000) {
		t.Errorf("%d keys after a restart", len(got.([]any)))
	}
	s.Stop()
	s.Wait()
	for range 100 {
		if runtime.NumGoroutine() <= before {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	buf := make([]byte, 1<<16)
	t.Errorf("%d goroutines before, %d after\n%s", before, runtime.NumGoroutine(), buf[:runtime.Stack(buf, true)])
}

func TestHalfClosed(t *testing.T) {
	s := launch(t, Config{})
	conn, _ := net.Dial("tcp", s.Addr())
	defer conn.Close()
	io.WriteString(conn, "SEEN a\r\nGET a\r\nQUIT\r\nSEEN b\r\n")
	conn.(*net.TCPConn).CloseWrite()
	if got, err := io.ReadAll(conn); string(got) != ":1\r\n$8\r\nlearning\r\n+OK\r\n" || err != nil {
		t.Errorf("got %q %v", got, err)
	}
	conn, _ = net.Dial("tcp", s.Addr())
	defer conn.Close()
	io.WriteString(conn, "*1\r\n$4\r\nKEYS\r\n*1\r\nKEYS\r\n")
	if got, _ := io.ReadAll(conn); string(got) != "*1\r\n$1\r\na\r\n-ERR Protocol error: expected '$', got 'K'\r\n" {
		t.Errorf("got %q", got)
	}
}

// TestHTTP: nothing that a browser or an HTTP library can send makes noshow do anything.
func TestHTTP(t *testing.T) {
	s := launch(t, Config{})
	hc := http.Client{Timeout: 5 * time.Second}
	const evil = "\r\nSEEN evil\r\n*2\r\n$4\r\nSEEN\r\n$4\r\nevil\r\n"
	for _, method := range []string{"GET", "HEAD", "POST", "PUT", "DELETE", "OPTIONS", "PATCH", "SEEN", "PING"} {
		r, err := http.NewRequest(method, "http://"+s.Addr()+"/", strings.NewReader(strings.Repeat(evil, 50)))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("X-Evil", "SEEN evil")
		if answer, err := hc.Do(r); err == nil {
			t.Errorf("%s: got an HTTP answer, %s", method, answer.Status)
		}
	}
	for _, line := range []string{"CLIENT libcurl 8.14.1\r\nSEEN evil\r\nQUIT\r\n", "\x16\x03\x01\x02\x00\x01\r\nSEEN evil\r\n", "EHLO x\r\nSEEN evil\r\n", "Host: x\r\nSEEN evil\r\n", "WHY evil\r\nSEEN evil\r\n"} {
		conn, _ := net.Dial("tcp", s.Addr())
		io.WriteString(conn, line)
		conn.SetDeadline(time.Now().Add(5 * time.Second))
		if _, err := io.ReadAll(conn); err != nil && !strings.Contains(err.Error(), "reset") {
			t.Errorf("%q: %v", line, err)
		}
		conn.Close()
	}
	if got := dial(t, s).ask("KEYS"); len(got.([]any)) != 0 {
		t.Errorf("got %v", got)
	}
}

func TestLimits(t *testing.T) {
	s := launch(t, Config{MaxClients: 2, Password: "sesame", loginTime: 300 * time.Millisecond})
	p, q := dial(t, s), dial(t, s)
	if got := p.ask("AUTH", "sesame"); got != resp.Status("OK") {
		t.Errorf("got %v", got)
	}
	if got := dial(t, s).next(); got != resp.Error("ERR max number of clients reached") {
		t.Errorf("a third client: %v", got)
	}
	if got := q.ask("AUTH", strings.Repeat("x", 5000)); got != resp.Error("ERR Protocol error: invalid bulk length") {
		t.Errorf("a long password: %v", got)
	}
	time.Sleep(600 * time.Millisecond)
	if got := p.ask("SEEN", strings.Repeat("x", 200), strings.Repeat("y", 5000)); got == nil || !strings.HasPrefix(string(got.(resp.Error)), "ERR invalid key 'yyy") {
		t.Errorf("a client that knows the password and has been quiet for a while: %v", got)
	}
	start := time.Now()
	if got := dial(t, s).next(); got != io.EOF || time.Since(start) > 5*time.Second {
		t.Errorf("a client that never says the password: %v", got)
	}
}

func TestStart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "noshow.db")
	s := launch(t, Config{Path: path})
	other := filepath.Join(t.TempDir(), "noshow.db")
	for _, x := range []struct {
		cfg  Config
		want string
	}{
		{Config{Addr: "127.0.0.1:0", Path: path}, "another noshow is using "},
		{Config{Addr: s.Addr(), Path: other}, s.Addr() + " is already in use, is noshow already running?"},
		{Config{Addr: "6674", Path: other}, "'6674' is not an address, use something like 127.0.0.1:6674"},
		{Config{Addr: "0.0.0.0:0", Path: other}, "refusing to listen on 0.0.0.0:0 without a password, set NOSHOW_PASSWORD"},
		{Config{Addr: ":0", Path: other}, "refusing to listen on :0 without a password"},
		{Config{Addr: "0.0.0.0:0", Path: other, Password: "short"}, "the password is too short"},
		{Config{Addr: "127.0.0.1:0", Path: other, Webhook: "hooks.example.com/x"}, "the address of the webhook must begin with http"},
	} {
		if s, err := Start(x.cfg); err == nil || !strings.Contains(err.Error(), x.want) {
			t.Errorf("%+v: got %v", x.cfg, err)
			if s != nil {
				s.Stop()
			}
		}
	}
}

// receiver is the other side of a webhook.
type receiver struct {
	*httptest.Server
	mu     sync.Mutex
	got    []message
	when   []time.Time
	status []int // to answer with; then 200
	news   chan message
}

func newReceiver(t *testing.T, status ...int) *receiver {
	r := &receiver{status: status, news: make(chan message, 100)}
	r.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		var m message
		body, _ := io.ReadAll(q.Body)
		if err := json.Unmarshal(body, &m); err != nil || q.Method != "POST" || q.Header.Get("Content-Type") != "application/json" || q.URL.Path != "/hook" {
			t.Errorf("%s %s %q %v", q.Method, q.URL, body, err)
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		if len(r.status) > 0 {
			code := r.status[0]
			r.status = r.status[1:]
			w.Header().Set("Location", "/elsewhere")
			w.WriteHeader(code)
			return
		}
		r.got, r.when = append(r.got, m), append(r.when, time.Now())
		r.news <- m
	}))
	t.Cleanup(r.Close)
	return r
}

func (r *receiver) wait(t *testing.T) message {
	t.Helper()
	select {
	case m := <-r.news:
		return m
	case <-time.After(10 * time.Second):
		t.Fatal("nothing came")
		return message{}
	}
}

func TestWebhook(t *testing.T) {
	r := newReceiver(t, 500, 302)
	path := filepath.Join(t.TempDir(), "noshow.db")
	cfg := Config{Path: path, Webhook: r.URL + "/hook", gather: 100 * time.Millisecond, pause: 700 * time.Millisecond}
	s := launch(t, cfg)
	p := dial(t, s)
	for _, k := range []string{"job:a", "job:b", "solo"} {
		p.ask("EXPECT", k, "WITHIN", "1s")
	}
	m := r.wait(t) // after two failures
	slices.Sort(m.Missing)
	if m.MissingCount != 3 || !slices.Equal(m.Missing, []string{"job:a", "job:b", "solo"}) || m.ClearedCount != 0 || m.Cleared == nil || strings.Count(m.Text, "missing since ") != 2 ||
		!strings.Contains(m.Text, "all the 2 keys of job:*: job:a, job:b") {
		t.Errorf("got %+v", m)
	}
	info := ""
	for i := 0; i < 100 && !strings.Contains(info, "webhook_pending:0\r\n"); i++ { // our answer may still be on its way
		time.Sleep(10 * time.Millisecond)
		info = p.ask("INFO").(string)
	}
	if !strings.Contains(info, "webhook_pending:0\r\n") || strings.Contains(info, r.URL) {
		t.Errorf("got %s", info)
	}
	p.ask("SEEN", "solo")
	p.ask("DEL", "job:b")
	p.ask("EXPECT", "brief", "WITHIN", "100ms")
	time.Sleep(200 * time.Millisecond)
	p.ask("SEEN", "brief") // it is over before the next request leaves
	m = r.wait(t)
	if m.MissingCount != 0 || !slices.Equal(m.Cleared, []string{"job:b", "solo"}) || m.Text != "no longer missing: job:b, solo" {
		t.Errorf("got %+v", m)
	}
	if d := r.when[1].Sub(r.when[0]); d < 600*time.Millisecond {
		t.Errorf("the second request came %v after the first", d)
	}
	p.ask("SEEN", "job:a")
	s.Stop() // what is still to be told is told now
	s.Wait()
	if m = r.wait(t); !slices.Equal(m.Cleared, []string{"job:a"}) {
		t.Errorf("got %+v", m)
	}
	s = launch(t, cfg)
	dial(t, s).ask("EXPECT", "again", "WITHIN", "100ms")
	r.wait(t)
	s.Stop()
	s.Wait()
	s = launch(t, cfg) // it cannot know whether the other side has understood
	if m = r.wait(t); !slices.Equal(m.Missing, []string{"again"}) {
		t.Errorf("got %+v", m)
	}
}

func TestSlowReader(t *testing.T) {
	s := launch(t, Config{})
	slow, fast := dial(t, s), dial(t, s)
	keys := []string{"SEEN"}
	for i := range 20000 {
		keys = append(keys, fmt.Sprintf("a-rather-long-name-for-a-key:%d", i))
	}
	fast.ask(keys...)
	for range 300 { // the answers are 200 MB, which it never reads
		slow.w.Command("KEYS")
	}
	slow.w.Flush()
	start := time.Now()
	for range 20 {
		if got := fast.ask("GET", keys[1]); got != "learning" {
			t.Errorf("got %v", got)
		}
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("a slow client made the others wait for %v", d)
	}
}

// FuzzServer: whatever comes in, the server stays up, and what goes out is RESP.
func FuzzServer(f *testing.F) {
	for _, s := range []string{"SEEN a\r\nGET a\r\n", "*2\r\n$4\r\nSEEN\r\n$1\r\na\r\n", "MULTI\r\nSEEN a b c AT 1\r\nEXEC\r\n", "HELLO 3\r\nSUBSCRIBE missing\r\nPING\r\n", "EXPECT a EVERY 1h GRACE 5m\r\nWHY a\r\nNEXT\r\nINFO\r\nDEL a\r\n", "EXPECT a BY 2030-01-01\r\nEXPECT a AUTO\r\nKEYS *\r\n"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		b := newBench(t, Config{})
		in := resp.NewReader(bytes.NewReader(data))
		for {
			args, err := in.Command()
			if err != nil {
				break
			}
			b.s.requests <- request{b.c, b.s.pulse.beat(), args, false}
			b.wait(time.Duration(len(args)) * time.Minute)
		}
		var out bytes.Buffer
		w := resp.NewWriter(&out)
		n := 0
		for _, x := range b.c.items {
			switch x := x.(type) {
			case answered, hangUp:
			case setProtocol:
				w.Resp3 = x == 3
			default:
				w.Value(x)
				n++
			}
		}
		w.Flush()
		r := resp.NewReader(bufio.NewReader(&out))
		for range n {
			if _, err := r.Reply(); err != nil {
				t.Fatalf("%q: %v", data, err)
			}
		}
	})
}
