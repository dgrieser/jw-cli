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

// What is new lists the recordings with audio descriptions too, marked, so
// jw.org's row of the latest videos can leave them out.
func TestRecentMediaMarksDescribed(t *testing.T) {
	mux := http.NewServeMux()
	serve := func(path, body string) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, body)
		})
	}
	serve("/apis/mediator/v1/categories/E", `{"categories":[{"key":"VideoOnDemand","type":"container"},{"key":"Audio","type":"container"}]}`)
	serve("/apis/mediator/v1/categories/E/VideoOnDemand", `{"category":{"key":"VideoOnDemand","type":"container","subcategories":[
		{"key":"SeriesGoodNews","type":"ondemand","media":[{"languageAgnosticNaturalKey":"pub-gnj_4_VIDEO","type":"video","title":"Episode 4","firstPublished":"2026-12-01T00:00:00Z"}]},
		{"key":"VODAudioDescriptions","type":"container"}]}}`)
	serve("/apis/mediator/v1/categories/E/VODAudioDescriptions", `{"category":{"key":"VODAudioDescriptions","type":"container","subcategories":[
		{"key":"SeriesGoodNewsAD","type":"ondemand","media":[{"languageAgnosticNaturalKey":"pub-gnj_504_VIDEO","type":"video","title":"Episode 4 (With Audio Descriptions)","firstPublished":"2026-12-01T00:00:00Z"}]}]}}`)
	serve("/apis/mediator/v1/categories/E/Audio", `{"category":{"key":"Audio","type":"container","subcategories":[
		{"key":"2026ConventionADAudio","type":"ondemand","media":[{"languageAgnosticNaturalKey":"pub-co-r26_50_AUDIO","type":"audio","title":"Session (With Audio Descriptions)","firstPublished":"2026-12-02T00:00:00Z"}]}]}}`)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	s := New(httpx.New(httpx.WithBaseURLs(httpx.BaseURLs{CDN: srv.URL, JWOrg: srv.URL, WOL: srv.URL})), httpx.OpenCacheAt(t.TempDir()))
	media, err := s.RecentMedia(context.Background(), "E", time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	described := map[string]bool{}
	for _, m := range media {
		described[m.LANK] = m.Described
	}
	want := map[string]bool{"pub-gnj_4_VIDEO": false, "pub-gnj_504_VIDEO": true, "pub-co-r26_50_AUDIO": true}
	if len(described) != len(want) {
		t.Fatalf("recent %v, want %v", described, want)
	}
	for k, v := range want {
		if d, ok := described[k]; !ok || d != v {
			t.Errorf("%s: found %v, described %v; want described %v", k, ok, d, v)
		}
	}
	// what is new lists the described session, whose original is not new,
	// and the episode once: its described copy comes with it
	if got := lanks(MergeRecent(nil, media)); !slices.Equal(got, []string{"pub-co-r26_50_AUDIO", "pub-gnj_4_VIDEO"}) {
		t.Errorf("what is new %v, want the described session and the episode", got)
	}
	if got := lanks(MergeRecent(nil, Undescribed(media))); !slices.Equal(got, []string{"pub-gnj_4_VIDEO"}) {
		t.Errorf("latest videos row %v, want the plain episode alone", got)
	}
}

func TestMergeRecentDescribedReleasedLater(t *testing.T) {
	media := []model.MediaItem{
		{LANK: "pub-a_1_VIDEO", Title: "Episode 1", FirstPublished: "2026-01-05T00:00:00Z"},
		{LANK: "pub-a_501_VIDEO", Title: "Episode 1  (With Audio Descriptions)", FirstPublished: "2026-01-06T00:00:00Z", Described: true},
		{LANK: "pub-b_1_VIDEO", Title: "Episode 2", FirstPublished: "2026-01-05T00:00:00Z"},
		{LANK: "pub-b_501_VIDEO", Title: "Episode 2 (With Audio Descriptions)", FirstPublished: "2026-06-01T00:00:00Z", Described: true},
	}
	// released with its original the copy is left out, months later not
	want := []string{"pub-b_501_VIDEO", "pub-a_1_VIDEO", "pub-b_1_VIDEO"}
	if got := lanks(MergeRecent(nil, media)); !slices.Equal(got, want) {
		t.Errorf("what is new %v, want %v", got, want)
	}
}
