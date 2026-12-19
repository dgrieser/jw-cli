package jworg

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"testing"

	"github.com/dgrieser/jw-cli/internal/api/pubmedia"
	"github.com/dgrieser/jw-cli/internal/httpx"
)

func siteClient(t *testing.T) *Client {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/en/sitemap.xml", func(w http.ResponseWriter, r *http.Request) {
		b, err := os.ReadFile("testdata/sitemap.xml")
		if err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "application/xml")
		w.Write(b)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return New(httpx.New(httpx.WithBaseURLs(httpx.BaseURLs{CDN: srv.URL, JWOrg: srv.URL, WOL: srv.URL})))
}

func paths(links []SiteLink) []string {
	var out []string
	for _, l := range links {
		out = append(out, l.Path)
	}
	return out
}

// The top of the tree is its sections in the order of their titles, each
// counting the pages below it, all levels down; another language's addresses
// are not in it.
func TestSiteTop(t *testing.T) {
	c := siteClient(t)
	top, err := c.Site(context.Background(), "en", "")
	if err != nil {
		t.Fatal(err)
	}
	if top.Title != "jw.org" || top.Parent != nil {
		t.Errorf("top = %+v", top.SiteLink)
	}
	if got, want := paths(top.Sections), []string{"medical-library", "news", "online-help"}; !slices.Equal(got, want) {
		t.Fatalf("sections %v, want %v", got, want)
	}
	if ml := top.Sections[0]; ml.Pages != 3 || ml.Title != "Medical Library" || ml.URL != c.hc.Base.JWOrg+"/en/medical-library/" {
		t.Errorf("medical library = %+v", ml)
	}
	// a page the sitemap does not list, but others are below, is a section
	ml, err := c.Site(context.Background(), "en", "medical-library")
	if err != nil {
		t.Fatal(err)
	}
	if got := paths(ml.Sections); !slices.Equal(got, []string{"medical-library/bloodless-cost-effectiveness"}) {
		t.Errorf("medical library sections %v", got)
	}
	if got := paths(ml.Links); !slices.Equal(got, []string{"medical-library/videos"}) {
		t.Errorf("medical library pages %v", got)
	}
}

// Pages changed on different days are listed newest first, titled after
// their addresses; pages changed together in the order of their titles.
func TestSitePages(t *testing.T) {
	c := siteClient(t)
	al, err := c.Site(context.Background(), "en", "/news/region/albania/")
	if err != nil {
		t.Fatal(err)
	}
	if al.Parent == nil || al.Parent.Path != "news/region" || al.Parent.Title != "Region" {
		t.Errorf("parent = %+v", al.Parent)
	}
	if len(al.Links) != 2 || al.Links[0].Title != "Preaching the Good News for 100 Years in Albania" || al.Links[1].Title != "Major Earthquake Strikes Albania" {
		t.Errorf("news pages %+v", al.Links)
	}
	help, err := c.Site(context.Background(), "en", "online-help")
	if err != nil {
		t.Fatal(err)
	}
	if got := paths(help.Links); !slices.Equal(got, []string{"online-help/jw-library", "online-help/using-jw-org"}) {
		t.Errorf("help pages %v", got)
	}
	if _, err := c.Site(context.Background(), "en", "nowhere"); !errors.Is(err, pubmedia.ErrNotFound) {
		t.Errorf("a path the site has not: %v", err)
	}
}

func TestSiteTitle(t *testing.T) {
	for path, want := range map[string]string{
		"":                                     "jw.org",
		"news/region":                          "Region",
		"x/bible-teachings":                    "Bible Teachings",
		"x/nutzungsbedingungen-jw-library":     "Nutzungsbedingungen JW Library",
		"x/jw-broadcasting":                    "JW Broadcasting",
		"x/Major-Earthquake":                   "Major Earthquake",
		"x/Preaching-the-Good-News":            "Preaching the Good News",
		"x/%C3%BCber-uns":                      "Über Uns",
		"x/Truth%E2%80%8C-%E2%80%8DA-Handbook": "Truth A Handbook",
	} {
		if got := SiteTitle(path); got != want {
			t.Errorf("SiteTitle(%q) = %q, want %q", path, got, want)
		}
	}
}
