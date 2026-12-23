package httpx

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Patience is how a long crawl nobody waits on (jw pictures) asks upstream:
// slowly, and for as long as it takes. Every request made under a context
// that carries one (WithPatience) — a page, a HEAD, a picture — waits for its
// host's turn, so a host is asked at an even pace however many requests are
// under way. A host that says it is busy, turns the crawl away or fails is
// left alone for a while, longer each time, with a single request then trying
// whether it answers again before the others follow; and it is asked more
// slowly from then on, until it has answered well for some time. A request is
// asked again until it is answered, up to a number of tries. Nothing kept
// stands in for an answer: a crawl that is told what is new has to be told
// what is so.
type Patience struct {
	// Every is the time between two requests to a host that answers well.
	Every time.Duration
	// Pauses are how long a host in trouble is left alone, by how often in a
	// row it was; the last holds from there on.
	Pauses []time.Duration
	// Waits are how long a failed request is held before it is asked again
	// where its host is not left alone, by try; the last holds from there on.
	Waits []time.Duration
	// Tries is how often a request that fails is asked, ThrottledTries how
	// often one the host is too busy for is.
	Tries, ThrottledTries int
	// Done ends every wait: the end of the crawl, also for requests whose
	// own context does not end with it.
	Done <-chan struct{}
	// OnPause, when set, is told of a host left alone, until when and why.
	OnPause func(host string, until time.Time, reason string)

	mu    sync.Mutex
	hosts map[string]*hostPace
}

// NewPatience is the patience of a crawl that asks a host perSecond times a
// second at most, until done is closed.
func NewPatience(perSecond float64, done <-chan struct{}) *Patience {
	return &Patience{
		Every: time.Duration(float64(time.Second) / perSecond),
		Pauses: []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute,
			10 * time.Minute, 20 * time.Minute, 30 * time.Minute},
		Waits:          []time.Duration{2 * time.Second, 10 * time.Second, 30 * time.Second, time.Minute},
		Tries:          5,
		ThrottledTries: 10,
		Done:           done,
	}
}

const (
	// failuresToPause is how many requests in a row fail before the trouble
	// is the host's rather than theirs, and the host is left alone.
	failuresToPause = 3
	// slowest is the slowest a throttled host is asked.
	slowest = 10 * time.Second
	// answersToSpeedUp is how many answers in a row speed a slowed host up
	// a step again.
	answersToSpeedUp = 20
)

// hostPace is how one host is doing.
type hostPace struct {
	every    time.Duration // between two requests now
	next     time.Time     // when the next request may go
	failures int           // in a row
	level    int           // how often in a row the host was left alone
	until    time.Time     // left alone until
	judged   time.Time     // when the last failure was counted
	answers  int           // in a row, since the pace last changed
	probing  bool          // one request is trying whether it answers again
	probe    time.Time     // when that one went out
	changed  chan struct{} // closed when the above changed
}

// Trouble is what an attempt says about its host.
type Trouble int

const (
	// Answered is a host that answers, whatever it said.
	Answered Trouble = iota
	// Failing is a request that failed; several in a row are the host's.
	Failing
	// Throttled is a host that asks to be left alone.
	Throttled
)

// Attempt is how one try of a request went.
type Attempt struct {
	Trouble Trouble
	// Err is the failure, ending the request where Trouble is Answered.
	Err error
	// After is how long the host asked to be left alone (Retry-After).
	After time.Duration
}

// GaveUpError is a request given up on after its last try.
type GaveUpError struct {
	Tries int
	Err   error
}

func (e *GaveUpError) Error() string { return fmt.Sprintf("%v (asked %d times)", e.Err, e.Tries) }
func (e *GaveUpError) Unwrap() error { return e.Err }

type patienceKey struct{}

// WithPatience has every request made under ctx made with p.
func WithPatience(ctx context.Context, p *Patience) context.Context {
	return context.WithValue(ctx, patienceKey{}, p)
}

func patienceOf(ctx context.Context) *Patience {
	p, _ := ctx.Value(patienceKey{}).(*Patience)
	return p
}

// Do tries something asked of host until it is answered, at the host's pace.
func (p *Patience) Do(ctx context.Context, host string, try func() Attempt) error {
	for n := 1; ; n++ {
		started, err := p.turn(ctx, host)
		if err != nil {
			return err
		}
		a := try()
		if ctx.Err() != nil || p.ended() {
			p.release(host, started)
			if a.Trouble == Answered {
				return a.Err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			return context.Canceled
		}
		p.judge(host, started, a)
		if a.Trouble == Answered {
			return a.Err
		}
		tries := p.Tries
		if a.Trouble == Throttled {
			tries = p.ThrottledTries
		}
		if n >= tries {
			return &GaveUpError{Tries: n, Err: a.Err}
		}
		if a.Trouble == Failing {
			if err := p.sleep(ctx, step(p.Waits, n)); err != nil {
				return err
			}
		}
	}
}

func (p *Patience) ended() bool {
	select {
	case <-p.Done: // nil: never
		return true
	default:
		return false
	}
}

// step is the n-th of ds, counted from 1, the last beyond it.
func step(ds []time.Duration, n int) time.Duration {
	if len(ds) == 0 {
		return 0
	}
	return ds[min(n, len(ds))-1]
}

func (p *Patience) host(name string) *hostPace {
	if p.hosts == nil {
		p.hosts = map[string]*hostPace{}
	}
	h := p.hosts[name]
	if h == nil {
		h = &hostPace{every: p.Every, changed: make(chan struct{})}
		p.hosts[name] = h
	}
	return h
}

// turn waits until host may be asked, and returns when it was.
func (p *Patience) turn(ctx context.Context, host string) (time.Time, error) {
	slot := time.Time{}
	for {
		if err := ctx.Err(); err != nil {
			return time.Time{}, err
		}
		if p.ended() {
			return time.Time{}, context.Canceled
		}
		p.mu.Lock()
		h, now := p.host(host), time.Now()
		var wait time.Duration
		var changed chan struct{}
		switch {
		case now.Before(h.until):
			wait = h.until.Sub(now)
			slot = time.Time{}
		case h.probing:
			changed = h.changed
			slot = time.Time{}
		case slot.IsZero():
			slot = now
			if h.next.After(now) {
				slot = h.next
			}
			h.next = slot.Add(h.every)
			wait = slot.Sub(now)
		}
		if wait <= 0 && changed == nil {
			if h.level > 0 {
				h.probing, h.probe = true, now
			}
			p.mu.Unlock()
			return now, nil
		}
		p.mu.Unlock()
		if changed != nil {
			select {
			case <-changed:
			case <-ctx.Done():
				return time.Time{}, ctx.Err()
			case <-p.Done:
				return time.Time{}, context.Canceled
			}
			continue
		}
		if err := p.sleep(ctx, wait); err != nil {
			return time.Time{}, err
		}
	}
}

func (p *Patience) sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-p.Done:
		return context.Canceled
	case <-t.C:
		return nil
	}
}

// signal ends the try that went out at started, if it was the one trying
// whether the host answers again, and wakes who waits on it.
func (h *hostPace) signal(started time.Time) {
	if !h.probing || !started.Equal(h.probe) {
		return
	}
	h.probing = false
	close(h.changed)
	h.changed = make(chan struct{})
}

// release takes back a turn that says nothing about the host.
func (p *Patience) release(host string, started time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.host(host).signal(started)
}

// judge notes how a request that went out at started was answered.
func (p *Patience) judge(host string, started time.Time, a Attempt) {
	p.mu.Lock()
	h := p.host(host)
	paused := h.judge(p, started, a)
	h.signal(started)
	until := h.until
	p.mu.Unlock()
	if paused && p.OnPause != nil && !p.ended() {
		p.OnPause(host, until, reasonOf(a.Err))
	}
}

// judge reports whether the host is left alone from now on.
func (h *hostPace) judge(p *Patience, started time.Time, a Attempt) bool {
	if a.Trouble == Answered {
		// one that went out before the host was left alone says nothing
		// about how it is since
		if h.level == 0 || started.After(h.judged) {
			h.failures, h.level = 0, 0
		}
		if h.answers++; h.answers >= answersToSpeedUp && h.every > p.Every {
			h.every, h.answers = max(h.every*3/4, p.Every), 0
		}
		return false
	}
	h.answers = 0
	now := time.Now()
	// requests under way together fail together: that is one failure
	if started.Before(h.judged) {
		if until := now.Add(a.After); a.After > 0 && until.After(h.until) {
			h.until = until
		}
		return false
	}
	h.judged = now
	h.failures++
	if a.Trouble == Throttled {
		h.every = min(max(h.every*2, time.Millisecond), max(slowest, p.Every))
	}
	if a.Trouble != Throttled && h.failures < failuresToPause && h.level == 0 {
		return false
	}
	h.level++
	h.until = now.Add(max(step(p.Pauses, h.level), a.After))
	return true
}

func reasonOf(err error) string {
	var se *StatusError
	switch {
	case errors.As(err, &se):
		return fmt.Sprintf("HTTP %d", se.StatusCode)
	case err == nil:
		return "busy"
	}
	return err.Error()
}

// BlockedError is an answer that is a bot protection's page, or another
// demand of the site's, in place of what was asked for.
type BlockedError struct{ URL, Reason string }

func (e *BlockedError) Error() string { return "GET " + e.URL + ": " + e.Reason }

// sendPatient is sendDirect for a request made with patience.
func (c *Client) sendPatient(ctx context.Context, p *Patience, method, rawURL string, hdr http.Header) (*http.Response, error) {
	host := hostOf(rawURL)
	if host == "" {
		return c.attempt(ctx, method, rawURL, hdr, false)
	}
	var out *http.Response
	err := p.Do(ctx, host, func() Attempt {
		resp, err := c.attempt(ctx, method, rawURL, hdr, false)
		if err != nil {
			return Attempt{Trouble: Failing, Err: err}
		}
		status := resp.StatusCode
		resp, reason := blocked(resp, nil)
		switch {
		case ctx.Value(fileKey{}) != nil && notStored(resp):
			out = resp
			return Attempt{}
		case reason == "" && !unavailable(status),
			// a HEAD refused is settled by the GET that follows it
			method == http.MethodHead && (status == http.StatusForbidden || status == http.StatusAccepted):
			out = resp
			return Attempt{}
		}
		a := Attempt{Trouble: Failing, After: retryAfter(resp.Header)}
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		resp.Body.Close()
		a.Err = &StatusError{URL: rawURL, StatusCode: status, Body: strings.TrimSpace(string(snippet))}
		if status/100 == 2 {
			a.Err = &BlockedError{URL: rawURL, Reason: reason}
		}
		if status/100 == 2 || status == http.StatusTooManyRequests || status == http.StatusServiceUnavailable || a.After > 0 {
			a.Trouble = Throttled
		}
		c.verbose("%s %s (%s, asking again later)", method, rawURL, reasonOf(a.Err))
		return a
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// retryAfter is how long an answer asks to be left alone, 0 where it does not
// say.
func retryAfter(h http.Header) time.Duration {
	ra := strings.TrimSpace(h.Get("Retry-After"))
	if secs, err := strconv.Atoi(ra); err == nil {
		return time.Duration(min(max(secs, 0), 7*24*3600)) * time.Second
	}
	if at, err := http.ParseTime(ra); err == nil {
		return max(time.Until(at), 0)
	}
	return 0
}

// GetFile GETs a file, whatever the status it is answered with, asking again
// as a read does when the server is busy or fails. The caller closes the body.
func (c *Client) GetFile(ctx context.Context, rawURL string, hdr http.Header) (*http.Response, error) {
	resp, err := c.sendDirect(context.WithValue(ctx, fileKey{}, true), http.MethodGet, rawURL, hdr)
	if err == nil && notStored(resp) {
		resp.StatusCode, resp.Status = http.StatusNotFound, "404 Not Found"
	}
	return resp, err
}

// fileKey marks the request of a file (GetFile).
type fileKey struct{}

// notStored reports an answer of the storage the CDN's files are in that the
// file is not there: S3 refuses (403) what it does not have, to who may not
// list it, where a bot protection refuses with a page.
func notStored(resp *http.Response) bool {
	return resp.StatusCode == http.StatusForbidden && resp.Header.Get("Server") == "AmazonS3" &&
		strings.HasPrefix(resp.Header.Get("Content-Type"), "application/xml")
}

// HasFile asks whether there is a file at rawURL, without fetching it. An
// error is an answer that does not say.
func (c *Client) HasFile(ctx context.Context, rawURL string) (bool, error) {
	resp, err := c.sendDirect(ctx, http.MethodHead, rawURL, nil)
	if err != nil {
		return false, err
	}
	resp.Body.Close()
	err = &StatusError{URL: rawURL, StatusCode: resp.StatusCode}
	switch {
	case resp.StatusCode/100 == 2:
		return true, nil
	case notStored(resp), IsGone(err):
		return false, nil
	}
	return false, err
}

// AskAgain waits before a file that arrived broken is asked for again, after
// the try-th try (from 0); false when it was asked for often enough, or ctx
// ended.
func (c *Client) AskAgain(ctx context.Context, try int) bool {
	if p := patienceOf(ctx); p != nil {
		return try+1 < p.Tries && p.sleep(ctx, step(p.Waits, try+1)) == nil
	}
	delays := c.retryDelays
	if delays == nil {
		delays = retryDelays
	}
	if try >= len(delays) {
		return false
	}
	return (&Patience{}).sleep(ctx, delays[try]) == nil
}
