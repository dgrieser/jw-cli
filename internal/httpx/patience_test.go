package httpx

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func testPatience() *Patience {
	return &Patience{Every: time.Microsecond, Pauses: []time.Duration{30 * time.Millisecond}, Waits: []time.Duration{time.Millisecond},
		Tries: 3, ThrottledTries: 5}
}

// A busy host is left alone by every request, however many are under way,
// and one of them tries whether it answers again.
func TestPatienceLeavesAlone(t *testing.T) {
	var asked, early, inFlight, crowd atomic.Int64
	var quiet atomic.Int64 // until when, unix nanoseconds
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer inFlight.Add(-1)
		n := asked.Add(1)
		if now := time.Now().UnixNano(); quiet.Load() > 0 && now < quiet.Load() {
			early.Add(1)
		}
		if at := inFlight.Add(1); n > 4 && n <= 7 && at > 1 {
			crowd.Add(1)
		}
		if n >= 4 && n <= 6 {
			quiet.Store(time.Now().Add(25 * time.Millisecond).UnixNano())
		}
		if n <= 6 {
			time.Sleep(2 * time.Millisecond)
			w.WriteHeader(http.StatusTooManyRequests)
		}
	}))
	defer up.Close()
	p := testPatience()
	var paused atomic.Int64
	p.OnPause = func(string, time.Time, string) { paused.Add(1) }
	c := New(WithBaseURLs(BaseURLs{}))
	ctx := WithPatience(context.Background(), p)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if _, err := c.GetText(ctx, up.URL+"/"+http.StatusText(int(asked.Load())), nil); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if early.Load() > 0 || crowd.Load() > 0 {
		t.Errorf("asked %d times while to be left alone, %d at once when trying again", early.Load(), crowd.Load())
	}
	if n := paused.Load(); n != 3 {
		t.Errorf("left alone %d times, want 3: requests failing together are one failure", n)
	}
}

func TestPatienceGivesUp(t *testing.T) {
	var asked atomic.Int64
	status := http.StatusInternalServerError
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		w.WriteHeader(status)
	}))
	defer up.Close()
	c := New(WithBaseURLs(BaseURLs{}))
	for _, tc := range []struct{ status, tries int }{{500, 3}, {403, 3}, {429, 5}, {404, 1}} {
		status = tc.status
		asked.Store(0)
		_, err := c.GetText(WithPatience(context.Background(), testPatience()), up.URL, nil)
		var se *StatusError
		if !errors.As(err, &se) || se.StatusCode != tc.status || asked.Load() != int64(tc.tries) {
			t.Errorf("HTTP %d: %v after %d tries, want %d", tc.status, err, asked.Load(), tc.tries)
		}
	}
}

// The end of the crawl ends a wait.
func TestPatienceEnds(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "3600")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer up.Close()
	done := make(chan struct{})
	p := testPatience()
	p.Done = done
	time.AfterFunc(50*time.Millisecond, func() { close(done) })
	start := time.Now()
	_, err := New(WithBaseURLs(BaseURLs{})).GetText(WithPatience(context.Background(), p), up.URL, nil)
	if !errors.Is(err, context.Canceled) || time.Since(start) > 5*time.Second {
		t.Errorf("%v after %s", err, time.Since(start))
	}
}

// Requests go at an even pace.
func TestPatiencePace(t *testing.T) {
	p := NewPatience(100, nil)
	start := time.Now()
	for range 6 {
		if err := p.Do(context.Background(), "h", func() Attempt { return Attempt{} }); err != nil {
			t.Fatal(err)
		}
	}
	if took := time.Since(start); took < 50*time.Millisecond {
		t.Errorf("6 requests at 100 a second took %s", took)
	}
}

// Something kept does not pass for an answer in a crawl, which would take it
// for news.
func TestPatienceTellsRatherThanKept(t *testing.T) {
	var down atomic.Bool
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down.Load() {
			w.WriteHeader(500)
			return
		}
		_, _ = w.Write([]byte("old"))
	}))
	defer up.Close()
	cache := Open(t.TempDir(), CacheOptions{Fresh: -1})
	c := New(WithBaseURLs(BaseURLs{}), WithResponseCache(cache))
	read := func(ctx context.Context) (string, error) {
		return Memo(ctx, cache, "m", func(ctx context.Context) (string, error) { return c.GetText(ctx, up.URL, nil) })
	}
	if _, err := read(context.Background()); err != nil {
		t.Fatal(err)
	}
	down.Store(true)
	if got, err := read(WithPatience(context.Background(), testPatience())); err == nil {
		t.Errorf("a crawl was given %q", got)
	}
	if got, err := read(context.Background()); err != nil || got != "old" {
		t.Errorf("a reader was given %q, %v", got, err)
	}
}

// A bot protection's page is not kept in place of the one asked for.
func TestChallengeNotKept(t *testing.T) {
	var blocked atomic.Bool
	blocked.Store(true)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if blocked.Load() {
			_, _ = w.Write([]byte("<html><head><title>Access Denied</title></head></html>"))
			return
		}
		_, _ = w.Write([]byte("<html><body>the page</body></html>"))
	}))
	defer up.Close()
	c := New(WithBaseURLs(BaseURLs{}), WithResponseCache(OpenCacheAt(t.TempDir())))
	var be *BlockedError
	if _, err := c.GetHTML(context.Background(), up.URL); !errors.As(err, &be) {
		t.Errorf("got %v", err)
	}
	blocked.Store(false)
	if _, err := c.GetHTML(context.Background(), up.URL); err != nil {
		t.Error(err)
	}
}

// A fixed page is read once into the archive, whatever the cache does; any
// other is not archived.
func TestArchive(t *testing.T) {
	var asked atomic.Int64
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		_, _ = w.Write([]byte("<html><body>the page</body></html>"))
	}))
	defer up.Close()
	ctx := WithArchive(context.Background(), t.TempDir())
	for range 2 {
		c := New(WithBaseURLs(BaseURLs{}), WithResponseCache(OpenCacheAt(t.TempDir())))
		doc, err := c.GetHTML(Fixed(ctx), up.URL+"/d/1#p2")
		if err != nil || doc.Find("body").Text() != "the page" {
			t.Fatal(err)
		}
	}
	if n := asked.Load(); n != 1 {
		t.Errorf("a fixed page was asked for %d times", n)
	}
	for range 2 {
		c := New(WithBaseURLs(BaseURLs{}), WithResponseCache(OpenCacheAt(t.TempDir())))
		if _, err := c.GetHTML(ctx, up.URL+"/list"); err != nil {
			t.Fatal(err)
		}
	}
	if n := asked.Load(); n != 3 {
		t.Errorf("a listing was archived: %d requests", n)
	}
	// without a cache as well
	for range 2 {
		if _, err := New(WithBaseURLs(BaseURLs{})).GetHTML(Fixed(ctx), up.URL+"/d/2"); err != nil {
			t.Fatal(err)
		}
	}
	if n := asked.Load(); n != 4 {
		t.Errorf("without a cache, a fixed page was not archived: %d requests", n)
	}
}
