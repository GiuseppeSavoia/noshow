package main

import (
	"bufio"
	"bytes"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/GiuseppeSavoia/noshow/internal/golden"
)

// The tests that need a real process run this one again.
func TestMain(m *testing.M) {
	if os.Getenv("NOSHOW_TEST_MAIN") != "" {
		main()
	}
	os.Exit(m.Run())
}

type process struct {
	*exec.Cmd
	addr string
	out  *bufio.Reader
}

func start(t *testing.T, db string) *process {
	t.Helper()
	cmd := exec.Command(os.Args[0], "serve", "-addr", "127.0.0.1:0", "-db", db)
	cmd.Env = append(os.Environ(), "NOSHOW_TEST_MAIN=1")
	cmd.Stderr = os.Stderr
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	p := &process{Cmd: cmd, out: bufio.NewReader(pipe)}
	first, err := p.out.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	_, rest, _ := strings.Cut(first, "listens on ")
	p.addr, _, _ = strings.Cut(rest, ",")
	return p
}

// TestKill kills the server again and again while it is working. Whatever it has said yes to must be there afterwards.
func TestKill(t *testing.T) {
	db := filepath.Join(t.TempDir(), "noshow.db")
	var mu sync.Mutex
	promised := map[string]bool{}
	rounds := 25
	if testing.Short() {
		rounds = 6
	}
	for round := range rounds {
		p := start(t, db)
		l, err := connect(p.addr)
		if err != nil {
			t.Fatal(err)
		}
		v, err := l.ask("KEYS")
		if err != nil {
			t.Fatal(err)
		}
		there := map[string]bool{}
		for _, k := range v.([]any) {
			there[k.(string)] = true
		}
		for k := range promised {
			if !there[k] {
				t.Fatalf("round %d: %s was promised, and it is gone", round, k)
			}
		}
		var wg sync.WaitGroup
		for i := range 5 {
			wg.Go(func() {
				l, err := connect(p.addr)
				if err != nil {
					return
				}
				defer l.conn.Close()
				for n := 0; ; n++ {
					k := fmt.Sprintf("%d:%d:%d", round, i, n)
					if _, err := l.ask("SEEN", k); err != nil {
						return
					}
					mu.Lock()
					promised[k] = true
					mu.Unlock()
				}
			})
		}
		time.Sleep(time.Duration(5+rand.IntN(120)) * time.Millisecond)
		if round%4 == 3 {
			p.Process.Signal(syscall.SIGTERM)
			if err := p.Wait(); err != nil {
				t.Errorf("after SIGTERM: %v", err)
			}
		} else {
			p.Process.Kill()
			p.Wait()
		}
		wg.Wait()
	}
	t.Logf("%d kills, %d arrivals promised, all there", rounds, len(promised))
}

func ask(t *testing.T, input string, args ...string) (code int, out, errs string) {
	t.Helper()
	var o, e bytes.Buffer
	code = run(args, strings.NewReader(input), &o, &e)
	return code, o.String(), e.String()
}

func TestCommandLine(t *testing.T) {
	p := start(t, filepath.Join(t.TempDir(), "noshow.db"))
	t.Setenv("NOSHOW_ADDR", p.addr)
	var history strings.Builder
	history.WriteString("time,key\n")
	now := time.Now().UTC().Truncate(time.Second)
	for i := range 30 {
		fmt.Fprintf(&history, "%s,backup:nightly\n", now.Add(time.Duration(i-29)*24*time.Hour-time.Minute).Format(time.RFC3339))
	}
	due := now.Add(24*time.Hour - time.Minute).Format(time.RFC3339)
	for _, x := range []struct {
		line      string
		code      int
		out, errs string
	}{
		{"seen a b", 0, "", ""},
		{"load", 0, "30 arrivals of 1 key, 30 of them new\n", ""},
		{"load", 0, "30 arrivals of 1 key, 0 of them new\n", ""},
		{"keys", 0, "a\nb\nbackup:nightly\n", ""},
		{"get backup:nightly", 0, "ok\n", ""},
		{"get nobody", 0, "(nil)\n", ""},
		{"missing", 0, "", ""},
		{"next", 0, due + "  backup:nightly\n", ""},
		{"del a b", 0, "2\n", ""},
		{"why", 0, "1 key: 1 ok\n", ""},
		{"why a", 1, "", "noshow: no such key 'a'\n"},
		{"sene a", 1, "", "noshow: unknown command 'SENE', the commands are SEEN MISSING GET NEXT WHY EXPECT DEL KEYS SUBSCRIBE INFO PING\n"},
		{"load /does/not/exist", 2, "", "noshow: open /does/not/exist: no such file or directory\n"},
		{"load a b", 2, "", "noshow: one file at a time, please\n"},
		{"version", 0, "noshow " + version + "\n", ""},
		{"help", 0, help, ""},
	} {
		code, out, errs := ask(t, history.String(), strings.Fields(x.line)...)
		if code != x.code || out != x.out || errs != x.errs {
			t.Errorf("noshow %s\n got %d %q %q\nwant %d %q %q", x.line, code, out, errs, x.code, x.out, x.errs)
		}
	}
	messages := exec.Command(os.Args[0], "subscribe", "missing", "cleared")
	messages.Env = append(os.Environ(), "NOSHOW_TEST_MAIN=1")
	pipe, _ := messages.StdoutPipe()
	if err := messages.Start(); err != nil {
		t.Fatal(err)
	}
	defer messages.Process.Kill()
	time.Sleep(300 * time.Millisecond)
	ask(t, "", "expect", "job", "within", "100ms")
	time.Sleep(300 * time.Millisecond)
	ask(t, "", "seen", "job")
	r := bufio.NewReader(pipe)
	for _, want := range []string{"missing  job\n", "cleared  job\n"} {
		if got, err := r.ReadString('\n'); got != want {
			t.Errorf("got %q %v, want %q", got, err, want)
		}
	}
	t.Setenv("NOSHOW_ADDR", "127.0.0.1:1")
	if code, _, errs := ask(t, "", "missing"); code != 2 || errs != "noshow: nobody answers at 127.0.0.1:1, start it with: noshow serve\n" {
		t.Errorf("got %d %q", code, errs)
	}
	if code, _, errs := ask(t, ""); code != 2 || errs != help {
		t.Errorf("without arguments: %d %q", code, errs)
	}
}

// TestHangUp: closing the terminal ends the server in good order, unless it was started with nohup.
func TestHangUp(t *testing.T) {
	p := start(t, filepath.Join(t.TempDir(), "noshow.db"))
	p.Process.Signal(syscall.SIGHUP)
	if err := p.Wait(); err != nil {
		t.Errorf("after SIGHUP: %v", err)
	}
	signal.Ignore(syscall.SIGHUP) // the child inherits this, as with nohup
	defer signal.Reset(syscall.SIGHUP)
	p = start(t, filepath.Join(t.TempDir(), "noshow.db"))
	p.Process.Signal(syscall.SIGHUP)
	time.Sleep(300 * time.Millisecond)
	if l, err := connect(p.addr); err != nil {
		t.Error("it does not survive the end of the terminal")
	} else {
		l.conn.Close()
	}
}

func TestSecretsAreNotPrinted(t *testing.T) {
	t.Setenv("NOSHOW_WEBHOOK", "https://hooks.example.com/SECRET")
	t.Setenv("NOSHOW_PASSWORD", "SECRET")
	for _, line := range []string{"serve -h", "serve -prot 7000", "serve x", "serve -addr nowhere", "help"} {
		if _, out, errs := ask(t, "", strings.Fields(line)...); strings.Contains(out+errs, "SECRET") {
			t.Errorf("noshow %s prints a secret", line)
		}
	}
}

func TestPasswordOnTheCommandLine(t *testing.T) {
	t.Setenv("NOSHOW_PASSWORD", "0123456789abcdef")
	p := start(t, filepath.Join(t.TempDir(), "noshow.db"))
	t.Setenv("NOSHOW_ADDR", p.addr)
	if code, out, errs := ask(t, "", "ping"); code != 0 || out != "PONG\n" {
		t.Errorf("got %d %q %q", code, out, errs)
	}
	t.Setenv("NOSHOW_PASSWORD", "wrong")
	if code, _, errs := ask(t, "", "ping"); code != 1 || errs != "noshow: WRONGPASS invalid username-password pair or user is disabled.\n" {
		t.Errorf("got %d %q", code, errs)
	}
	t.Setenv("NOSHOW_PASSWORD", "")
	if code, _, errs := ask(t, "", "ping"); code != 1 || errs != "noshow: NOAUTH Authentication required.\n" {
		t.Errorf("got %d %q", code, errs)
	}
}

func TestHistory(t *testing.T) {
	for _, x := range []struct{ in, errs string }{
		{"", `there are no arrivals there: every line must be "time,key", such as 2026-12-24T02:04:11Z,backup:nightly`},
		{"time,key\n", `there are no arrivals there: every line must be "time,key", such as 2026-12-24T02:04:11Z,backup:nightly`},
		{"nonsense\n", `line 1: "time,key" was expected, not "nonsense"`},
		{"time,key\n2026-01-01,a\n\nyesterday,b\n", "line 4: invalid time 'yesterday' (try 2026-12-24T18:00:00Z, 2026-12-24 or unix seconds)"},
		{"2026-01-01,the backup\n", "line 1: invalid key 'the backup': keys have no spaces"},
	} {
		if code, _, errs := ask(t, x.in, "replay"); code != 2 || errs != "noshow: "+x.errs+"\n" {
			t.Errorf("%q: got %d %q", x.in, code, errs)
		}
	}
	if code, _, errs := ask(t, "2026-01-01,a\n2026-01-02 00:00:00 a\n", "load"); code != 2 || !strings.HasPrefix(errs, "noshow: every time in the file is midnight") {
		t.Errorf("got %d %q", code, errs)
	}
	var in strings.Builder
	for d := range 60 {
		t := time.Date(2026, 1, 1, 2, d%7, 0, 0, time.UTC).AddDate(0, 0, d)
		if d < 30 || d > 32 {
			fmt.Fprintf(&in, "%d;\"db:one\"\n", t.Unix())
		}
		fmt.Fprintf(&in, "%s db:two\n", t.Format(time.DateTime))
	}
	_, out, errs := ask(t, in.String(), "replay")
	const want = `2026-01-31T04:26:06Z  missing: db:one, last seen 2026-01-30T02:01:00Z, it comes every 1d
2026-02-03T02:05:00Z  back: db:one, 3d late

117 arrivals of 2 keys from 2026-01-01T02:00:00Z to 2026-03-01T02:03:00Z: 1 absence, 0 not over
if nothing has come since then, 2 keys are missing now: db:one, db:two
`
	if out != want || errs != "" {
		t.Errorf("got\n%s%s\nwant\n%s", out, errs, want)
	}
}

func TestReadme(t *testing.T) {
	golden.Check(t, "README.md", "replay", func(command string) string {
		_, out, errs := ask(t, "", strings.Fields(command)...)
		return out + errs
	})
}
