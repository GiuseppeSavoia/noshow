package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/GiuseppeSavoia/noshow/internal/engine"
)

// webhook tells another program who is missing. It does not send a stream of events but the difference between what the other side knows and
// what is true, so that nothing has to be stored and nothing piles up: if the other side is down for an hour, one request brings it up to
// date. An absence that is over before the request leaves is never mentioned.
type webhook struct {
	address  string
	wake     chan struct{}
	last     chan []byte // what is still to be told when the server stops
	finished chan struct{}
	gather   time.Duration // to wait before the first request: those who go missing together do so within moments
	pause    time.Duration // between two requests
	client   http.Client

	// This belongs to Server.run.
	told      map[string]bool // the keys that the other side believes to be missing
	again     bool            // nobody knows whether it was told before the restart: tell it everything
	succeeded int64
	failure   string
	attempts  atomic.Int64
}

const (
	gather    = 2 * time.Second
	pause     = time.Minute
	namesTold = 1000 // names in a request, at most; the numbers are always right
)

type message struct {
	Text         string   `json:"text"`
	Missing      []string `json:"missing"`
	Cleared      []string `json:"cleared"`
	MissingCount int      `json:"missing_count"`
	ClearedCount int      `json:"cleared_count"`
}

func newWebhook(address string, e *engine.Engine, gather, pause time.Duration) *webhook {
	h := &webhook{address: address, wake: make(chan struct{}, 1), last: make(chan []byte, 1), finished: make(chan struct{}), gather: gather, pause: pause, told: map[string]bool{}}
	h.client = http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, k := range e.Missing(func(string) bool { return true }) {
		h.told[k] = true
	}
	if h.again = len(h.told) > 0; h.again {
		h.nudge()
	}
	return h
}

// nudge says that there may be something to tell.
func (h *webhook) nudge() {
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

// difference returns what the other side does not know. All the missing keys are in now.
func (h *webhook) difference(e *engine.Engine) (missing, cleared []string, now map[string]bool) {
	now = map[string]bool{}
	for _, k := range e.Missing(func(string) bool { return true }) {
		now[k] = true
		if h.again || !h.told[k] {
			missing = append(missing, k)
		}
	}
	for k := range h.told {
		if !now[k] {
			cleared = append(cleared, k)
		}
	}
	slices.Sort(cleared)
	return missing, cleared, now
}

func (h *webhook) pending(e *engine.Engine) int {
	missing, cleared, _ := h.difference(e)
	return len(missing) + len(cleared)
}

// compose writes the request; body is nil if there is nothing to tell. told must be called when it has been delivered.
func (h *webhook) compose(e *engine.Engine) (body []byte, told func()) {
	missing, cleared, now := h.difference(e)
	if len(missing)+len(cleared) == 0 {
		return nil, nil
	}
	var lines []string
	done := map[int64]bool{}
	for _, k := range missing {
		i, ok := e.IncidentOf(k)
		if !ok || done[i.ID] {
			continue
		}
		done[i.ID] = true
		if len(lines) == fewLines {
			lines = append(lines, "and more")
			break
		}
		lines = append(lines, fmt.Sprintf("missing since %s: %s", engine.Clock(i.Since), e.Describe(i)))
	}
	if len(cleared) > 0 {
		lines = append(lines, "no longer missing: "+engine.Some(cleared))
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.Encode(message{strings.Join(lines, "\n"), first(missing), first(cleared), len(missing), len(cleared)})
	return b.Bytes(), func() { h.told, h.again = now, false }
}

func first(names []string) []string {
	return append([]string{}, names[:min(len(names), namesTold)]...)
}

// run delivers, until ctx ends. call runs a function where the engine can be used.
func (h *webhook) run(ctx context.Context, call func(func()) bool, e *engine.Engine, clock func() int64) {
	defer close(h.finished)
	defer func() {
		select {
		case body := <-h.last:
			if body != nil {
				limit, cancel := context.WithTimeout(context.Background(), lastWords)
				defer cancel()
				h.post(limit, body)
			}
		case <-time.After(lastWords): // the server has failed
		}
	}()
	wait := func(d time.Duration) bool {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-t.C:
			return true
		case <-ctx.Done():
			return false
		}
	}
	for {
		select {
		case <-h.wake:
		case <-ctx.Done():
			return
		}
		if !wait(h.gather) {
			return
		}
		for retry := time.Second; ; {
			var body []byte
			var told func()
			if !call(func() { body, told = h.compose(e) }) || body == nil {
				break
			}
			err := h.post(ctx, body)
			call(func() {
				if err == nil {
					told()
					h.succeeded, h.failure = clock(), ""
				} else {
					h.failure = err.Error()
				}
			})
			d := h.pause
			if err == nil {
				retry = time.Second
			} else {
				d = retry
				retry = min(2*retry, 5*time.Minute)
			}
			if !wait(d) {
				return
			}
		}
	}
}

// post never puts the address into an error: it may contain a secret.
func (h *webhook) post(ctx context.Context, body []byte) error {
	h.attempts.Add(1)
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, h.address, bytes.NewReader(body))
	if err != nil {
		return errors.New("the address does not make sense")
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("User-Agent", "noshow")
	answer, err := h.client.Do(r)
	if err != nil {
		if e := (*url.Error)(nil); errors.As(err, &e) {
			err = e.Err
		}
		return err
	}
	defer answer.Body.Close()
	io.CopyN(io.Discard, answer.Body, 64<<10)
	if answer.StatusCode/100 != 2 {
		return fmt.Errorf("it answered %s", answer.Status)
	}
	return nil
}
