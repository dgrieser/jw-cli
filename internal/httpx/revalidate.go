package httpx

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"
)

// fetched is a body on its way to a caller: from the cache, or new from
// upstream and kept only once the caller has seen it is good (a JSON body
// that decodes, an HTML page that parses).
type fetched struct {
	body []byte
	id   string
	e    entry
	// via is the proxy that delivered body (its id), "" for upstream or the
	// cache: whose content a reader's rejection counts against
	via string
	// pending is set for a new body not yet kept; once makes sure the callers
	// sharing it keep it once
	pending bool
	once    sync.Once
}

// read fetches a body, from the cache when it holds a current one. Concurrent
// reads of the same request share one lookup, and with it one request
// upstream.
func (c *Client) read(ctx context.Context, rawURL string, hdr http.Header) (*fetched, error) {
	if dir := archiveOf(ctx); dir != "" {
		if body, ok := loadArchived(dir, rawURL); ok {
			c.verbose("GET %s (archived)", rawURL)
			return &fetched{body: body}, nil
		}
	}
	key := c.responseKey(rawURL, hdr)
	if key == "" {
		body, resp, err := c.download(ctx, rawURL, hdr)
		if err != nil {
			return nil, err
		}
		// not cached, but maybe archived, which goes by the URL
		return &fetched{body: body, via: viaOf(resp), e: entry{URL: rawURL}}, nil
	}
	id := entryID(key)
	if c.later(ctx) {
		defer c.bg.enter()()
	}
	// a read past the cache shares no lookup with the reads that use it
	flightKey, lookup := id, c.lookup
	if refreshFirst(ctx, "GET "+id) {
		flightKey, lookup = id+"\x00refresh", c.lookupAnew
	}
	// as does a read that goes to a proxy at once: what the cache or
	// upstream had was not the page
	if relayNow(ctx) {
		flightKey, lookup = id+"\x00relay", c.lookupAnew
	}
	// nor does a read something kept stands in for, which weighs upstream's
	// answers differently
	if hasKept(ctx) {
		flightKey += "\x00kept"
	}
	// and a reader none that gives way to readers
	if InBackground(ctx) {
		flightKey += "\x00bg"
	}
	ch := c.flight.DoChan(flightKey, func() (any, error) {
		return lookup(context.WithoutCancel(ctx), id, rawURL, hdr)
	})
	var f *fetched
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r := <-ch:
		if r.Err != nil {
			return nil, r.Err
		}
		f = r.Val.(*fetched)
	}
	if !f.pending {
		record(ctx, id, f.e.Hash)
	}
	return f, nil
}

// keep stores a new body once its caller has accepted it.
func (c *Client) keep(ctx context.Context, f *fetched) {
	// a page kept in an archive is not kept in the cache as well, where a
	// crawl would push out what the reader reads
	if dir := archiveOf(ctx); dir != "" && f.e.URL != "" {
		if saveArchived(dir, f.e.URL, f.body) == nil {
			return
		}
	}
	if f.id == "" || !f.pending {
		return
	}
	f.once.Do(func() { c.responses.saveEntry(f.id, f.e, f.body) })
	record(ctx, f.id, f.e.Hash)
}

// lookup answers a read from the cache, revalidating a stale body first, or
// from upstream when there is none.
func (c *Client) lookup(ctx context.Context, id, rawURL string, hdr http.Header) (*fetched, error) {
	// a memo's revalidation may have read the new body a moment ago
	if f := c.unstash(id); f != nil {
		return f, nil
	}
	e, body, ok := c.responses.loadEntry(id, false)
	if ok && c.editions != nil && !e.EdSeen {
		c.stamp(&e, body)
		c.responses.saveEntry(id, e, body)
	}
	// a body of an older edition than the newest seen is asked for again
	if ok && c.behind(e) && (!c.backingOff(id, e) || c.relayUp(rawURL)) && !c.unreachable(rawURL) {
		return c.renew(ctx, id, rawURL, hdr, e, body)
	}
	if ok && e.fresh(c.responses.fresh) {
		c.verbose("GET %s (cached)", rawURL)
		return &fetched{body: body, id: id, e: e}, nil
	}
	// stale, and asked about upstream behind the reader's back
	if ok && c.later(ctx) && e.fresh(maxStale) {
		c.verbose("GET %s (cached, revalidating in the background)", rawURL)
		c.revalidateLater(id, e)
		return &fetched{body: body, id: id, e: e}, nil
	}
	if ok {
		return c.refresh(ctx, id, e, body)
	}
	body, resp, err := c.download(ctx, rawURL, hdr)
	if IsGone(err) && hasKept(ctx) {
		body, resp, err = c.confirmGone(ctx, rawURL, hdr, err)
	}
	if err != nil {
		return nil, err
	}
	body, resp = c.latest(ctx, rawURL, hdr, body, resp)
	e = entry{URL: rawURL, Header: keyHeaders(hdr)}
	e.setValidators(resp, false)
	return c.pendingBody(id, e, body, resp), nil
}

// lookupAnew answers a read from upstream whatever the cache holds. When
// upstream cannot answer, a body kept before is better than none.
func (c *Client) lookupAnew(ctx context.Context, id, rawURL string, hdr http.Header) (*fetched, error) {
	// past the CDN too, which keeps what it got for hours
	body, resp, err := c.downloadPast(ctx, rawURL, hdr, 0)
	if IsGone(err) {
		if _, _, ok := c.responses.loadEntry(id, true); ok || hasKept(ctx) {
			body, resp, err = c.confirmGone(ctx, rawURL, hdr, err)
		}
	}
	if err == nil {
		body, resp = c.latest(ctx, rawURL, hdr, body, resp)
	}
	if err != nil {
		if IsGone(err) {
			c.responses.removeEntry(id)
			return nil, err
		}
		// a read gone to a proxy because the page kept or given was not
		// the page: no proxy, no page — never the one kept
		if relayNow(ctx) {
			return nil, err
		}
		if e, kept, ok := c.responses.loadEntry(id, false); ok {
			c.verbose("GET %s (cached, upstream unavailable: %v)", rawURL, err)
			return &fetched{body: kept, id: id, e: e}, nil
		}
		return nil, err
	}
	e := entry{URL: rawURL, Header: keyHeaders(hdr)}
	e.setValidators(resp, false)
	c.stamp(&e, body)
	// never an older edition for the one kept
	if old, kept, ok := c.responses.loadEntry(id, false); ok {
		if !old.EdSeen {
			c.stamp(&old, kept)
		}
		if older(e, old) {
			return c.confirm(id, old, kept), nil
		}
	}
	return c.pendingBody(id, e, body, resp), nil
}

// viaOf is the proxy an answer came from, "" for none.
func viaOf(resp *http.Response) string {
	if resp == nil {
		return ""
	}
	return resp.Header.Get(ProxyIDHeader)
}

func (c *Client) pendingBody(id string, e entry, body []byte, resp *http.Response) *fetched {
	if !e.EdSeen {
		c.stamp(&e, body)
	}
	e.Size, e.Hash, e.Checked = int64(len(body)), bodyHash(body), time.Now().Unix()
	return &fetched{body: body, id: id, e: e, pending: true, via: viaOf(resp)}
}

// refresh revalidates a stale body: a HEAD request first, whose validators
// usually settle it, and a GET only when they say the body changed or cannot
// tell. A body upstream cannot be asked about right now is used as it is, as
// is one whose host failed lately.
func (c *Client) refresh(ctx context.Context, id string, e entry, body []byte) (*fetched, error) {
	stale := &fetched{body: body, id: id, e: e}
	// a crawl waits for the answer instead
	patient := patienceOf(ctx) != nil
	if !patient && ((c.backingOff(id, e) && !c.relayUp(e.URL)) || c.unreachable(e.URL)) {
		c.verbose("GET %s (cached, upstream unavailable)", e.URL)
		return stale, nil
	}
	// the kept body stands in for whatever upstream cannot answer now
	ctx = withKept(ctx)
	hdr := e.header()
	var head *http.Response
	noHead := e.NoHead
	if !noHead {
		var herr error
		head, herr = c.Head(ctx, e.URL, hdr)
		switch {
		case herr == nil && headUnsupported(head.StatusCode):
			// a HEAD the server does not answer says nothing; if the GET
			// below succeeds, it never will
			head, noHead = nil, true
		case herr != nil && patient:
			return nil, herr
		case herr != nil || unavailable(head.StatusCode):
			c.backOff(id, e, body)
			c.verbose("GET %s (cached, upstream unavailable)", e.URL)
			return stale, nil
		case head.StatusCode/100 == 2:
			if compare(e, head) == unchanged {
				e.setValidators(head, true)
				return c.confirm(id, e, body), nil
			}
			// a page rendered for every request, or an API that sends only
			// a length, says nothing a HEAD could settle, and never will
			noHead = undecidable(head)
		default:
			// refused this once — the CDN answers a 403 now and then —
			// which says nothing about the next HEAD: the GET decides
			head = nil
		}
	}
	nbody, resp, err := c.download(ctx, e.URL, hdr)
	if IsGone(err) {
		if nbody, resp, err = c.confirmGone(ctx, e.URL, hdr, err); IsGone(err) {
			c.responses.removeEntry(id)
			return nil, err
		}
	}
	if err != nil && patient {
		return nil, err
	}
	if err != nil {
		c.backOff(id, e, body)
		c.verbose("GET %s (cached, upstream unavailable: %v)", e.URL, err)
		return stale, nil
	}
	ne := entry{URL: e.URL, Header: e.Header, NoHead: noHead}
	ne.setValidators(resp, false)
	if head != nil {
		ne.setValidators(head, true)
	}
	// the bodies themselves decide, not the validators: wol.jw.org gives
	// every render a new weak ETag, and its HEAD and GET answers come from
	// different objects in the CDN, so a page that did not change often looks
	// as if it had. The kept body is hashed anew rather than taken by the
	// hash it was kept with, which an older version made without leaving the
	// nonces out.
	if bodyHash(nbody) == bodyHash(body) {
		return c.confirm(id, ne, body), nil
	}
	// a server not up to date answers with an older edition: past the CDN
	// for a newer one, and never in place of the newer one kept
	nbody, resp = c.latest(ctx, e.URL, hdr, nbody, resp)
	ne.setValidators(resp, false)
	c.stamp(&ne, nbody)
	if older(ne, e) {
		return c.confirm(id, e, body), nil
	}
	c.verbose("GET %s (changed)", e.URL)
	return c.pendingBody(id, ne, nbody, resp), nil
}

// confirm records that a kept body is still current and starts a new
// freshness window for it.
func (c *Client) confirm(id string, e entry, body []byte) *fetched {
	if !e.EdSeen {
		c.stamp(&e, body)
	}
	e.Checked, e.Retry = time.Now().Unix(), 0
	c.responses.saveEntry(id, e, body)
	e.Size, e.Hash = int64(len(body)), bodyHash(body)
	return &fetched{body: body, id: id, e: e}
}

// revalidate brings a stale body up to date for a memo built from the body
// hashed want, and returns the hash it has now. A changed body is not kept
// yet — its decoding caller decides that — but held for the rebuild about to
// read it. A body that is the very one the memo was built from has been
// decoded already, and is kept at once: nothing would read it otherwise, and
// every later use would ask upstream again.
func (c *Client) revalidate(ctx context.Context, id string, e entry, want string) (string, bool) {
	// a reader is not kept waiting on a background request that gives way
	// to it
	flightKey := id
	if InBackground(ctx) {
		flightKey += "\x00bg"
	}
	v, err, _ := c.flight.Do(flightKey, func() (any, error) {
		return c.lookup(ctx, id, e.URL, e.header())
	})
	if err != nil {
		return "", false
	}
	f := v.(*fetched)
	if f.pending {
		if f.e.Hash == want {
			f.once.Do(func() { c.responses.saveEntry(f.id, f.e, f.body) })
		} else {
			c.stash(f)
		}
	}
	return f.e.Hash, true
}

const stashFor = time.Minute

type stashed struct {
	f  *fetched
	at time.Time
}

func (c *Client) stash(f *fetched) {
	c.stashMu.Lock()
	defer c.stashMu.Unlock()
	if c.stashed == nil {
		c.stashed = map[string]stashed{}
	}
	for id, s := range c.stashed {
		if time.Since(s.at) > stashFor {
			delete(c.stashed, id)
		}
	}
	c.stashed[f.id] = stashed{f, time.Now()}
}

func (c *Client) unstash(id string) *fetched {
	c.stashMu.Lock()
	defer c.stashMu.Unlock()
	s, ok := c.stashed[id]
	if !ok {
		return nil
	}
	delete(c.stashed, id)
	if time.Since(s.at) > stashFor {
		return nil
	}
	return s.f
}

// backOffFor is how long a body upstream could not be asked about is used
// without asking again, so an outage costs a request per body now and then
// rather than one per read.
const backOffFor = 10 * time.Minute

// backOff notes that upstream could not be asked about the body e kept under
// id, in the entry as well, so the next command uses it at once too.
func (c *Client) backOff(id string, e entry, body []byte) {
	c.failed.Store(id, time.Now())
	e.Retry = time.Now().Add(backOffFor).Unix()
	c.responses.saveEntry(id, e, body)
}

func (c *Client) backingOff(id string, e entry) bool {
	if e.Retry > time.Now().Unix() {
		return true
	}
	v, ok := c.failed.Load(id)
	if !ok {
		return false
	}
	if time.Since(v.(time.Time)) > backOffFor {
		c.failed.Delete(id)
		return false
	}
	return true
}

// unavailable reports whether a status says the server cannot answer now,
// rather than anything about what was asked.
func unavailable(status int) bool {
	return status >= 500 && status != http.StatusNotImplemented || status == http.StatusTooManyRequests
}

// headUnsupported reports whether a status to a HEAD says the server does not
// answer HEAD requests at all: the CDN's mediator API answers one with 404,
// and the GET with the body.
func headUnsupported(status int) bool {
	switch status {
	case http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusNotImplemented:
		return true
	}
	return false
}

// Head issues a HEAD request, following redirects, and returns the response
// whatever its status. A HEAD has no body to wait for: a server that does
// not answer one within answerWait is not waited on longer.
func (c *Client) Head(ctx context.Context, rawURL string, hdr http.Header) (*http.Response, error) {
	resp, err := c.send(ctx, http.MethodHead, rawURL, hdr)
	if err != nil {
		return nil, err
	}
	resp.Body.Close()
	return resp, nil
}

// download GETs a body whole; one that breaks off is asked for again.
func (c *Client) download(ctx context.Context, rawURL string, hdr http.Header) ([]byte, *http.Response, error) {
	for try := 0; ; try++ {
		body, resp, err := c.downloadOnce(ctx, rawURL, hdr)
		if err == nil || !errors.Is(err, errBroken) || hasKept(ctx) && patienceOf(ctx) == nil || !c.AskAgain(ctx, try) {
			return body, resp, err
		}
		c.verbose("GET %s (%v, asking again)", rawURL, err)
	}
}

// errBroken is a body that broke off on its way.
var errBroken = errors.New("the answer broke off")

func (c *Client) downloadOnce(ctx context.Context, rawURL string, hdr http.Header) ([]byte, *http.Response, error) {
	resp, err := c.Get(ctx, rawURL, hdr)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, nil, fmt.Errorf("GET %s: %w: %w", rawURL, errBroken, err)
	}
	// never taken for the page, nor kept as it: what is kept is used for as
	// long as the cache holds it, after the site has let the reader through
	if len(body) < challengePeek && isHTML(body) {
		if reason := challenge(body); reason != "" {
			return nil, nil, &BlockedError{URL: rawURL, Reason: reason}
		}
	}
	return body, resp, nil
}

type verdict int

const (
	unknown verdict = iota
	unchanged
	changed
)

// compare tells from a HEAD response whether the body e describes is still
// what upstream serves. The sites differ in what they say: wol.jw.org sends
// an ETag per page (and a Last-Modified that is the same for the whole site),
// the CDN's APIs only a length, www.jw.org a Last-Modified that is when its
// edge last fetched the page. Validators are compared strongest first; when
// none of them settles it the answer is unknown, and a GET decides. A length
// can tell a change but never its absence: a checksum or a date changes in
// place.
func compare(e entry, head *http.Response) verdict {
	etag, lm := head.Header.Get("ETag"), head.Header.Get("Last-Modified")
	// a length of the identity encoding is comparable to the body kept
	size := head.ContentLength
	sized := size >= 0 && head.Header.Get("Content-Encoding") == ""
	switch {
	case etag != "" && e.ETag != "":
		if etag == e.ETag {
			return unchanged
		}
		return changed
	case sized && size != e.Size:
		return changed
	case lm != "" && lm == e.LastMod:
		return unchanged
	}
	return unknown
}

// undecidable reports whether a HEAD response carries nothing that could ever
// tell an unchanged body: no ETag, and a Last-Modified, if any, that is just
// the time of the request. A length alone does not count.
func undecidable(head *http.Response) bool {
	return head.Header.Get("ETag") == "" && !meaningfulLastMod(head)
}

// meaningfulLastMod reports whether a Last-Modified names when the content
// changed rather than when the response was made.
func meaningfulLastMod(resp *http.Response) bool {
	lm, err := http.ParseTime(resp.Header.Get("Last-Modified"))
	if err != nil {
		return false
	}
	date, err := http.ParseTime(resp.Header.Get("Date"))
	return err != nil || date.Sub(lm) > 2*time.Second
}

// setValidators takes what a response says about its body. A HEAD reports the
// identity encoding; a GET's ETag belongs to whatever encoding the transport
// negotiated, so it is taken only when that was the identity too.
func (e *entry) setValidators(resp *http.Response, fromHead bool) {
	if resp == nil {
		return
	}
	if etag := resp.Header.Get("ETag"); etag != "" && (fromHead || !resp.Uncompressed) {
		e.ETag = etag
	}
	if meaningfulLastMod(resp) {
		e.LastMod = resp.Header.Get("Last-Modified")
	}
}

// keyHeaders are the request headers that change what the server answers,
// the ones a body is kept under and revalidated with.
var keyHeaderNames = []string{"Accept", "X-Requested-With", "Accept-Language"}

func keyHeaders(hdr http.Header) map[string]string {
	var out map[string]string
	for _, k := range keyHeaderNames {
		if v := hdr.Get(k); v != "" {
			if out == nil {
				out = map[string]string{}
			}
			out[k] = v
		}
	}
	return out
}

func (e *entry) header() http.Header {
	h := http.Header{}
	for k, v := range e.Header {
		h.Set(k, v)
	}
	return h
}
