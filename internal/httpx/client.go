// Package httpx provides the shared HTTP plumbing for all jw.org / wol.jw.org
// API clients: injectable base URLs (for tests), a cookie jar (wol/Akamai),
// a realistic User-Agent, and polite per-host rate limiting.
package httpx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/sync/singleflight"
	"golang.org/x/time/rate"
)

// BaseURLs holds the origin for each backend service. Tests inject
// httptest.Server URLs here.
type BaseURLs struct {
	CDN   string // b.jw-cdn.org (mediator, pub-media, search, tokens)
	JWOrg string // www.jw.org (bible JSON, articles)
	WOL   string // wol.jw.org
	// App is app.jw-cdn.org, the JW Library app's catalogs (the media
	// catalog completes the mediator's category tree). Empty reads none.
	App string
}

func DefaultBaseURLs() BaseURLs {
	return BaseURLs{
		CDN:   "https://b.jw-cdn.org",
		JWOrg: "https://www.jw.org",
		WOL:   "https://wol.jw.org",
		App:   "https://app.jw-cdn.org",
	}
}

// A realistic browser UA: wol.jw.org sits behind Akamai bot management and
// rejects obvious non-browser clients.
const defaultUserAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/155.0.0.0 Safari/537.36"

type Client struct {
	hc        *http.Client
	Base      BaseURLs
	UserAgent string
	limiters  map[string]*rate.Limiter // keyed by host
	verbose   func(format string, args ...any)
	// responses keeps the bodies of successful reads on disk, so a page read
	// once is not read again — by the next command, or by jw serve after a
	// restart — until it changed upstream. Nil keeps nothing.
	responses *Cache
	flight    singleflight.Group
	// failed notes bodies upstream could not be asked about lately, down the
	// hosts that failed lately; see outage.go
	failed sync.Map
	down   downHosts
	// relayed is the proxies the client asks for what it cannot get
	// itself, and the hosts it asks through them first (relay.go)
	relayed relayState
	// retryDelays, when set, replace the pauses before a busy upstream is
	// asked again (see outage.go)
	retryDelays []time.Duration
	// stashed holds changed bodies a memo's revalidation read, for the
	// rebuild that follows
	stashMu sync.Mutex
	stashed map[string]stashed
	// editions tells the editions of a site's bodies apart, newest the
	// newest seen of each; see Editions
	editions Editions
	newest   newestEditions
	// bg runs what nobody waits on — revalidations, reading ahead — giving
	// way to the readers; nil revalidates before use. See background.go
	bg *background
}

type Option func(*Client)

func WithBaseURLs(b BaseURLs) Option { return func(c *Client) { c.Base = b } }

func WithHTTPClient(h *http.Client) Option { return func(c *Client) { c.hc = h } }

func WithUserAgent(ua string) Option { return func(c *Client) { c.UserAgent = ua } }

// WithRetryDelays sets the pauses before a busy upstream (429, 502, 503, 504)
// is asked again, one per retry; none asks only once. For tests, which need
// not wait the real pauses out.
func WithRetryDelays(d ...time.Duration) Option {
	return func(c *Client) { c.retryDelays = append([]time.Duration{}, d...) }
}

func WithVerbose(f func(format string, args ...any)) Option {
	return func(c *Client) { c.verbose = f }
}

// WithResponseCache keeps the body of every successful GetJSON, GetHTML and
// GetText in cache: used as is within its freshness window, revalidated by a
// HEAD request after it. Get and Do stay uncached: they hand the caller a live
// response, which is what a download streams. A nil or inactive cache turns
// it off.
func WithResponseCache(cache *Cache) Option {
	return func(c *Client) {
		if cache.active() {
			c.responses = cache
			cache.client.Store(c)
		}
	}
}

func New(opts ...Option) *Client {
	jar, _ := cookiejar.New(nil)
	c := &Client{
		hc:        &http.Client{Timeout: 60 * time.Second, Jar: jar},
		Base:      DefaultBaseURLs(),
		UserAgent: defaultUserAgent,
		verbose:   func(string, ...any) {},
	}
	for _, o := range opts {
		o(c)
	}
	if c.hc.Jar == nil {
		c.hc.Jar = jar
	}
	if c.hc.CheckRedirect == nil {
		c.hc.CheckRedirect = c.checkRedirect
	}
	// www.jw.org is spoken to as Chrome speaks to it (chrome.go); a
	// transport of the caller's own is left as it is
	if c.hc.Transport == nil {
		c.hc.Transport = chromeFor(c.Base.JWOrg, nil)
	}
	c.limiters = map[string]*rate.Limiter{}
	for _, raw := range []string{c.Base.WOL, c.Base.JWOrg} {
		if h := hostOf(raw); h != "" {
			c.limiters[h] = rate.NewLimiter(requestsPerSecond, requestsPerSecond)
		}
	}
	return c
}

// requestsPerSecond paces requests to wol.jw.org and www.jw.org. Neither site
// publishes a limit; this is what the client holds itself to, and doubles as
// the burst so a pause is spent rather than saved up.
const requestsPerSecond = 50

func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Host
}

// Do applies browser headers and rate limiting, then executes the request.
func (c *Client) Do(req *http.Request) (*http.Response, error) {
	wol := req.URL.Host == hostOf(c.Base.WOL)
	browserSite := wol || req.URL.Host == hostOf(c.Base.JWOrg)
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	if req.Header.Get("Accept-Language") == "" {
		language := "en"
		if browserSite {
			language = "en,en-US;q=0.9,de-DE;q=0.8,de;q=0.7"
		}
		req.Header.Set("Accept-Language", language)
	}
	if browserSite {
		browserHeaders(req, wol)
	}
	if lim, ok := c.limiters[req.URL.Host]; ok {
		if err := lim.Wait(req.Context()); err != nil {
			return nil, err
		}
	}
	c.verbose("%s %s", req.Method, req.URL)
	return c.hc.Do(req)
}

// browserHeaders describes the request as a Chrome page navigation or an
// in-page fetch. Keep headers supplied by callers, especially the Accept and
// X-Requested-With values that select wol's JSON response. wol and jw.org
// sit behind the same bot management, and both are read as one browser
// reads them — the same headers, the cookie consent given — or a network
// the one lets through can find itself turned away by the other; only
// wol's own settings (its font scale, its book grid) are wol's alone.
func browserHeaders(req *http.Request, wol bool) {
	setDefault := func(name, value string) {
		if req.Header.Get(name) == "" {
			req.Header.Set(name, value)
		}
	}
	setDefault("Sec-CH-UA", `"Google Chrome";v="155", "Chromium";v="155", "Not(A:Brand";v="24"`)
	setDefault("Sec-CH-UA-Mobile", "?0")
	setDefault("Sec-CH-UA-Platform", `"Linux"`)
	setDefault("Cache-Control", "no-cache")
	setDefault("Pragma", "no-cache")
	cookies := []struct{ name, value string }{
		{"cookieConsent-STRICTLY_NECESSARY", "true"},
		{"cookieConsent-FUNCTIONAL", "true"},
		{"cookieConsent-DIAGNOSTIC", "true"},
		{"cookieConsent-USAGE", "true"},
	}
	if wol {
		cookies = append(cookies, []struct{ name, value string }{{"fontScale", "1"}, {"binavview", "grid"}}...)
	}
	for _, cookie := range cookies {
		if _, err := req.Cookie(cookie.name); err == http.ErrNoCookie {
			req.AddCookie(&http.Cookie{Name: cookie.name, Value: cookie.value})
		}
	}

	if req.Header.Get("X-Requested-With") != "" || strings.Contains(req.Header.Get("Accept"), "application/json") {
		setDefault("Accept", "application/json, text/javascript, */*; q=0.01")
		setDefault("Sec-Fetch-Dest", "empty")
		setDefault("Sec-Fetch-Mode", "cors")
		setDefault("Sec-Fetch-Site", "same-origin")
		return
	}
	setDefault("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,image/jxl,image/avif,image/webp,image/apng,*/*;q=0.8,application/signed-exchange;v=b3;q=0.7")
	setDefault("Priority", "u=0, i")
	setDefault("Sec-Fetch-Dest", "document")
	setDefault("Sec-Fetch-Mode", "navigate")
	setDefault("Sec-Fetch-Site", "none")
	setDefault("Upgrade-Insecure-Requests", "1")
	if req.Method == http.MethodGet {
		setDefault("Sec-Fetch-User", "?1")
	}
}

// Get issues a GET and returns the response if the status is 2xx.
// The caller must close the body.
func (c *Client) Get(ctx context.Context, rawURL string, hdr http.Header) (*http.Response, error) {
	resp, err := c.send(ctx, http.MethodGet, rawURL, hdr)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		defer resp.Body.Close()
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, &StatusError{URL: rawURL, StatusCode: resp.StatusCode, Body: strings.TrimSpace(string(snippet))}
	}
	return resp, nil
}

// GetJSON fetches rawURL and decodes the JSON body into out. A web page in
// place of the JSON — a bot protection's, which a proxy may get past — is
// asked of the proxies (retryContent).
func (c *Client) GetJSON(ctx context.Context, rawURL string, hdr http.Header, out any) error {
	if hdr == nil {
		hdr = http.Header{}
	}
	if hdr.Get("Accept") == "" {
		hdr.Set("Accept", "application/json")
	}
	_, page, err := c.getJSON(ctx, rawURL, hdr, out)
	if err == nil || !page {
		return err
	}
	return c.retryContent(ctx, rawURL, "a page in place of JSON", err, func(ctx context.Context) (string, error) {
		via, page, err := c.getJSON(ctx, rawURL, hdr, out)
		if err != nil && !page {
			via = "" // JSON that is wrong, not a page in its place: no proxy gets past that
		}
		return via, err
	})
}

// getJSON is one try of GetJSON: who delivered the body, if a proxy did,
// and whether it was a page in place of JSON.
func (c *Client) getJSON(ctx context.Context, rawURL string, hdr http.Header, out any) (via string, page bool, err error) {
	f, err := c.read(ctx, rawURL, hdr)
	if err != nil {
		return "", false, err
	}
	if err := decodeInto(f.body, out); err != nil {
		page := isHTML(f.body)
		if page {
			c.rejectVia(rawURL, f.via)
		}
		return f.via, page, fmt.Errorf("decode %s: %w", rawURL, err)
	}
	// only a body that decoded is worth keeping
	c.keep(ctx, f)
	return f.via, false, nil
}

// contentTries bounds how many proxies a read whose content is rejected is
// tried on.
const contentTries = 3

// retryContent asks the proxies for a read whose content was not what was
// asked for (first, the error of the try before): once, and again for as
// long as it was a proxy that delivered the rejected content and another
// can serve the host — up to contentTries. Content rejected from upstream
// or the cache, or no proxy left, ends it with first.
func (c *Client) retryContent(ctx context.Context, rawURL, reason string, first error, try func(context.Context) (string, error)) error {
	if relayNow(ctx) || ctx.Err() != nil {
		return first
	}
	r := c.relayer()
	if r == nil || !r.Allows(http.MethodGet, rawURL) {
		return first
	}
	for range contentTries {
		via, err := try(withRelayNow(ctx))
		if err == nil {
			c.markRelayed(hostOf(rawURL), reason)
			return nil
		}
		if via == "" || ctx.Err() != nil || !r.Available(rawURL) {
			break
		}
	}
	return first
}

// decodeInto decodes body into out all or nothing: into a fresh value of
// out's type, put in out once it decoded. A body that fails part way leaves
// out as it was, for the next try to decode into — json.Unmarshal fills in
// fields as it goes.
func decodeInto(body []byte, out any) error {
	v := reflect.ValueOf(out)
	if v.Kind() != reflect.Pointer || v.IsNil() {
		return json.Unmarshal(body, out) // its own error
	}
	fresh := reflect.New(v.Elem().Type())
	if err := json.Unmarshal(body, fresh.Interface()); err != nil {
		return err
	}
	v.Elem().Set(fresh.Elem())
	return nil
}

// isHTML reports a body that is a web page.
func isHTML(body []byte) bool {
	b := bytes.TrimSpace(body)
	return len(b) > 0 && b[0] == '<'
}

// responseKey is what a request's body is kept under: the URL and the headers
// that change what the server answers with. A fragment never reaches the
// server, so it is no part of it. A request carrying credentials is not kept,
// and neither is the token that credentials are made from: both expire on
// their own schedule, not the cache's.
func (c *Client) responseKey(rawURL string, hdr http.Header) string {
	if c.responses == nil || hdr.Get("Authorization") != "" || strings.Contains(rawURL, "/tokens/") {
		return ""
	}
	if i := strings.IndexByte(rawURL, '#'); i >= 0 {
		rawURL = rawURL[:i]
	}
	return "GET " + rawURL + "\n" + hdr.Get("Accept") + "\n" + hdr.Get("X-Requested-With") + "\n" + hdr.Get("Accept-Language")
}

// XHRHeader mimics the site's AJAX requests; wol's bc/pc/dt endpoints return
// JSON instead of HTML when these headers are present.
func XHRHeader() http.Header {
	h := http.Header{}
	h.Set("X-Requested-With", "XMLHttpRequest")
	h.Set("Accept", "application/json, text/javascript, */*; q=0.01")
	return h
}

// GetHTML fetches rawURL and parses the body as an HTML document.
func (c *Client) GetHTML(ctx context.Context, rawURL string) (*goquery.Document, error) {
	f, err := c.read(ctx, rawURL, http.Header{})
	if err != nil {
		return nil, err
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(f.body))
	if err != nil {
		return nil, fmt.Errorf("parse HTML %s: %w", rawURL, err)
	}
	c.keep(ctx, f)
	return doc, nil
}

// GetHTMLChecked fetches rawURL like GetHTML, but keeps a new body in the
// cache only once check accepts the page. A site behind bot management can
// answer 200 with a page of its own in place of the one asked for; kept, it
// would be served for as long as the cache holds it, after the site has
// long let the reader through again.
func (c *Client) GetHTMLChecked(ctx context.Context, rawURL string, check func(*goquery.Document) error) (*goquery.Document, error) {
	doc, _, err := c.getHTMLChecked(ctx, rawURL, check)
	// not the page asked for, though upstream answered: a challenge too
	// new to tell, or a page its protection made up; a proxy may get the
	// real one
	if err == nil {
		return doc, nil
	}
	var se *StatusError
	if errors.As(err, &se) && se.StatusCode == http.StatusNotFound {
		return doc, err
	}
	var rdoc *goquery.Document
	err = c.retryContent(ctx, rawURL, "not the page asked for", err, func(ctx context.Context) (string, error) {
		d, via, err := c.getHTMLChecked(ctx, rawURL, check)
		rdoc = d
		return via, err
	})
	if err != nil {
		return doc, err
	}
	return rdoc, nil
}

// getHTMLChecked is one try of GetHTMLChecked, and the proxy that delivered
// what it read, if one did: rejected, it is counted against that proxy.
func (c *Client) getHTMLChecked(ctx context.Context, rawURL string, check func(*goquery.Document) error) (*goquery.Document, string, error) {
	f, err := c.read(ctx, rawURL, http.Header{})
	if err != nil {
		return nil, "", err
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(f.body))
	if err != nil {
		return nil, f.via, fmt.Errorf("parse HTML %s: %w", rawURL, err)
	}
	if err := check(doc); err != nil {
		// not the page: the proxy that gave it, if one did, is not asked
		// for its host again for a while
		c.rejectVia(rawURL, f.via)
		// nor is one kept before used again
		if f.id != "" && !f.pending {
			c.responses.removeEntry(f.id)
		}
		return nil, f.via, err
	}
	c.keep(ctx, f)
	return doc, f.via, nil
}

// GetText fetches rawURL and returns the body as a string.
func (c *Client) GetText(ctx context.Context, rawURL string, hdr http.Header) (string, error) {
	if hdr == nil {
		hdr = http.Header{}
	}
	f, err := c.read(ctx, rawURL, hdr)
	if err != nil {
		return "", err
	}
	c.keep(ctx, f)
	return string(f.body), nil
}

type StatusError struct {
	URL        string
	StatusCode int
	Body       string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("GET %s: HTTP %d", e.URL, e.StatusCode)
}
