package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/dgrieser/jw-cli/internal/httpx"
	"github.com/dgrieser/jw-cli/internal/model"
)

func mediaRootService(t *testing.T) *Service {
	t.Helper()
	mux := http.NewServeMux()
	cat := func(key, media string) {
		mux.HandleFunc("/apis/mediator/v1/categories/E/"+key, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"category":{"key":%q,"name":"Featured","type":"ondemand","media":[%s]}}`, key, media)
		})
	}
	item := func(lank string) string {
		return fmt.Sprintf(`{"languageAgnosticNaturalKey":%q,"type":"video","title":%q}`, lank, lank)
	}
	mux.HandleFunc("/apis/mediator/v1/categories/E", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"categories":[
			{"key":"AllVideos","name":"All Videos","type":"ondemand"},
			{"key":"VideoOnDemand","name":"Video Categories","type":"container"},
			{"key":"FeaturedLibraryLanding","name":"Featured","type":"ondemand"},
			{"key":"FeaturedSetTopBoxes","name":"Featured","type":"ondemand"},
			{"key":"Satellite","name":"Satellite","type":"ondemand"},
			{"key":"MidweekMeeting","name":"Midweek Meeting Videos","type":"ondemand"}]}`)
	})
	cat("FeaturedLibraryLanding", item("a")+","+item("b"))
	cat("FeaturedSetTopBoxes", item("b")+","+item("only-here"))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	hc := httpx.New(httpx.WithBaseURLs(httpx.BaseURLs{CDN: srv.URL, JWOrg: srv.URL, WOL: srv.URL}))
	return New(hc, httpx.OpenCacheAt(t.TempDir()))
}

func catKeys(cats []model.Category) []string {
	var out []string
	for _, c := range cats {
		out = append(out, c.Key)
	}
	return out
}

// The top leaves out the categories whose media are all elsewhere, and the
// set-top boxes' featured videos, which Featured carries.
func TestRootCategories(t *testing.T) {
	s := mediaRootService(t)
	cats, err := s.RootCategories(context.Background(), "E")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := catKeys(cats), []string{"VideoOnDemand", "FeaturedLibraryLanding", "Satellite"}; !slices.Equal(got, want) {
		t.Errorf("root %v, want %v", got, want)
	}
}

// Featured lists the set-top boxes' featured videos it does not have after
// its own, and pages over all of them.
func TestFeaturedMergesSetTopBoxes(t *testing.T) {
	s := mediaRootService(t)
	cat, err := s.Category(context.Background(), "E", FeaturedCategory, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := lanks(cat.Media), []string{"a", "b", "only-here"}; !slices.Equal(got, want) || cat.Total != 3 {
		t.Errorf("featured %v (total %d), want %v", got, cat.Total, want)
	}
	page, err := s.Category(context.Background(), "E", FeaturedCategory, 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	if got := lanks(page.Media); !slices.Equal(got, []string{"only-here"}) || page.Total != 3 {
		t.Errorf("page %v (total %d)", got, page.Total)
	}
}

// What is new is found under every top category, not only below Video
// Categories and Audio: a top category may hold media no other has.
func TestRecentMediaWalksEveryRoot(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/apis/mediator/v1/categories/E", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"categories":[{"key":"VideoOnDemand","type":"container"},{"key":"Other","type":"ondemand"}]}`)
	})
	mux.HandleFunc("/apis/mediator/v1/categories/E/VideoOnDemand", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"category":{"key":"VideoOnDemand","type":"container","subcategories":[
			{"key":"Sub","type":"ondemand","media":[{"languageAgnosticNaturalKey":"in-tree","firstPublished":"2026-12-01T00:00:00Z"}]}]}}`)
	})
	mux.HandleFunc("/apis/mediator/v1/categories/E/Other", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"category":{"key":"Other","type":"ondemand","media":[
			{"languageAgnosticNaturalKey":"only-other","firstPublished":"2026-12-02T00:00:00Z"},
			{"languageAgnosticNaturalKey":"old","firstPublished":"2020-01-01T00:00:00Z"}]}}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	s := New(httpx.New(httpx.WithBaseURLs(httpx.BaseURLs{CDN: srv.URL, JWOrg: srv.URL, WOL: srv.URL})), httpx.OpenCacheAt(t.TempDir()))
	media, err := s.RecentMedia(context.Background(), "E", time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := lanks(media), []string{"only-other", "in-tree"}; !slices.Equal(got, want) {
		t.Errorf("recent %v, want %v", got, want)
	}
}
