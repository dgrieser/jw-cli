package server_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// siteMux answers jw.org's English sitemap, and the wol library for the
// publications' start page.
func siteMux(t *testing.T) *http.ServeMux {
	mux := libraryMux(t)
	mux.HandleFunc("/en/sitemap.xml", func(w http.ResponseWriter, r *http.Request) {
		b, err := os.ReadFile(filepath.Join("..", "api", "jworg", "testdata", "sitemap.xml"))
		if err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "application/xml")
		w.Write(b)
	})
	return mux
}

// The publications' start page leads into jw.org's own pages after wol's
// categories; a section lists its sections, then its pages, each opening in
// the reader, under a trail back up.
func TestUIPubSite(t *testing.T) {
	srv := newTestServer(t, siteMux(t))
	_, body := get(t, srv, "/pub?lang=en")
	if !strings.Contains(body, `href="/pub/site?lang=en">jw.org</a>`) {
		t.Errorf("the start page does not lead into jw.org's pages:\n%s", body)
	}
	resp, body := get(t, srv, "/pub/site?lang=en")
	if resp.StatusCode != 200 {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	for _, want := range []string{
		`href="/pub/site/news?lang=en">News <span class="sub">4 pages</span>`,
		`href="/pub/site/medical-library?lang=en">Medical Library`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("top of the site lacks %s:\n%s", want, body)
		}
	}
	resp, body = get(t, srv, "/pub/site/news/region/albania?lang=en")
	if resp.StatusCode != 200 {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	for _, want := range []string{
		`<h1>Albania</h1>`,
		`href="/pub/site/news/region?lang=en">Region</a>`,
		`/article?lang=en&amp;target=`,
		`<span class="label">2026-11-17</span><span class="title">Preaching the Good News for 100 Years in Albania</span>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the Albania page lacks %s:\n%s", want, body)
		}
	}
	// a path the site has not leads back to the top
	if resp, _ := get(t, srv, "/pub/site/nowhere?lang=en"); resp.StatusCode != http.StatusSeeOther {
		t.Errorf("unknown path: status %d, want a redirect", resp.StatusCode)
	}
}

func TestAPIPubSite(t *testing.T) {
	srv := newTestServer(t, siteMux(t))
	resp, body := get(t, srv, "/api/v1/pub/site/news?lang=en")
	if resp.StatusCode != 200 {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	var page struct {
		Path     string `json:"path"`
		Sections []struct {
			Path  string `json:"path"`
			Pages int    `json:"pages"`
		} `json:"sections"`
	}
	if err := json.Unmarshal([]byte(body), &page); err != nil {
		t.Fatal(err)
	}
	if page.Path != "news" || len(page.Sections) != 1 || page.Sections[0].Path != "news/region" || page.Sections[0].Pages != 3 {
		t.Errorf("news = %+v", page)
	}
	if resp, _ := get(t, srv, "/api/v1/pub/site/nowhere?lang=en"); resp.StatusCode != http.StatusNotFound {
		t.Errorf("unknown path: status %d, want 404", resp.StatusCode)
	}
}
