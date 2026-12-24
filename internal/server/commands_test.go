package server

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/GiuseppeSavoia/noshow/internal/engine"
	"github.com/GiuseppeSavoia/noshow/internal/resp"
)

// bench is a server without a network and without a clock of its own.
type bench struct {
	t   *testing.T
	s   *Server
	fs  memory
	now time.Time
	c   *client
}

func newBench(t *testing.T, cfg Config) *bench {
	b := &bench{t: t, fs: memory{}, now: time.UnixMilli(start)}
	cfg.Path, cfg.Version = "db", "test"
	cfg.clock = func() time.Time { return b.now }
	b.restart(cfg)
	return b
}

func (b *bench) restart(cfg Config) {
	s, err := newServer(cfg, b.fs)
	if err != nil {
		b.t.Fatal(err)
	}
	b.s = s
	b.c = b.visitor()
}

func (b *bench) visitor() *client {
	c := newClient(1, nil)
	c.trusted.Store(b.s.cfg.Password == "")
	return c
}

// wait lets time pass while the server is running, and suspend while it is not.
func (b *bench) wait(d time.Duration)    { b.s.pulse.last = 0; b.suspend(d) }
func (b *bench) suspend(d time.Duration) { b.now = b.now.Add(d); b.settle() }

func (b *bench) settle() {
	if err := b.s.settle(); err != nil {
		b.t.Fatal(err)
	}
}

// ask sends a line as a program would and returns the reply as text.
func (b *bench) ask(line string) string { return b.askAs(b.c, line) }

func (b *bench) askAs(c *client, line string) string {
	args, err := resp.Split(line)
	if err != nil {
		b.t.Fatal(err)
	}
	b.s.requests <- request{from: c, at: b.s.pulse.beat(), args: args}
	b.settle()
	return b.heard(c)
}

// heard returns what the client has been sent.
func (b *bench) heard(c *client) string {
	var out []string
	for _, x := range c.items {
		switch x := x.(type) {
		case answered:
		case setProtocol:
			out = append(out, fmt.Sprintf("<%d>", x))
		case hangUp:
			out = append(out, "<bye>")
		default:
			out = append(out, text(x))
		}
	}
	c.items = nil
	return strings.Join(out, " ")
}

func text(v any) string {
	switch v := v.(type) {
	case nil:
		return "nil"
	case []string:
		return "[" + strings.Join(v, " | ") + "]"
	case []any:
		var list []string
		for _, x := range v {
			list = append(list, text(x))
		}
		return "[" + strings.Join(list, " | ") + "]"
	case resp.Push:
		return ">" + text([]any(v))
	case resp.Map:
		return "%" + text([]any(v))
	case resp.Error:
		return "-" + string(v)
	}
	return fmt.Sprint(v)
}

// expect asks a series of questions: what is said, and what is answered.
func (b *bench) expect(pairs ...string) {
	b.t.Helper()
	for i := 0; i < len(pairs); i += 2 {
		if got := b.ask(pairs[i]); got != pairs[i+1] {
			b.t.Errorf("%s\n got %s\nwant %s", pairs[i], got, pairs[i+1])
		}
	}
}

func TestBackup(t *testing.T) {
	b := newBench(t, Config{})
	b.wait(2 * time.Hour)
	b.expect(
		"MISSING", "[]", "GET backup:nightly", "nil", "NEXT backup:nightly", "nil", "NEXT", "[]", "WHY", "[0 keys]",
		"WHY backup:nightly", "-ERR no such key 'backup:nightly'",
		"SEEN backup:nightly", "1", "GET backup:nightly", "learning", "NEXT backup:nightly", "nil")
	for range 13 {
		b.wait(24 * time.Hour)
		b.expect("SEEN backup:nightly", "1")
	}
	b.wait(time.Hour)
	b.expect(
		"GET backup:nightly", "ok",
		"NEXT backup:nightly", "2026-01-19T02:00:00Z",
		"NEXT", "[[2026-01-19T02:00:00Z | backup:nightly]]",
		"WHY backup:nightly", "[ok: expected by 2026-01-19T02:00:00Z, in 23h; missing after 2026-01-19T04:24:00Z"+
			" | last seen 2026-01-18T02:00:00Z, 1h ago; 14 arrivals in all"+
			" | it comes every 1d: on time 13 times out of the last 13 | patience: 2h 24m, a tenth of the gap]",
		"WHY", "[1 key: 1 ok]")
	b.wait(24 * time.Hour)
	b.expect("GET backup:nightly", "late", "MISSING", "[]")
	b.wait(3 * time.Hour)
	b.expect(
		"GET backup:nightly", "missing", "MISSING", "[backup:nightly]", "MISSING back*", "[backup:nightly]", "MISSING x*", "[]",
		"WHY", "[missing since 2026-01-19T04:24:00Z: backup:nightly, last seen 2026-01-18T02:00:00Z, it comes every 1d | 1 key: 1 missing]",
		"NEXT", "[]", "NEXT backup:nightly", "2026-01-19T02:00:00Z",
		"SEEN backup:nightly", "1", "GET backup:nightly", "ok", "MISSING", "[]", "KEYS", "[backup:nightly]",
		"DEL backup:nightly", "1", "DEL backup:nightly", "0", "GET backup:nightly", "nil", "KEYS", "[]")
}

func TestSeen(t *testing.T) {
	b := newBench(t, Config{MaxKeys: 5})
	b.expect(
		"SEEN", "-ERR wrong number of arguments for 'seen', use SEEN key [key ...] [AT time]",
		"SEEN a b AT 2026-01-04", "2", "SEEN a b AT 2026-01-04", "0", "SEEN a b c AT 1767484800", "1",
		"SEEN a AT 2026-01-04T01:00:00Z", "1", "SEEN a AT 2026-01-04T00:30:00Z", "0",
		"SEEN a AT", "-ERR syntax error, AT is followed by one time such as 2026-12-24T02:04:11Z, use SEEN key [key ...] [AT time]",
		"SEEN d AT 2026-01-04 02:04:11", "-ERR syntax error, AT is followed by one time such as 2026-12-24T02:04:11Z, use SEEN key [key ...] [AT time]",
		"SEEN d AT yesterday", "-ERR invalid time 'yesterday' (try 2026-12-24T18:00:00Z, 2026-12-24 or unix seconds)",
		"SEEN d AT 2026-01-05T00:01:01Z", "-ERR 2026-01-05T00:01:01Z is in the future, the clock of the server says 2026-01-05T00:00:00Z",
		"SEEN d AT 2026-01-05T00:00:59Z", "1", "WHY d", "[learning: 1 arrival so far, its silence means something after 4 | last seen 2026-01-05T00:00:00Z, just now; 1 arrival in all]",
		"SEEN prices:", "-ERR invalid key 'prices:': it ends with ':', is a variable empty?",
		"SEEN 'night backup'", "-ERR invalid key 'night backup': keys have no spaces",
		"SEEN e prices:*", "-ERR invalid key 'prices:*': '*' is for patterns",
		`SEEN ""`, "-ERR invalid key: it is empty", `SEEN "a\x00"`, "-ERR invalid key 'a?': keys have no spaces", `SEEN "\xff"`, "-ERR invalid key '\uFFFD': it is not UTF-8",
		"KEYS", "[a | b | c | d]",
		"SEEN e f", "-ERR there are 4 keys already: noshow is for things that come back, is there an id or a date in their names?",
		"EXPECT e WITHIN 1h", "2026-01-05T01:00:00Z", "EXPECT f WITHIN 1h", "-ERR there are 5 keys already: noshow is for things that come back, is there an id or a date in their names?",
		"SEEN a b c d e", "4")
}

func TestExpect(t *testing.T) {
	b := newBench(t, Config{})
	const usage = "-ERR syntax error, use EXPECT key WITHIN duration | BY time | EVERY duration [GRACE duration] | AUTO"
	b.expect(
		"EXPECT parcel:42 WITHIN 5d", "2026-01-10T00:00:00Z", "GET parcel:42", "ok", "NEXT parcel:42", "2026-01-10T00:00:00Z",
		"WHY parcel:42", "[ok: it has until 2026-01-10T00:00:00Z, 5d from now | never seen | set by hand: EXPECT parcel:42 BY 2026-01-10T00:00:00Z]",
		"EXPECT parcel:42 BY 2026-01-07", "2026-01-07T00:00:00Z",
		"EXPECT parcel:42 BY 2026-01-04", "-ERR 2026-01-04T00:00:00Z is already past, the clock of the server says 2026-01-05T00:00:00Z",
		"EXPECT parcel:42 BY 2926-01-04", "-ERR 2926-01-04T00:00:00Z is too far away",
		"EXPECT door EVERY 1h", "2026-01-05T01:03:00Z", "EXPECT door EVERY 1h GRACE 10m", "2026-01-05T01:10:00Z",
		"EXPECT nobody AUTO", "-ERR no such key 'nobody'",
		"EXPECT a WITHIN 5", "-ERR invalid duration '5' (try 90s, 5m, 1h30m, 5d or 2w)", "EXPECT a EVERY 1h GRACE x", "-ERR invalid duration 'x' (try 90s, 5m, 1h30m, 5d or 2w)",
		"EXPECT a WITHIN", usage, "EXPECT a SOON 5d", usage, "EXPECT a EVERY 1h GRACE", usage, "EXPECT a WITHIN 1h GRACE 5m", usage, "EXPECT a AUTO 1", usage,
		"KEYS", "[door | parcel:42]")
	b.wait(70*time.Minute + time.Second)
	b.expect("MISSING", "[door]", "WHY door", "[missing since 2026-01-05T01:10:00Z, for 1s | never seen | set by hand: EXPECT door EVERY 1h GRACE 10m]",
		"SEEN door", "1", "MISSING", "[]", "EXPECT door AUTO", "nil", "GET door", "learning")
	b.wait(48 * time.Hour)
	b.expect("MISSING", "[parcel:42]", "SEEN parcel:42", "1", "MISSING", "[]", "GET parcel:42", "learning")
}

func TestGroup(t *testing.T) {
	b := newBench(t, Config{})
	all := "SEEN"
	for i := range 40 {
		all += fmt.Sprintf(" prices:%02d", i)
	}
	for range 30 {
		b.wait(time.Hour)
		b.ask(all)
	}
	for range 5 {
		b.wait(time.Hour)
		b.ask(strings.Join(strings.Fields(all)[:30], " "))
	}
	want := "[missing since 2026-01-06T08:15:00Z: 11 of the 40 keys of prices:*, silent since between 2026-01-06T06:00:00Z and 2026-01-06T07:00:00Z: prices:29, prices:30, prices:31 and 8 more"
	if got := b.ask("WHY"); got != want+" | 40 keys: 29 ok, 11 missing]" {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if got := b.ask("WHY prices:3?"); got != want+" | 10 keys: 10 missing]" {
		t.Errorf("got %s", got)
	}
	b.expect("WHY other:*", "[0 keys]", "NEXT COUNT 2", "[[2026-01-06T12:00:00Z | prices:00] | [2026-01-06T12:00:00Z | prices:01]]", "NEXT COUNT 0", "[]",
		"NEXT COUNT -1", "-ERR syntax error, use NEXT key | NEXT [COUNT n]", "NEXT LIMIT 1", "-ERR syntax error, use NEXT key | NEXT [COUNT n]")
}

func TestMessages(t *testing.T) {
	b := newBench(t, Config{})
	x, y, z := b.visitor(), b.visitor(), b.visitor()
	y.resp3 = true
	if got := b.askAs(x, "SUBSCRIBE missing cleared"); got != ">[subscribe | missing | 1] >[subscribe | cleared | 2]" {
		t.Errorf("got %s", got)
	}
	if got := b.askAs(y, "SUBSCRIBE missing missing"); got != ">[subscribe | missing | 1] >[subscribe | missing | 1]" {
		t.Errorf("got %s", got)
	}
	if got := b.askAs(z, "SUBSCRIBE mising"); got != "-ERR no such channel 'mising', there are missing and cleared" {
		t.Errorf("got %s", got)
	}
	b.expect("EXPECT a WITHIN 1s", "2026-01-05T00:00:01Z")
	b.wait(2 * time.Second)
	b.expect("SEEN a", "1")
	if got := b.heard(x); got != ">[message | missing | a] >[message | cleared | a]" {
		t.Errorf("got %s", got)
	}
	if got := b.heard(y); got != ">[message | missing | a]" {
		t.Errorf("got %s", got)
	}
	for _, q := range [][3]string{
		{"PING", "[pong | ]", "PONG"}, {"PING hi", "[pong | hi]", "hi"},
		{"GET a", "-ERR only SUBSCRIBE, UNSUBSCRIBE, PING and QUIT are possible while waiting for messages", "learning"},
		{"UNSUBSCRIBE", ">[unsubscribe | missing | 1] >[unsubscribe | cleared | 0]", ">[unsubscribe | missing | 0]"},
		{"UNSUBSCRIBE", ">[unsubscribe | nil | 0]", ">[unsubscribe | nil | 0]"}, {"GET a", "learning", "learning"},
	} {
		if got := b.askAs(x, q[0]); got != q[1] {
			t.Errorf("RESP2 %s: got %s", q[0], got)
		}
		if got := b.askAs(y, q[0]); got != q[2] {
			t.Errorf("RESP3 %s: got %s", q[0], got)
		}
	}
	b.expect("EXPECT a WITHIN 1s", "2026-01-05T00:00:03Z")
	b.wait(2 * time.Second)
	if got := b.heard(x) + b.heard(y); got != "" {
		t.Errorf("after UNSUBSCRIBE: %s", got)
	}
	b.askAs(x, "SUBSCRIBE cleared")
	b.s.handle(request{from: x})
	if len(b.s.audience[channelCleared]) != 0 {
		t.Error("a client that has gone is still listening")
	}
}

func TestPlumbing(t *testing.T) {
	b := newBench(t, Config{})
	b.expect(
		"PING", "PONG", "ping hello", "hello", "ECHO x", "x", "SELECT 0", "OK", "SELECT 1", "-ERR there is only database 0",
		"CLIENT ID", "1", "CLIENT GETNAME", "nil", "CLIENT SETNAME me", "OK", "CLIENT GETNAME", "me", "CLIENT SETINFO LIB-NAME x", "OK",
		"CLIENT libcurl 8.14.1", "-ERR syntax error, use CLIENT ID | GETNAME | SETNAME name | SETINFO field value",
		"COMMAND", "[]", "COMMAND DOCS seen", "[]",
		"HELLO", "<2> %[server | noshow | version | test | proto | 2 | id | 1 | mode | standalone | role | master | modules | []]",
		"HELLO 3 SETNAME you", "<3> %[server | noshow | version | test | proto | 3 | id | 1 | mode | standalone | role | master | modules | []]",
		"CLIENT GETNAME", "you", "HELLO 4", "-NOPROTO unsupported protocol version", "HELLO 3 AUTH a b", "-ERR this server has no password",
		"HELLO 2 FOO", "-ERR syntax error, use HELLO [version [AUTH user password] [SETNAME name]]",
		"MULTI", "OK", "MULTI", "-ERR MULTI calls can not be nested", "SEEN a", "QUEUED", "GET a", "QUEUED", "GET b", "QUEUED", "SEEN b:", "QUEUED",
		"EXEC", "[1 | learning | nil | -ERR invalid key 'b:': it ends with ':', is a variable empty?]",
		"MULTI", "OK", "SEEN x", "QUEUED", "SENE y", "-ERR unknown command 'SENE', the commands are SEEN MISSING GET NEXT WHY EXPECT DEL KEYS SUBSCRIBE INFO PING",
		"EXEC", "-EXECABORT Transaction discarded because of previous errors.", "GET x", "nil",
		"MULTI", "OK", "SEEN x", "QUEUED", "DISCARD", "OK", "GET x", "nil", "EXEC", "-ERR EXEC without MULTI", "DISCARD", "-ERR DISCARD without MULTI",
		"MULTI", "OK", "SUBSCRIBE missing", "-ERR SUBSCRIBE is not possible in a transaction", "EXEC", "-EXECABORT Transaction discarded because of previous errors.",
		"MULTI", "OK", "EXEC", "[]",
		"set a 1", "-ERR unknown command 'SET': noshow keeps no values, only when keys came: use SEEN key",
		"TTL a", "-ERR unknown command 'TTL': use NEXT key",
		"KEYS "+strings.Repeat("x", 1025), "-ERR the pattern is longer than 1024 bytes",
		"QUIT", "OK <bye>")
	for _, much := range []string{"SEEN" + strings.Repeat(` ""`, 60000), "KEYS"} { // about 1 MB each, and a long reply
		c := b.visitor()
		b.askAs(c, "MULTI")
		n := 1
		for ; n < 1000 && b.askAs(c, much) == "QUEUED"; n++ {
		}
		if n != 9 && n != 101 {
			t.Errorf("command %d was refused", n)
		}
	}
	info := b.askAs(b.visitor(), "INFO")
	for _, want := range []string{"\r\nloading:0\r\n", "\r\nkeys:1\r\n", "\r\nlearning:1\r\n", "\r\nwebhook:off\r\n", "\r\nlast_blind_from:never\r\n"} {
		if !strings.Contains(info, want) {
			t.Errorf("INFO has no %q:\n%s", want, info)
		}
	}
}

func TestPassword(t *testing.T) {
	b := newBench(t, Config{Password: "sesame"})
	b.expect(
		"SEEN a", "-NOAUTH Authentication required.", "FOO", "-NOAUTH Authentication required.", "HELLO 3", "-NOAUTH HELLO needs AUTH default <password> here",
		"AUTH sesame", "OK", "SEEN a", "1")
	const wrong = "-WRONGPASS invalid username-password pair or user is disabled. <bye>"
	for _, q := range []string{"AUTH x", "AUTH admin sesame", "HELLO 3 AUTH default x", `AUTH ""`} {
		c := b.visitor()
		if got := b.askAs(c, q); got != wrong {
			t.Errorf("%s: got %s", q, got)
		}
		if got := b.askAs(c, "AUTH sesame"); got != "" {
			t.Errorf("a second guess was answered: %s", got)
		}
	}
	if got := b.askAs(b.visitor(), "HELLO 3 AUTH default sesame SETNAME x"); !strings.HasPrefix(got, "<3> %[server | noshow") {
		t.Errorf("got %s", got)
	}
}

// TestTyped: after a mistake in plain text, nothing more is done for that client.
func TestTyped(t *testing.T) {
	b := newBench(t, Config{})
	c := b.visitor()
	for _, line := range []string{"SEEN good", "CLIENT libcurl 8.14.1", "SEEN bad", "QUIT"} {
		b.s.requests <- request{c, b.s.pulse.beat(), strings.Fields(line), true}
	}
	b.settle()
	if got := b.heard(c); got != "1 -ERR syntax error, use CLIENT ID | GETNAME | SETNAME name | SETINFO field value <bye>" {
		t.Errorf("got %s", got)
	}
	b.expect("KEYS", "[good]")
}

// TestSleep: the machine sleeps while something is due, or the clock is changed.
func TestSleep(t *testing.T) {
	b := newBench(t, Config{})
	for range 30 {
		b.wait(10 * time.Minute)
		b.ask("SEEN a")
	}
	b.wait(9 * time.Minute)
	b.suspend(3 * time.Hour)
	b.expect("GET a", "unknown", "MISSING", "[]", "WHY a", "[unknown: noshow was not listening from 2026-01-05T05:09:00Z to 2026-01-05T08:09:00Z, so an arrival may have been lost"+
		" | last seen 2026-01-05T05:00:00Z, 3h 9m ago; 30 arrivals in all | it comes every 10m: on time 16 times out of the last 16 | patience: 20m, two gaps]")
	b.wait(time.Hour)
	b.expect("GET a", "missing")
	b.now = b.now.Add(-10 * time.Minute)
	b.expect("SEEN a", "1", "GET a", "ok")
	if !strings.Contains(b.ask("INFO"), "\r\nclock_behind_ms:600000\r\n") {
		t.Error("INFO does not say that the clock is behind")
	}
	b.now = b.now.Add(-time.Hour)
	if err := b.s.settle(); err == nil || !strings.HasPrefix(err.Error(), "the system clock went back by 1h 10m, and noshow cannot wait for so long") {
		t.Errorf("got %v", err)
	}
}

func TestForget(t *testing.T) {
	b := newBench(t, Config{Forget: 30 * 24 * time.Hour})
	b.expect("SEEN order:1 order:2", "2", "EXPECT order:2 WITHIN 60d", "2026-03-06T00:00:00Z")
	b.wait(29 * 24 * time.Hour)
	b.expect("SEEN order:3", "1", "KEYS", "[order:1 | order:2 | order:3]")
	b.wait(2 * 24 * time.Hour)
	b.expect("KEYS", "[order:2 | order:3]")
	<-b.s.lines // about the new file
	if line := <-b.s.lines; line != "2026-02-05T00:00:00Z  forgot order:1, silent for 30d and nothing was expected of them" {
		t.Errorf("got %s", line)
	}
}

func TestLostLines(t *testing.T) {
	b := newBench(t, Config{})
	b.s.lines = make(chan string, 2)
	for i := range 5 {
		b.s.print(start, fmt.Sprint(i))
	}
	<-b.s.lines
	<-b.s.lines
	b.s.print(start, "5")
	if got := <-b.s.lines + " | " + <-b.s.lines; got != "2026-01-05T00:00:00Z  3 lines are missing here, there was no room for them | 2026-01-05T00:00:00Z  5" {
		t.Errorf("got %s", got)
	}
}

// TestRestart: what was told before is still true after.
func TestRestart(t *testing.T) {
	b := newBench(t, Config{})
	b.ask("EXPECT a WITHIN 1h")
	b.ask("EXPECT b WITHIN 3h")
	b.ask("SEEN c")
	b.wait(2 * time.Hour)
	b.expect("MISSING", "[a]")
	b.now = b.now.Add(time.Minute)
	b.restart(Config{Path: "db", clock: b.s.cfg.clock})
	b.expect("MISSING", "[a]", "GET b", "ok", "GET c", "learning", "SEEN a", "1", "MISSING", "[]")
	b.wait(time.Hour)
	b.expect("MISSING", "[b]")
}

func TestJournal(t *testing.T) {
	b := newBench(t, Config{})
	var lines []string
	b.s.journal = NewJournal(b.s.core.e, func(at int64, line string) { lines = append(lines, engine.Clock(at)[11:16]+" "+line) })
	for i := range 20 {
		b.ask(fmt.Sprintf("EXPECT job:%d WITHIN %dm", i, 60+i))
	}
	b.ask("EXPECT other WITHIN 2h")
	b.wait(30 * time.Minute)
	b.ask("EXPECT other WITHIN 45m")
	for range 200 {
		b.wait(time.Minute)
	}
	b.ask("SEEN other")
	for i := range 20 {
		b.ask(fmt.Sprintf("SEEN job:%d", i))
	}
	b.ask("EXPECT gone WITHIN 1m")
	b.wait(2 * time.Minute)
	b.ask("DEL gone")
	want := []string{
		"01:00 missing: job:0, never seen",
		"01:01 missing: 2 of the 20 keys of job:*: job:0, job:1",
		"01:03 missing: 4 of the 20 keys of job:*: job:0, job:1, job:2, job:3",
		"01:07 missing: 8 of the 20 keys of job:*: job:0, job:1, job:2 and 5 more",
		"01:15 missing: 16 of the 20 keys of job:*: job:0, job:1, job:10 and 13 more",
		"01:15 missing: other, never seen",
		"03:50 back: other, 2h 35m late",
		"03:50 back: all the 20 keys that were missing with job:0, after 2h 50m",
		"03:51 missing: gone, never seen",
		"03:52 no longer expected: gone",
	}
	if got := strings.Join(lines, "\n"); got != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nwant\n%s", got, strings.Join(want, "\n"))
	}
}
