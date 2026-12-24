// noshow is a database for missing arrivals: tell it who came, and ask it who should be here and isn't.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/GiuseppeSavoia/noshow/internal/server"
	"github.com/GiuseppeSavoia/noshow/internal/when"
)

const (
	version     = "0.1.0"
	defaultAddr = "127.0.0.1:6674" // NOSH on the keypad of a phone
)

const help = `noshow is a database for missing arrivals: who should be here and isn't?

  noshow serve [-addr ` + defaultAddr + `] [-db noshow.db] [-webhook URL] [-forget 400d]
  noshow COMMAND [ARGUMENT ...]    send a command to the server
  noshow replay [FILE]             who would have been missing, and when, in lines of "time,key"
  noshow load [FILE]               send those lines to the server

Commands:
  SEEN key [key ...] [AT time]     these have arrived
  MISSING [pattern]                who should be here and isn't, the latest first
  GET key                          ok, late, missing, unknown or learning
  WHY [key | pattern]              the same with reasons, for people
  NEXT key | NEXT [COUNT n]        when somebody is due
  EXPECT key WITHIN duration       it must come once: missing if it doesn't
  EXPECT key BY time
  EXPECT key EVERY duration [GRACE duration]
                                   a limit set by hand, instead of what was learned
  EXPECT key AUTO                  back to what was learned
  DEL key [key ...]                forget them
  KEYS [pattern]                   everybody
  SUBSCRIBE missing cleared        be told when it happens
  INFO                             about the server

Times look like 2026-12-24T18:00:00Z, durations like 90s, 1h30m or 5d. Any Redis client works too.

Environment: NOSHOW_ADDR, NOSHOW_PASSWORD (server and client), NOSHOW_WEBHOOK (server).
`

func main() { os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr)) }

// Exit codes: the server said no; there was no answer at all, or nothing to answer.
const (
	refused  = 1
	hopeless = 2
)

func run(args []string, in io.Reader, out, errs io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(errs, help)
		return hopeless
	}
	var err error
	switch strings.ToLower(args[0]) {
	case "help", "-h", "-help", "--help":
		fmt.Fprint(out, help)
	case "version", "-version", "--version":
		fmt.Fprintln(out, "noshow", version)
	case "serve":
		err = serve(args[1:], out, errs)
	case "replay":
		err = history(args[1:], in, func(list []arrival) error { return replay(list, out) })
	case "load":
		err = history(args[1:], in, func(list []arrival) error { return load(address(), list, out) })
	default:
		err = send(address(), args, out)
	}
	if errors.Is(err, flag.ErrHelp) {
		return hopeless
	}
	if err != nil {
		fmt.Fprintln(errs, "noshow:", err)
		if no := (refusal{}); errors.As(err, &no) {
			return refused
		}
		return hopeless
	}
	return 0
}

func address() string {
	if a := os.Getenv("NOSHOW_ADDR"); a != "" {
		return a
	}
	return defaultAddr
}

func serve(args []string, out, errs io.Writer) error {
	cfg := server.Config{Password: os.Getenv("NOSHOW_PASSWORD"), Version: version, Print: func(line string) { fmt.Fprintln(out, line) }}
	f := flag.NewFlagSet("noshow serve", flag.ContinueOnError)
	f.SetOutput(errs)
	f.StringVar(&cfg.Addr, "addr", address(), "where to listen")
	f.StringVar(&cfg.Path, "db", "noshow.db", "the file that remembers everything")
	f.StringVar(&cfg.Webhook, "webhook", "", "a `URL` that is told who is missing, with a POST in JSON (or NOSHOW_WEBHOOK)")
	f.Func("forget", "delete keys that have been silent for this `long`, if nothing is expected of them (default 400d)", func(s string) (err error) {
		cfg.Forget, err = when.ParseDuration(s)
		return err
	})
	f.IntVar(&cfg.MaxKeys, "max-keys", 1_000_000, "refuse new keys beyond this `number`")
	if err := f.Parse(args); err != nil {
		return flag.ErrHelp
	}
	if cfg.Webhook == "" { // not as the default of the flag, or the help would print it, and it may contain a secret
		cfg.Webhook = os.Getenv("NOSHOW_WEBHOOK")
	}
	if f.NArg() > 0 {
		return fmt.Errorf("serve does not know what to do with '%s'", f.Arg(0))
	}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
	if !signal.Ignored(syscall.SIGHUP) { // nohup
		signal.Notify(signals, syscall.SIGHUP)
	}
	s, err := server.Start(cfg)
	if err != nil {
		return err
	}
	go func() {
		<-signals
		signal.Stop(signals) // the second time, do not wait
		s.Stop()
	}()
	return s.Wait()
}
