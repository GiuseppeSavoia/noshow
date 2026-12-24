package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/GiuseppeSavoia/noshow/internal/engine"
	"github.com/GiuseppeSavoia/noshow/internal/resp"
	"github.com/GiuseppeSavoia/noshow/internal/store"
	"github.com/GiuseppeSavoia/noshow/internal/when"
)

// Config is what can be chosen when the server starts. Nothing of it can be changed by a client.
type Config struct {
	Addr       string
	Path       string // of the file
	Password   string
	Webhook    string        // a URL
	Forget     time.Duration // keys from which nothing is expected are deleted after a silence like this; 0 = 400 days
	MaxKeys    int           // 0 = a million
	MaxClients int           // 0 = ten thousand
	Version    string
	Print      func(line string) // for people

	// for tests
	clock         func() time.Time
	gather, pause time.Duration // see webhook
	loginTime     time.Duration
}

const (
	minPassword = 16 // characters, for a server that others can reach
	round       = 8192
	heartbeat   = time.Second
	stall       = 3 * time.Second // the process has not run for this long: nobody was listening
	settle      = 50 * time.Millisecond
	tickEvery   = time.Minute
	forgetEvery = time.Hour
	lastWords   = 3 * time.Second // to deliver replies and news when the server stops
)

// Server is a running noshow.
//
// Everything that matters happens in one goroutine, run: it owns the core, the channels and what each client has said about itself. For every
// client one goroutine reads commands and another writes replies, so that nobody ever waits for a slow one. Replies leave when the commands
// that they answer are on disk.
type Server struct {
	cfg     Config
	core    *core
	journal *Journal
	hook    *webhook
	pulse   pulse
	started int64

	listener net.Listener
	requests chan request
	calls    chan func()   // to be run by run
	quit     chan struct{} // closed when the server begins to stop
	done     chan struct{} // closed when it has stopped
	stop     context.CancelFunc
	err      error

	lines    chan string                 // for cfg.Print, which may be slow
	lost     int                         // lines for which there was no room
	audience map[string]map[*client]bool // by channel
	outgoing []delivery                  // replies that wait for the disk
	nextTick int64
	nextTidy int64

	mu       sync.Mutex
	clients  map[*client]bool
	lastID   int64
	rejected atomic.Int64
}

type request struct {
	from  *client
	at    int64
	args  []string // nil: the client has gone
	typed bool     // it came as plain text
}

type delivery struct {
	to    *client
	items []any
}

// Start opens the file and the port, and returns when the server is ready.
func Start(cfg Config) (_ *Server, err error) {
	host, _, err := net.SplitHostPort(cfg.Addr)
	if err != nil {
		return nil, fmt.Errorf("'%s' is not an address, use something like 127.0.0.1:6674", cfg.Addr)
	}
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		if cfg.Password == "" {
			return nil, fmt.Errorf("refusing to listen on %s without a password, set NOSHOW_PASSWORD", cfg.Addr)
		}
		if len(cfg.Password) < minPassword {
			return nil, fmt.Errorf("the password is too short for a server that others can reach: use at least %d characters, for example those that come from: openssl rand -hex 16", minPassword)
		}
	}
	if cfg.Webhook != "" {
		if u, err := url.Parse(cfg.Webhook); err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
			return nil, errors.New("the address of the webhook must begin with http:// or https://")
		}
	}
	if cfg.Path, err = store.Resolve(cfg.Path); err != nil {
		return nil, err
	}
	unlock, err := store.Lock(cfg.Path)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			unlock()
		}
	}()
	listener, err := net.Listen("tcp", cfg.Addr) // those who come now wait until the file has been read
	if errors.Is(err, syscall.EADDRINUSE) {
		return nil, fmt.Errorf("%s is already in use, is noshow already running?", cfg.Addr)
	}
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			listener.Close()
		}
	}()
	s, err := newServer(cfg, store.OS{})
	if err != nil {
		return nil, err
	}
	debug.FreeOSMemory() // reading a long log leaves a lot behind
	s.listener = listener
	s.print(s.started, fmt.Sprintf("noshow %s listens on %s, its memory is %s", cfg.Version, listener.Addr(), cfg.Path))
	s.printNotes()
	s.print(s.started, s.core.e.Summary(func(string) bool { return true }))

	var ctx context.Context
	ctx, s.stop = context.WithCancel(context.Background())
	context.AfterFunc(ctx, func() { close(s.quit); listener.Close() })
	go s.beat()
	go s.accept()
	if s.hook != nil {
		go s.hook.run(ctx, s.call, s.core)
	}
	printed := make(chan struct{})
	go func() {
		defer close(printed)
		for line := range s.lines {
			s.cfg.Print(line)
		}
	}()
	go func() {
		s.err = s.run()
		s.stop()
		limit, cancel := context.WithTimeout(context.Background(), lastWords)
		defer cancel()
		s.hangUp(limit)
		close(s.lines)
		select {
		case <-printed:
		case <-limit.Done():
		}
		unlock()
		close(s.done)
	}()
	return s, nil
}

// newServer makes everything that does not need a port.
func newServer(cfg Config, fs store.FS) (s *Server, err error) {
	if cfg.clock == nil {
		cfg.clock = time.Now
	}
	if cfg.Print == nil {
		cfg.Print = func(string) {}
	}
	cfg.Forget = cmp.Or(cfg.Forget, 400*when.Day)
	cfg.MaxKeys = cmp.Or(cfg.MaxKeys, 1_000_000)
	cfg.MaxClients = min(cmp.Or(cfg.MaxClients, 10_000), files()-32) // some are needed for other things than clients
	cfg.loginTime = cmp.Or(cfg.loginTime, loginTime)
	s = &Server{
		cfg: cfg, lines: make(chan string, 10_000),
		requests: make(chan request, 1024), calls: make(chan func()), quit: make(chan struct{}), done: make(chan struct{}),
		audience: map[string]map[*client]bool{channelMissing: {}, channelCleared: {}}, clients: map[*client]bool{},
	}
	s.pulse.clock = cfg.clock
	s.core, err = openCore(fs, cfg.Path, s.pulse.beat)
	if err != nil {
		return nil, err
	}
	s.started = s.core.e.Now()
	s.pulse.last = max(s.pulse.last, s.started) // the clock may be a little behind the file
	s.nextTidy = s.started + forgetEvery.Milliseconds()
	s.journal = NewJournal(s.core.e, s.print)
	if cfg.Webhook != "" {
		s.hook = newWebhook(cfg.Webhook, cmp.Or(cfg.gather, gather), cmp.Or(cfg.pause, pause))
	}
	return s, nil
}

// files is how many files the process may have open.
func files() int {
	var limit syscall.Rlimit
	if syscall.Getrlimit(syscall.RLIMIT_NOFILE, &limit) != nil {
		return 256
	}
	return int(min(limit.Cur, 1<<30))
}

// Addr is where the server listens.
func (s *Server) Addr() string { return s.listener.Addr().String() }

// Stop ends the server: what was received is answered, and everything is on disk.
func (s *Server) Stop() { s.stop() }

// Wait returns when the server has stopped, with the reason if nobody had asked it to.
func (s *Server) Wait() error {
	<-s.done
	return s.err
}

func (s *Server) printNotes() {
	for _, n := range s.core.notes {
		s.print(s.core.e.Now(), n)
	}
	s.core.notes = nil
}

// print does not wait either: somebody may have stopped the terminal with Ctrl-S.
func (s *Server) print(at int64, line string) {
	if s.lost > 0 {
		select {
		case s.lines <- fmt.Sprintf("%s  %d lines are missing here, there was no room for them", engine.Clock(at), s.lost):
			s.lost = 0
		default:
		}
	}
	select {
	case s.lines <- engine.Clock(at) + "  " + line:
	default:
		s.lost++
	}
}

// ---- time ----

// pulse is the clock of the server. It never goes back, and it notices when nobody was looking at it for a while: the machine was asleep, the
// process was suspended, or somebody has moved the hands forward. In all these cases arrivals may have been lost.
type pulse struct {
	clock  func() time.Time
	behind atomic.Int64 // by how much the system clock is behind this one, because it has gone back

	mu   sync.Mutex
	last int64
	gaps []gap // that nobody has taken yet
}

type gap struct{ from, to int64 }

// beat returns the time.
func (p *pulse) beat() int64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.clock().UnixMilli()
	if p.last != 0 && now-p.last > stall.Milliseconds() {
		p.gaps = append(p.gaps, gap{p.last, now})
	}
	p.behind.Store(max(0, p.last-now))
	p.last = max(p.last, now)
	return p.last
}

// take returns the gaps that were over at the given moment.
func (p *pulse) take(at int64) []gap {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for n < len(p.gaps) && p.gaps[n].to <= at {
		n++
	}
	taken := p.gaps[:n:n]
	p.gaps = p.gaps[n:]
	return taken
}

// beat keeps the pulse going even when the disk is slow and run has to wait for it: that is not a time in which nobody listens.
func (s *Server) beat() {
	t := time.NewTicker(heartbeat)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			s.pulse.beat()
		case <-s.quit:
			return
		}
	}
}

// ---- the loop ----

// call runs f where it can use the core. It returns false if the server is about to stop.
func (s *Server) call(f func()) bool {
	ran := make(chan struct{})
	select {
	case s.calls <- func() { f(); close(ran) }:
		<-ran
		return true
	case <-s.quit:
		return false
	}
}

func (s *Server) run() error {
	timer := time.NewTimer(0)
	for {
		select {
		case r := <-s.requests:
			s.handle(r)
		case f := <-s.calls:
			f()
		case <-timer.C:
		case <-s.quit:
			return s.finish()
		}
		if err := s.settle(); err != nil {
			return err
		}
		timer.Reset(s.untilNext())
	}
}

// settle answers everybody who is waiting, lets time pass, and makes it all public when it is on disk. Nobody is judged before everything
// that was received has been heard.
func (s *Server) settle() error {
	heard := false
	for range round {
		select {
		case r := <-s.requests:
			s.handle(r)
			continue
		default:
			heard = true
		}
		break
	}
	if heard {
		s.passTime(s.pulse.beat())
	}
	if err := s.commit(); err != nil {
		return err
	}
	if behind := time.Duration(s.pulse.behind.Load()) * time.Millisecond; behind > slack {
		return fmt.Errorf("the system clock went back by %s, and noshow cannot wait for so long. If the clock was wrong before and is right now, "+
			"start from a backup, or wait until %s", short(behind.Milliseconds()), engine.Clock(s.core.e.Now()-slack.Milliseconds()))
	}
	return s.tidy()
}

func (s *Server) commit() error {
	news, err := s.core.commit()
	if err != nil {
		return err // nobody gets a reply: nobody knows what is on disk
	}
	for _, d := range s.outgoing {
		d.to.send(d.items...)
	}
	clear(s.outgoing) // it may have been a lot
	s.outgoing = s.outgoing[:0]
	s.printNotes()
	if len(news) == 0 {
		return nil
	}
	for _, ev := range news {
		channel := channelCleared
		if ev.Missing {
			channel = channelMissing
		}
		for c := range s.audience[channel] {
			c.send(resp.Push{"message", channel, ev.Key})
		}
	}
	s.journal.Note(news)
	if s.hook != nil {
		s.hook.nudge()
	}
	return nil
}

func (s *Server) passTime(now int64) {
	for _, g := range s.pulse.take(now) {
		s.core.blind(g.from, g.to)
		s.print(g.to, fmt.Sprintf("nobody was listening from %s to %s", engine.Clock(g.from), engine.Clock(g.to)))
	}
	s.core.advance(now)
}

func (s *Server) untilNext() time.Duration {
	wait := heartbeat
	if at, ok := s.core.e.Next(); ok {
		// The arrival that would change everything may be here already, and not have been read yet.
		wait = min(wait, max(0, time.Duration(at-s.core.e.Now())*time.Millisecond+settle))
	}
	return wait
}

// tidy does what has to be done now and then.
func (s *Server) tidy() error {
	now := s.core.e.Now()
	if now >= s.nextTidy {
		s.nextTidy = now + forgetEvery.Milliseconds()
		if old := s.core.e.Idle(now - s.cfg.Forget.Milliseconds()); len(old) > 0 {
			s.core.do(recDelete, now, nil, old...)
			s.print(now, fmt.Sprintf("forgot %s, silent for %s and nothing was expected of them", engine.Some(old), short(s.cfg.Forget.Milliseconds())))
		}
	}
	if now >= s.nextTick {
		s.nextTick = now + tickEvery.Milliseconds()
		if err := s.core.tick(); err != nil {
			return err
		}
		if err := s.core.compact(); err != nil {
			return err
		}
		s.printNotes()
	}
	return nil
}

func (s *Server) handle(r request) {
	c := r.from
	if r.args == nil {
		for _, ch := range c.channels {
			delete(s.audience[ch], c)
		}
		return
	}
	if c.leaving {
		return
	}
	s.passTime(r.at)
	var items []any
	switch reply := s.execute(c, r.at, r.args).(type) {
	case many:
		items = reply
	case protocol:
		items = []any{setProtocol(reply.version), reply.reply}
	case goodbye:
		items = []any{reply.reply, hangUp{}}
		c.leaving = true
	case resp.Error:
		items = []any{reply}
		if r.typed { // whoever types makes mistakes, but so does a web page that talks to the wrong port
			items = append(items, hangUp{})
			c.leaving = true
		}
	default:
		items = []any{reply}
	}
	s.outgoing = append(s.outgoing, delivery{c, append(items, answered(size(r.args)))})
}

// finish ends the work: what has been received is answered, and what is known is on disk.
func (s *Server) finish() error {
	for {
		select {
		case r := <-s.requests:
			s.handle(r)
			continue
		default:
		}
		break
	}
	s.passTime(s.pulse.beat())
	if err := s.commit(); err != nil {
		return err
	}
	err := s.core.close()
	s.printNotes()
	s.print(s.core.e.Now(), "stopped")
	return err
}

// ---- clients ----

func (s *Server) accept() {
	pause := time.Duration(0)
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			pause = min(max(2*pause, 5*time.Millisecond), time.Second) // usually: too many open files
			time.Sleep(pause)
			continue
		}
		pause = 0
		s.mu.Lock()
		full := len(s.clients) >= s.cfg.MaxClients
		var c *client
		if !full {
			s.lastID++
			c = newClient(s.lastID, conn)
			c.trusted.Store(s.cfg.Password == "")
			s.clients[c] = true
		}
		s.mu.Unlock()
		if full {
			s.rejected.Add(1)
			conn.SetWriteDeadline(time.Now().Add(time.Second))
			conn.Write([]byte("-ERR max number of clients reached\r\n"))
			conn.Close()
			continue
		}
		go c.write()
		go s.serve(c)
	}
}

func (s *Server) connected() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.clients)
}

// serve reads the commands of a client and hands them to run.
func (s *Server) serve(c *client) {
	err := s.read(c)
	c.answered() // some send everything, say that there is no more, and wait for the replies
	var wrong resp.ProtocolError
	if errors.As(err, &wrong) {
		c.send(fail("%v", err), hangUp{})
	} else {
		c.send(hangUp{})
	}
	select {
	case s.requests <- request{from: c}:
	case <-s.done:
	}
	<-c.gone
	s.mu.Lock()
	delete(s.clients, c)
	s.mu.Unlock()
}

const (
	loginTime  = 10 * time.Second
	loginLimit = 4 << 10
)

func (s *Server) read(c *client) error {
	in := resp.NewReader(c.conn)
	in.Limit = loginLimit
	c.conn.SetReadDeadline(time.Now().Add(s.cfg.loginTime))
	known := false
	for {
		if !known {
			c.answered() // it may have said the password
			if known = c.trusted.Load(); known {
				in.Limit = resp.MaxCommand
				c.conn.SetReadDeadline(time.Time{})
			}
		}
		args, err := in.Command()
		if err != nil {
			return err
		}
		if !c.admit(size(args), heavy(args)) {
			return net.ErrClosed
		}
		select {
		case s.requests <- request{c, s.pulse.beat(), args, in.Inline()}:
		case <-s.quit:
			return net.ErrClosed
		}
	}
}

// hangUp closes all connections, after the replies have left.
func (s *Server) hangUp(limit context.Context) {
	s.mu.Lock()
	var list []*client
	for c := range s.clients {
		list = append(list, c)
	}
	s.mu.Unlock()
	for _, c := range list {
		c.send(hangUp{})
	}
	for _, c := range list {
		select {
		case <-c.gone:
		case <-limit.Done():
			c.conn.Close()
		}
	}
	if s.hook != nil {
		select {
		case <-s.hook.finished:
		case <-limit.Done():
		}
	}
}

func size(args []string) (n int) {
	for _, a := range args {
		n += len(a) + 16
	}
	return n
}
