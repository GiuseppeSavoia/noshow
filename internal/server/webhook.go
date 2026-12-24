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
	"time"

	"github.com/GiuseppeSavoia/noshow/internal/engine"
)

// webhook tells another program who is missing. It does not send a stream of events but the difference between what the other side knows and
// what is true, so nothing piles up: if the other side is down for an hour, one request brings it up to date. An absence that is over before
// the request leaves is never mentioned. What the other side knows is in the file, so a restart neither repeats nor forgets anything.
//
// And it does not send every difference at once. When forty sensors lose their gateway, they run out of patience one after the other, for an
// hour. The first request says that one is missing and 39 are late; the next leave when the incident has doubled, or is over, or half over.
// Everything else can wait for an hour.
type webhook struct {
	address  string
	wake     chan struct{}
	finished chan struct{}
	gather   time.Duration // to wait before the first request: those who go missing together do so within moments
	pause    time.Duration // between two requests
	client   http.Client

	// This belongs to Server.run.
	since     int64 // when the first difference that can wait was found; 0 = there is none
	succeeded int64
	failure   string
}

const (
	gather    = 2 * time.Second
	pause     = time.Minute
	patience  = time.Hour // for what can wait
	namesTold = 1000      // names in a request, at most; the numbers are always right
)

type message struct {
	Text         string   `json:"text"`
	Missing      []string `json:"missing"`
	Cleared      []string `json:"cleared"`
	MissingCount int      `json:"missing_count"`
	ClearedCount int      `json:"cleared_count"`
}

func newWebhook(address string, gather, pause time.Duration) *webhook {
	h := &webhook{address: address, wake: make(chan struct{}, 1), finished: make(chan struct{}), gather: gather, pause: pause}
	h.client = http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	h.nudge() // something may have happened that was not told before the restart
	return h
}

// nudge says that there may be something to tell.
func (h *webhook) nudge() {
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

// difference is what the other side does not know.
type difference struct {
	missing   []string
	cleared   []string
	incidents []engine.Incident // those of missing, the latest first
	of        map[string]int64  // the incident of each
	urgent    bool
}

func (d difference) size() int { return len(d.missing) + len(d.cleared) }

func (h *webhook) news(c *core) difference {
	d := difference{of: map[string]int64{}}
	told := byIncident(c.told)
	for _, i := range c.e.Incidents() {
		before := len(d.missing)
		for _, k := range i.Missing {
			if _, known := c.told[k]; !known {
				d.missing = append(d.missing, k)
				d.of[k] = i.ID
			}
		}
		if len(d.missing) > before {
			d.incidents = append(d.incidents, i)
			d.urgent = d.urgent || len(i.Missing) >= 2*len(told[i.ID])
		}
	}
	for _, keys := range told {
		back := 0
		for _, k := range keys {
			if s, _ := c.e.Status(k); s != engine.Missing {
				d.cleared = append(d.cleared, k)
				back++
			}
		}
		d.urgent = d.urgent || back > 0 && 2*back >= len(keys)
	}
	slices.Sort(d.cleared)
	return d
}

// compose writes the request. body is nil if there is nothing to tell, or if it can wait: then later is true. told must be called when the
// request has been delivered.
func (h *webhook) compose(c *core) (body []byte, told func(), later bool) {
	d, now := h.news(c), c.e.Now()
	if d.size() == 0 {
		h.since = 0
		return nil, nil, false
	}
	if h.since == 0 {
		h.since = now
	}
	if !d.urgent && now-h.since < patience.Milliseconds() {
		return nil, nil, true
	}
	var lines []string
	for n, i := range d.incidents {
		if n == fewLines {
			lines = append(lines, fmt.Sprintf("and %d more like these", len(d.incidents)-n))
			break
		}
		lines = append(lines, fmt.Sprintf("missing since %s: %s", engine.Clock(i.Since), c.e.Describe(i)))
	}
	if len(d.cleared) > 0 {
		lines = append(lines, "no longer missing: "+engine.Some(d.cleared))
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.Encode(message{strings.Join(lines, "\n"), first(d.missing), first(d.cleared), len(d.missing), len(d.cleared)})
	return b.Bytes(), func() {
		h.since = 0
		for id, keys := range byIncident(d.of) {
			c.do(recTold, now, []int64{id}, keys...)
		}
		if len(d.cleared) > 0 {
			c.do(recUntold, now, nil, d.cleared...)
		}
	}, false
}

func first(names []string) []string {
	return append([]string{}, names[:min(len(names), namesTold)]...)
}

// run delivers, until ctx ends. call runs a function where the core can be used.
func (h *webhook) run(ctx context.Context, call func(func()) bool, c *core) {
	defer close(h.finished)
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
			var later bool
			if !call(func() { body, told, later = h.compose(c) }) || body == nil && !later {
				break
			}
			next := h.pause
			if body != nil {
				err := h.post(ctx, body)
				call(func() {
					if err == nil {
						told()
						h.succeeded, h.failure = c.e.Now(), ""
					} else {
						h.failure = err.Error()
					}
				})
				if err == nil {
					retry = time.Second
				} else {
					next = retry
					retry = min(2*retry, 5*time.Minute)
				}
			}
			if !wait(next) {
				return
			}
		}
	}
}

// post never puts the address into an error: it may contain a secret.
func (h *webhook) post(ctx context.Context, body []byte) error {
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
		for _, secret := range []string{r.URL.Path, r.URL.RawQuery, r.URL.User.String()} {
			if len(secret) > 1 && strings.Contains(err.Error(), secret) {
				return errors.New("its answer makes no sense")
			}
		}
		return err
	}
	defer answer.Body.Close()
	io.CopyN(io.Discard, answer.Body, 64<<10)
	if answer.StatusCode/100 != 2 {
		return fmt.Errorf("it answered %d %s", answer.StatusCode, http.StatusText(answer.StatusCode))
	}
	return nil
}
