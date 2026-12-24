package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/GiuseppeSavoia/noshow/internal/engine"
	"github.com/GiuseppeSavoia/noshow/internal/glob"
	"github.com/GiuseppeSavoia/noshow/internal/resp"
	"github.com/GiuseppeSavoia/noshow/internal/when"
)

// A command returns its reply. most < 0 means any number of arguments.
type command struct {
	usage       string
	least, most int
	run         func(s *Server, c *client, at int64, args []string) any
	plumbing    bool // for client libraries: people do not need to know
}

// Three things that a command may return instead of a reply.
type (
	many     []any    // more than one reply
	protocol struct { // the reply, and those that follow, speak this version of the protocol
		version int
		reply   any
	}
	goodbye struct{ reply any } // the last reply
)

const (
	ahead      = time.Minute // clocks of other machines may be ahead of ours by this much
	fewDates   = 10          // rows of NEXT, if nobody says how many
	fewLines   = 20          // incidents that WHY explains
	maxQueued  = 100_000     // commands in a transaction
	maxHeavy   = 100         // and those among them that are heavy
	maxPattern = 1024        // bytes; keys have 255
	minGrace   = time.Second
	latestTime = 100 * 366 * when.Day // for a deadline; more is a typing mistake
)

const (
	channelMissing = "missing"
	channelCleared = "cleared"
)

var commands map[string]command

func init() {
	commands = map[string]command{
		"SEEN":      {"SEEN key [key ...] [AT time]", 1, -1, (*Server).seen, false},
		"MISSING":   {"MISSING [pattern]", 0, 1, (*Server).missing, false},
		"GET":       {"GET key", 1, 1, (*Server).get, false},
		"NEXT":      {"NEXT key | NEXT [COUNT n]", 0, 2, (*Server).next, false},
		"WHY":       {"WHY [key | pattern]", 0, 1, (*Server).why, false},
		"EXPECT":    {"EXPECT key WITHIN duration | BY time | EVERY duration [GRACE duration] | AUTO", 2, 5, (*Server).expect, false},
		"DEL":       {"DEL key [key ...]", 1, -1, (*Server).del, false},
		"KEYS":      {"KEYS [pattern]", 0, 1, (*Server).keys, false},
		"SUBSCRIBE": {"SUBSCRIBE missing cleared", 1, -1, (*Server).subscribe, false},
		"INFO":      {"INFO", 0, -1, (*Server).info, false},
		"PING":      {"PING [message]", 0, 1, (*Server).ping, false},

		"UNSUBSCRIBE": {"UNSUBSCRIBE [channel ...]", 0, -1, (*Server).unsubscribe, true},
		"AUTH":        {"AUTH password", 1, 2, (*Server).auth, true},
		"HELLO":       {"HELLO [version [AUTH user password] [SETNAME name]]", 0, 6, (*Server).hello, true},
		"CLIENT":      {"CLIENT ID | GETNAME | SETNAME name | SETINFO field value", 1, 3, (*Server).client, true},
		"SELECT":      {"SELECT 0", 1, 1, (*Server).selectDB, true},
		"COMMAND":     {"COMMAND", 0, -1, (*Server).command, true},
		"ECHO":        {"ECHO message", 1, 1, func(_ *Server, _ *client, _ int64, a []string) any { return a[0] }, true},
		"MULTI":       {"MULTI", 0, 0, (*Server).multi, true},
		"EXEC":        {"EXEC", 0, 0, (*Server).exec, true},
		"DISCARD":     {"DISCARD", 0, 0, (*Server).discard, true},
		"QUIT":        {"QUIT", 0, 0, func(*Server, *client, int64, []string) any { return goodbye{resp.Status("OK")} }, true},
	}
}

// People come with habits from Redis. An error that shows the way is better than one that does not.
var instead = map[string]string{
	"SET SETEX SETNX MSET INCR HSET LPUSH RPUSH SADD ZADD XADD": "noshow keeps no values, only when keys came: use SEEN key",
	"EXPIRE PEXPIRE EXPIREAT":                                   "nothing expires here: use EXPECT key WITHIN 5d",
	"TTL PTTL EXPIRETIME":                                       "use NEXT key",
	"EXISTS TYPE":                                               "use GET key",
	"MGET SCAN DBSIZE":                                          "use KEYS [pattern] or INFO",
	"WATCH MONITOR PSUBSCRIBE SSUBSCRIBE":                       "use SUBSCRIBE missing cleared",
	"PUBLISH":                                                   "only noshow itself publishes",
	"SAVE BGSAVE BGREWRITEAOF":                                  "there is no need: when you get a reply, it is on disk",
	"FLUSHALL FLUSHDB":                                          "stop noshow and delete its file, if you really want to",
	"CONFIG SHUTDOWN SLAVEOF REPLICAOF EVAL":                    "noshow is configured when it starts, see: noshow help",
}

func fail(format string, a ...any) resp.Error { return resp.Error("ERR " + fmt.Sprintf(format, a...)) }

// execute runs a command that was received at the given moment.
func (s *Server) execute(c *client, at int64, args []string) any {
	name := strings.ToUpper(args[0])
	cmd, known := commands[name]
	args = args[1:]
	switch {
	case !c.trusted.Load() && name != "AUTH" && name != "HELLO" && name != "QUIT":
		return resp.Error("NOAUTH Authentication required.")
	case !known:
		c.spoiled = true
		return unknown(name)
	case len(args) < cmd.least || cmd.most >= 0 && len(args) > cmd.most:
		c.spoiled = true
		return fail("wrong number of arguments for '%s', use %s", strings.ToLower(name), cmd.usage)
	case (name == "MISSING" || name == "WHY" || name == "KEYS") && len(args) > 0 && len(args[0]) > maxPattern:
		c.spoiled = true
		return fail("the pattern is longer than %d bytes", maxPattern)
	case len(c.channels) > 0 && !c.resp3 && name != "SUBSCRIBE" && name != "UNSUBSCRIBE" && name != "PING" && name != "QUIT":
		return fail("only SUBSCRIBE, UNSUBSCRIBE, PING and QUIT are possible while waiting for messages")
	case c.inMulti && name != "EXEC" && name != "DISCARD" && name != "MULTI" && name != "QUIT":
		if name == "SUBSCRIBE" || name == "UNSUBSCRIBE" || name == "HELLO" || name == "AUTH" {
			c.spoiled = true
			return fail("%s is not possible in a transaction", name)
		}
		queued := append([]string{name}, args...)
		c.queuedSize += size(queued)
		if heavy(queued) {
			c.queuedHeavy++
		}
		if len(c.queued) == maxQueued || c.queuedSize > resp.MaxCommand || c.queuedHeavy > maxHeavy {
			c.spoiled = true
			return fail("the transaction is too long")
		}
		c.queued = append(c.queued, queued)
		return resp.Status("QUEUED")
	}
	s.core.advance(at)
	return cmd.run(s, c, at, args)
}

// heavy reports whether the reply can be as long as the list of all keys.
func heavy(args []string) bool {
	switch strings.ToUpper(args[0]) {
	case "KEYS", "MISSING", "INFO", "EXEC":
		return true
	case "NEXT":
		return len(args) != 2
	case "WHY":
		return len(args) != 2 || !glob.Literal(args[1])
	}
	return false
}

func unknown(name string) resp.Error {
	for names, hint := range instead {
		if slices.Contains(strings.Fields(names), name) {
			return fail("unknown command '%s': %s", name, hint)
		}
	}
	return fail("unknown command '%s', the commands are SEEN MISSING GET NEXT WHY EXPECT DEL KEYS SUBSCRIBE INFO PING", engine.Clip(name))
}

func syntax(name string) resp.Error { return fail("syntax error, use %s", commands[name].usage) }

// matching turns a pattern into a function. Without one, everything matches.
func matching(args []string) func(string) bool {
	if len(args) == 0 {
		return func(string) bool { return true }
	}
	return func(name string) bool { return glob.Match(args[0], name) }
}

// ---- what noshow is for ----

func (s *Server) seen(_ *client, at int64, args []string) any {
	keys, now := args, s.core.e.Now()
	if i := slices.IndexFunc(args, func(a string) bool { return strings.EqualFold(a, "AT") }); i >= 0 {
		if i == 0 || i != len(args)-2 {
			return fail("syntax error, AT is followed by one time such as 2026-12-24T02:04:11Z, use %s", commands["SEEN"].usage)
		}
		t, err := when.ParseTime(args[i+1], time.UTC)
		if err != nil {
			return fail("%v", err)
		}
		at, keys = t.UnixMilli(), args[:i]
		if at > now+ahead.Milliseconds() {
			return fail("%s is in the future, the clock of the server says %s", engine.Clock(at), engine.Clock(now))
		}
	}
	created := 0
	for _, k := range keys {
		if err := engine.CheckKey(k); err != nil {
			return fail("%v", err)
		}
		if _, known := s.core.e.Status(k); !known {
			created++
		}
	}
	if err := s.room(created); err != nil {
		return *err
	}
	return s.core.do(recSeen, now, []int64{min(at, now)}, keys...)
}

// room refuses new keys when there are too many: usually, because somebody has put an id or a date into their names.
func (s *Server) room(created int) *resp.Error {
	if n := s.core.e.Len(); created > 0 && n+created > s.cfg.MaxKeys {
		err := fail("there are %d keys already: noshow is for things that come back, is there an id or a date in their names?", n)
		return &err
	}
	return nil
}

func (s *Server) missing(_ *client, _ int64, args []string) any {
	return s.core.e.Missing(matching(args))
}

func (s *Server) get(_ *client, _ int64, args []string) any {
	if status, known := s.core.e.Status(args[0]); known {
		return string(status)
	}
	return nil
}

func (s *Server) next(_ *client, _ int64, args []string) any {
	n := fewDates
	switch {
	case len(args) == 1:
		if at, _ := s.core.e.Expected(args[0]); at != 0 {
			return engine.Clock(at)
		}
		return nil
	case len(args) == 2:
		var err error
		if n, err = strconv.Atoi(args[1]); err != nil || n < 0 || !strings.EqualFold(args[0], "COUNT") {
			return syntax("NEXT")
		}
	}
	list := []any{}
	for _, d := range s.core.e.Timetable(n) {
		list = append(list, []any{engine.Clock(d.At), d.Key})
	}
	return list
}

func (s *Server) why(_ *client, _ int64, args []string) any {
	e := s.core.e
	if len(args) == 1 {
		if lines := e.Why(args[0]); lines != nil {
			return lines
		}
		if glob.Literal(args[0]) {
			return fail("no such key '%s'", engine.Clip(args[0]))
		}
	}
	match := matching(args)
	lines, more := []string{}, 0
	for _, i := range e.Incidents() {
		switch {
		case !slices.ContainsFunc(i.Missing, match):
		case len(lines) == fewLines:
			more++
		default:
			lines = append(lines, "missing since "+engine.Clock(i.Since)+": "+e.Describe(i))
		}
	}
	if more > 0 {
		lines = append(lines, fmt.Sprintf("and %d more like these, see MISSING", more))
	}
	return append(lines, e.Summary(match))
}

func (s *Server) expect(_ *client, _ int64, args []string) any {
	e, now, key, what := s.core.e, s.core.e.Now(), args[0], strings.ToUpper(args[1])
	if err := engine.CheckKey(key); err != nil {
		return fail("%v", err)
	}
	_, known := e.Status(key)
	if what == "AUTO" && len(args) == 2 {
		if !known {
			return fail("no such key '%s'", key)
		}
		s.core.do(recAuto, now, nil, key)
	} else {
		if len(args) != 3 && !(what == "EVERY" && len(args) == 5 && strings.EqualFold(args[3], "GRACE")) {
			return syntax("EXPECT")
		}
		if !known {
			if err := s.room(1); err != nil {
				return *err
			}
		}
		switch what {
		case "BY":
			by, err := when.ParseTime(args[2], time.UTC)
			if err != nil {
				return fail("%v", err)
			}
			if by.UnixMilli() <= now {
				return fail("%s is already past, the clock of the server says %s", engine.Clock(by.UnixMilli()), engine.Clock(now))
			}
			if by.UnixMilli() > now+latestTime.Milliseconds() {
				return fail("%s is too far away", engine.Clock(by.UnixMilli()))
			}
			s.core.do(recBy, now, []int64{by.UnixMilli()}, key)
		case "WITHIN", "EVERY":
			d, err := when.ParseDuration(args[2])
			if err != nil {
				return fail("%v", err)
			}
			if what == "WITHIN" {
				s.core.do(recBy, now, []int64{now + d.Milliseconds()}, key)
				break
			}
			grace := max(minGrace, d/20)
			if len(args) == 5 {
				if grace, err = when.ParseDuration(args[4]); err != nil {
					return fail("%v", err)
				}
			}
			s.core.do(recEvery, now, []int64{d.Milliseconds(), grace.Milliseconds()}, key)
		default:
			return syntax("EXPECT")
		}
	}
	if limit := e.Limit(key); limit != 0 {
		return engine.Clock(limit)
	}
	return nil
}

func (s *Server) del(_ *client, _ int64, args []string) any {
	known := slices.DeleteFunc(slices.Clone(args), func(k string) bool { _, known := s.core.e.Status(k); return !known })
	if len(known) == 0 {
		return 0
	}
	return s.core.do(recDelete, s.core.e.Now(), nil, known...)
}

func (s *Server) keys(_ *client, _ int64, args []string) any { return s.core.e.Keys(matching(args)) }

// ---- messages ----

func (s *Server) subscribe(c *client, _ int64, args []string) any {
	var replies many
	for _, ch := range args {
		if ch != channelMissing && ch != channelCleared {
			return fail("no such channel '%s', there are missing and cleared", engine.Clip(ch))
		}
	}
	for _, ch := range args {
		if !slices.Contains(c.channels, ch) {
			c.channels = append(c.channels, ch)
			s.audience[ch][c] = true
		}
		replies = append(replies, resp.Push{"subscribe", ch, len(c.channels)})
	}
	return replies
}

func (s *Server) unsubscribe(c *client, _ int64, args []string) any {
	if len(args) == 0 {
		args = slices.Clone(c.channels)
	}
	if len(args) == 0 {
		return resp.Push{"unsubscribe", nil, 0}
	}
	var replies many
	for _, ch := range args {
		c.channels = slices.DeleteFunc(c.channels, func(x string) bool { return x == ch })
		delete(s.audience[ch], c)
		replies = append(replies, resp.Push{"unsubscribe", ch, len(c.channels)})
	}
	return replies
}

func (s *Server) ping(c *client, _ int64, args []string) any {
	if len(c.channels) > 0 && !c.resp3 {
		return []any{"pong", strings.Join(args, "")}
	}
	if len(args) == 1 {
		return args[0]
	}
	return resp.Status("PONG")
}

// ---- what client libraries need ----

func (s *Server) auth(c *client, _ int64, args []string) any {
	if len(args) == 1 {
		args = []string{"default", args[0]}
	}
	return s.login(c, args[0], args[1], resp.Status("OK"))
}

// login gives way to the reply if the password is right, and hangs up otherwise: whoever guesses has to connect again each time.
func (s *Server) login(c *client, user, password string, reply any) any {
	if s.cfg.Password == "" {
		return fail("this server has no password")
	}
	want, got := sha256.Sum256([]byte(s.cfg.Password)), sha256.Sum256([]byte(password))
	if subtle.ConstantTimeCompare(want[:], got[:]) != 1 || user != "default" {
		return goodbye{resp.Error("WRONGPASS invalid username-password pair or user is disabled.")}
	}
	c.trusted.Store(true)
	return reply
}

func (s *Server) hello(c *client, _ int64, args []string) any {
	version, name := 2, c.name
	if c.resp3 {
		version = 3
	}
	if len(args) > 0 {
		n, err := strconv.Atoi(args[0])
		if err != nil || n != 2 && n != 3 {
			return resp.Error("NOPROTO unsupported protocol version")
		}
		version, args = n, args[1:]
	}
	for len(args) > 0 {
		switch {
		case strings.EqualFold(args[0], "AUTH") && len(args) >= 3:
			if reply := s.login(c, args[1], args[2], nil); reply != nil {
				return reply
			}
			args = args[3:]
		case strings.EqualFold(args[0], "SETNAME") && len(args) >= 2:
			name, args = args[1], args[2:]
		default:
			return syntax("HELLO")
		}
	}
	if !c.trusted.Load() {
		return resp.Error("NOAUTH HELLO needs AUTH default <password> here")
	}
	c.name, c.resp3 = name, version == 3
	return protocol{version, resp.Map{"server", "noshow", "version", s.cfg.Version, "proto", version, "id", c.id,
		"mode", "standalone", "role", "master", "modules", []any{}}}
}

// client accepts only what libraries say about themselves. Saying yes to everything would open the door to dict://, which begins with CLIENT.
func (s *Server) client(c *client, _ int64, args []string) any {
	switch what := strings.ToUpper(args[0]); {
	case what == "ID" && len(args) == 1:
		return c.id
	case what == "GETNAME" && len(args) == 1:
		if c.name == "" {
			return nil
		}
		return c.name
	case what == "SETNAME" && len(args) == 2:
		c.name = args[1]
		return resp.Status("OK")
	case what == "SETINFO" && len(args) == 3 && (strings.EqualFold(args[1], "LIB-NAME") || strings.EqualFold(args[1], "LIB-VER")):
		return resp.Status("OK")
	}
	return syntax("CLIENT")
}

func (s *Server) selectDB(_ *client, _ int64, args []string) any {
	if args[0] != "0" {
		return fail("there is only database 0")
	}
	return resp.Status("OK")
}

// command answers the questions that redis-cli asks when it starts. It copes with an empty answer.
func (s *Server) command(_ *client, _ int64, args []string) any {
	if len(args) == 1 && strings.EqualFold(args[0], "COUNT") {
		return len(commands)
	}
	return []any{}
}

func (s *Server) multi(c *client, _ int64, _ []string) any {
	if c.inMulti {
		return fail("MULTI calls can not be nested")
	}
	c.inMulti, c.spoiled = true, false
	return resp.Status("OK")
}

func (s *Server) discard(c *client, _ int64, _ []string) any {
	if !c.inMulti {
		return fail("DISCARD without MULTI")
	}
	c.inMulti, c.spoiled, c.queued, c.queuedSize, c.queuedHeavy = false, false, nil, 0, 0
	return resp.Status("OK")
}

func (s *Server) exec(c *client, at int64, _ []string) any {
	if !c.inMulti {
		return fail("EXEC without MULTI")
	}
	queued, spoiled := c.queued, c.spoiled
	s.discard(c, at, nil)
	if spoiled {
		return resp.Error("EXECABORT Transaction discarded because of previous errors.")
	}
	replies := make([]any, 0, len(queued))
	for _, args := range queued {
		replies = append(replies, commands[args[0]].run(s, c, at, args[1:]))
	}
	return replies
}

// ---- INFO ----

func (s *Server) info(_ *client, _ int64, _ []string) any {
	e, now := s.core.e, s.core.e.Now()
	n, by := e.Count(func(string) bool { return true })
	var b strings.Builder
	section := func(name string) {
		if b.Len() > 0 {
			b.WriteString("\r\n")
		}
		b.WriteString("# " + name + "\r\n")
	}
	line := func(name string, v any) { fmt.Fprintf(&b, "%s:%v\r\n", name, v) }
	section("Server")
	line("noshow_version", s.cfg.Version)
	line("loading", 0) // ioredis waits for this
	line("time", engine.Clock(now))
	line("uptime_in_seconds", (now-s.started)/1000)
	line("connected_clients", s.connected())
	line("rejected_clients", s.rejected.Load())
	section("Keys")
	line("keys", n)
	for _, status := range engine.Statuses {
		line(string(status), by[status])
	}
	line("arrivals", e.Arrivals())
	section("File")
	line("file", s.core.path)
	line("snapshot_bytes", s.core.s.Snapshot())
	line("log_bytes", s.core.s.Log())
	section("Listening")
	from, to := e.LastBlind()
	line("last_blind_from", orNever(from))
	line("last_blind_to", orNever(to))
	line("clock_behind_ms", s.pulse.behind.Load())
	section("Webhook")
	line("webhook", map[bool]string{true: "on", false: "off"}[s.hook != nil])
	if s.hook != nil {
		line("webhook_pending", s.hook.news(s.core).size())
		line("webhook_last_success", orNever(s.hook.succeeded))
		line("webhook_last_error", s.hook.failure)
	}
	return b.String()
}

func orNever(at int64) string {
	if at == 0 {
		return "never"
	}
	return engine.Clock(at)
}
