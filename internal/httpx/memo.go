package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"sync"
	"time"
)

// Memo returns the value derived under key, building it with build only when
// there is none yet or when one of the response bodies it was derived from
// has changed upstream. The bodies build reads through the cache-backed
// getters (GetJSON, GetHTML, GetText) are recorded as its sources; a memo
// whose sources are all within the freshness window costs a file read per
// source and no request, and a stale source costs one HEAD request.
//
// A memo built from nothing the cache tracks — a redirect, a request with
// credentials — is rebuilt once it is older than the freshness window.
//
// When a rebuild fails for any reason but the content being gone (HTTP 404 or
// 410), the last value is returned instead: a page that cannot be read now is
// better shown as it was than not at all, and is not rebuilt again for a
// while. A page said to be gone is asked for once more past the CDN before
// the last value is given up.
//
// Every caller gets a copy of its own: values travel as JSON, as they are kept.
func Memo[T any](ctx context.Context, c *Cache, key string, build func(context.Context) (T, error)) (T, error) {
	var zero T
	if !c.active() {
		return build(ctx)
	}
	// a memo read past the cache is built anew, sharing nothing with the
	// reads that use it
	flightKey, anew := key, refreshFirst(ctx, "memo "+key)
	if anew {
		flightKey += "\x00refresh"
	}
	if hasKept(ctx) {
		flightKey += "\x00kept"
	}
	if InBackground(ctx) {
		flightKey += "\x00bg"
	}
	ch := c.memoFlight.DoChan(flightKey, func() (any, error) {
		// shared by every caller waiting on key, so not cut short by the first
		// one giving up
		return c.memo(context.WithoutCancel(ctx), key, anew, func(ctx context.Context) (any, error) {
			return build(ctx)
		})
	})
	var r memoResult
	select {
	case <-ctx.Done():
		return zero, ctx.Err()
	case res := <-ch:
		if res.Err != nil {
			return zero, res.Err
		}
		r = res.Val.(memoResult)
	}
	// a memo built from other memos depends on what they depend on
	if t := trackerFrom(ctx); t != nil {
		for id, h := range r.deps {
			t.add(id, h)
		}
	}
	var out T
	if err := json.Unmarshal(r.value, &out); err != nil {
		return zero, err
	}
	return out, nil
}

type memoResult struct {
	value json.RawMessage
	deps  map[string]string
}

func (c *Cache) memo(ctx context.Context, key string, anew bool, build func(context.Context) (any, error)) (memoResult, error) {
	old, have := c.loadMemo(key)
	// a rebuild that failed lately would most likely fail again, after
	// waiting on the same unanswering server
	patient := patienceOf(ctx) != nil
	if have && !anew && !patient && time.Now().Unix() < old.Retry {
		return memoResult{old.Value, old.Deps}, nil
	}
	if have && !anew {
		cl := c.client.Load()
		current, stale := c.memoCurrent(ctx, old, cl.later(ctx))
		if current && stale {
			// as it was, while the background asks whether it still is
			c.refreshMemoLater(cl, key, build)
		}
		if current {
			return memoResult{old.Value, old.Deps}, nil
		}
	}
	bctx := ctx
	if have && !anew {
		// the last value stands in for what upstream cannot answer now
		bctx = withKept(ctx)
	}
	tctx, t := withTracker(bctx)
	v, err := build(tctx)
	if err != nil {
		if IsGone(err) {
			c.removeMemo(key)
			return memoResult{}, err
		}
		// a crawl is told, rather than taking the last value for news
		if have && !patient {
			// and is not tried again for a while, by this process or the
			// next
			old.Retry = time.Now().Add(backOffFor).Unix()
			c.saveMemo(key, old)
			return memoResult{old.Value, old.Deps}, nil
		}
		return memoResult{}, err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return memoResult{}, err
	}
	rec := memoRecord{Deps: t.snapshot(), At: time.Now().Unix(), Value: b}
	c.saveMemo(key, rec)
	return memoResult{rec.Value, rec.Deps}, nil
}

// memoCurrent reports whether every source of a memo still has the body it
// was built from, revalidating the stale ones — or, with later, taking them
// as they are and reporting stale, for the background to revalidate.
func (c *Cache) memoCurrent(ctx context.Context, m memoRecord, later bool) (current, stale bool) {
	if len(m.Deps) == 0 {
		age := time.Since(time.Unix(m.At, 0))
		if age < c.fresh {
			return true, false
		}
		return later && age < maxStale, true
	}
	cl := c.client.Load()
	current = c.depsCurrent(ctx, cl, m, later, &stale)
	return current, stale
}

func (c *Cache) depsCurrent(ctx context.Context, cl *Client, m memoRecord, later bool, stale *bool) bool {
	for id, want := range m.Deps {
		e, _, ok := c.loadEntry(id, true)
		if !ok {
			return false // evicted: rebuilding reads it again
		}
		// built from an older edition than the newest seen: rebuilding asks
		// for the body again
		if cl != nil && cl.editions != nil {
			if !e.EdSeen {
				if full, body, ok := c.loadEntry(id, false); ok {
					cl.stamp(&full, body)
					c.saveEntry(id, full, body)
					e = full
				}
			}
			if cl.behind(e) {
				return false
			}
		}
		got := e.Hash
		switch {
		case e.fresh(c.fresh) || cl == nil:
		case later && e.fresh(maxStale):
			*stale = true
		default:
			if got, ok = cl.revalidate(ctx, id, e, want); !ok {
				return false
			}
		}
		if got != want {
			return false
		}
	}
	return true
}

// IsGone reports whether err says the content no longer exists upstream.
func IsGone(err error) bool {
	var se *StatusError
	return errors.As(err, &se) && (se.StatusCode == http.StatusNotFound || se.StatusCode == http.StatusGone)
}

// tracker collects the response bodies a memo is built from.
type tracker struct {
	mu   sync.Mutex
	deps map[string]string
}

type trackerKey struct{}

func withTracker(ctx context.Context) (context.Context, *tracker) {
	t := &tracker{deps: map[string]string{}}
	return context.WithValue(ctx, trackerKey{}, t), t
}

func trackerFrom(ctx context.Context) *tracker {
	t, _ := ctx.Value(trackerKey{}).(*tracker)
	return t
}

func (t *tracker) add(id, hash string) {
	t.mu.Lock()
	t.deps[id] = hash
	t.mu.Unlock()
}

func (t *tracker) snapshot() map[string]string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.deps) == 0 {
		return nil
	}
	return maps.Clone(t.deps)
}

// keptKey marks the context of a request that something kept can stand in
// for: a body being revalidated, or a memo being rebuilt that has a value
// from before. Waiting on upstream is weighed against using that at once (see
// outage.go), and what upstream says against losing it: a body said to be
// gone is asked for once more past the CDN before it is believed.
type keptKey struct{}

func withKept(ctx context.Context) context.Context {
	return context.WithValue(ctx, keptKey{}, true)
}

func hasKept(ctx context.Context) bool {
	kept, _ := ctx.Value(keptKey{}).(bool)
	return kept
}

// record notes a body as a source of the memo being built under ctx, if any.
func record(ctx context.Context, id, hash string) {
	if t := trackerFrom(ctx); t != nil && hash != "" {
		t.add(id, hash)
	}
}
