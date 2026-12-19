package cli

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// siteMux answers jw.org's English sitemap.
func siteMux(t *testing.T) *http.ServeMux {
	mux := languagesMux(t)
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

// The top of jw.org lists its sections with the pages below them; a section
// is opened by its path or its jw.org address, and its pages are numbered for
// jw show and jw open.
func TestSiteCommand(t *testing.T) {
	out, err := runCmd(t, siteMux(t), "site", "-l", "en", "--no-color")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Medical Library — medical-library", "3 pages", "News — news", "Online Help"} {
		if !strings.Contains(out, want) {
			t.Errorf("top of the site lacks %q:\n%s", want, out)
		}
	}
	out, err = runCmd(t, siteMux(t), "site", "news/region/albania", "-l", "en", "--no-color")
	if err != nil {
		t.Fatal(err)
	}
	first := strings.Index(out, "Preaching the Good News")
	second := strings.Index(out, "Major Earthquake Strikes Albania")
	if first < 0 || second < first || !strings.Contains(out, "2026-11-17") {
		t.Errorf("news pages not newest first with their days:\n%s", out)
	}
	if _, err := runCmd(t, siteMux(t), "site", "nowhere", "-l", "en"); err == nil {
		t.Error("a path the site has not was listed")
	}
}

// A section of the last listing is opened by its number; a page is not.
func TestSiteByIndex(t *testing.T) {
	upstream := httptest.NewServer(siteMux(t))
	t.Cleanup(upstream.Close)
	cache := t.TempDir()
	if _, err := runLocalCmd(t, upstream.URL, "--cache-dir", cache, "site", "-l", "en", "--no-color"); err != nil {
		t.Fatal(err)
	}
	out, err := runLocalCmd(t, upstream.URL, "--cache-dir", cache, "site", "2", "-l", "en", "--no-color")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(strings.TrimSpace(out), "News (news)") || !strings.Contains(out, "Region — news/region") {
		t.Errorf("section 2 is not the news:\n%s", out)
	}
	// by its address, then a page of it by number
	if _, err := runLocalCmd(t, upstream.URL, "--cache-dir", cache, "site", upstream.URL+"/en/news/region/albania/", "-l", "en"); err != nil {
		t.Fatal(err)
	}
	if _, err := runLocalCmd(t, upstream.URL, "--cache-dir", cache, "site", "1", "-l", "en"); err == nil || !strings.Contains(err.Error(), "jw show 1") {
		t.Errorf("a page opened as a section: %v", err)
	}
}
