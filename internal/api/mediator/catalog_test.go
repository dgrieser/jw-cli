package mediator

import (
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/dgrieser/jw-cli/internal/httpx"
	"github.com/dgrieser/jw-cli/internal/model"
)

// testCatalog is a media catalog as app.jw-cdn.org serves it, cut down: one
// record a line, gzipped, naming media by their keys in its language. Audio has a category the mediator lists
// (KingdomMelodies) and one it lists nowhere (DramaticBibleReadings); the top
// has one the mediator does not have at all (LatestAudioVideo).
const testCatalog = `{"type":"catalogSchemaVersion","o":1}
{"type":"language","o":{"code":"E","locale":"en"}}
{"type":"category","o":{"key":"Audio","type":"container","name":"Audio","images":{},"subcategories":[{"key":"KingdomMelodies","type":"ondemand","name":"Kingdom Melodies","images":{},"media":["pub-iam-1_E_1_AUDIO"]},{"key":"DramaticBibleReadings","type":"ondemand","name":"Dramatic Bible Readings","images":{},"media":["pub-dwj_E_1_AUDIO"]}]}}
{"type":"category","o":{"key":"LatestAudioVideo","type":"ondemand","name":"Latest","images":{},"media":["pub-dwj_E_1_AUDIO","pub-gone_E_1_AUDIO"]}}
{"type":"media-item","o":{"languageAgnosticNaturalKey":"pub-dwj_1_AUDIO","naturalKey":"pub-dwj_E_1_AUDIO","title":"David Waited on Jehovah"}}
{"type":"media-item","o":{"languageAgnosticNaturalKey":"pub-iam-1_1_AUDIO","naturalKey":"pub-iam-1_E_1_AUDIO","title":"Melody"}}
`

func gzipped(t *testing.T, s string) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := gzip.NewWriter(&b)
	if _, err := zw.Write([]byte(s)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// catalogServer is a mediator that lists Audio with KingdomMelodies alone,
// answers for DramaticBibleReadings by its key, has no LatestAudioVideo, and
// a media catalog that names all three.
func catalogServer(t *testing.T, withCatalog bool) *Client {
	t.Helper()
	mux := http.NewServeMux()
	writeJSON := func(w http.ResponseWriter, s string) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(s))
	}
	mux.HandleFunc("/apis/mediator/v1/categories/E", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("clientType") != "jwl" {
			t.Errorf("root asked as %q, want the JW Library client", r.URL.Query().Get("clientType"))
		}
		writeJSON(w, `{"categories":[{"key":"Audio","name":"Audio","type":"container"}]}`)
	})
	mux.HandleFunc("/apis/mediator/v1/categories/E/Audio", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"category":{"key":"Audio","name":"Audio","type":"container","subcategories":[
			{"key":"KingdomMelodies","name":"Kingdom Melodies","type":"ondemand","media":[{"languageAgnosticNaturalKey":"pub-iam-1_1_AUDIO","title":"Melody"}]}]}}`)
	})
	mux.HandleFunc("/apis/mediator/v1/categories/E/DramaticBibleReadings", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"category":{"key":"DramaticBibleReadings","name":"Dramatic Bible Readings","type":"ondemand",
			"parentCategory":{"key":"Audio","name":"Audio"},
			"media":[{"languageAgnosticNaturalKey":"pub-dwj_1_AUDIO","title":"David Waited on Jehovah"}]},"pagination":{"totalCount":1}}`)
	})
	mux.HandleFunc("/apis/mediator/v1/categories/E/LatestAudioVideo", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`[{"title":"Not Found","status":404}]`))
	})
	mux.HandleFunc("/apis/mediator/v1/media-items/E/pub-dwj_1_AUDIO", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"media":[{"languageAgnosticNaturalKey":"pub-dwj_1_AUDIO","type":"audio","title":"David Waited on Jehovah"}]}`)
	})
	mux.HandleFunc("/apis/mediator/v1/media-items/E/pub-gone_1_AUDIO", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"media":[]}`)
	})
	if withCatalog {
		body := gzipped(t, testCatalog)
		mux.HandleFunc("/catalogs/media/E.json.gz", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/gzip")
			w.Write(body)
		})
	}
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	hc := httpx.New(httpx.WithBaseURLs(httpx.BaseURLs{CDN: srv.URL, JWOrg: srv.URL, WOL: srv.URL, App: srv.URL}))
	return New(hc)
}

func keys(cats []model.Category) []string {
	var out []string
	for _, c := range cats {
		out = append(out, c.Key)
	}
	return out
}

// A category the mediator lists under no parent is found through the media
// catalog, and comes as a listed one does: after them, with its media.
func TestCategoryAddsWhatOnlyTheCatalogNames(t *testing.T) {
	c := catalogServer(t, true)
	cat, err := c.Category(context.Background(), "E", "Audio", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := keys(cat.Subcategories), []string{"KingdomMelodies", "DramaticBibleReadings"}; !slices.Equal(got, want) {
		t.Fatalf("subcategories %v, want %v", got, want)
	}
	dbr := cat.Subcategories[1]
	if dbr.Name != "Dramatic Bible Readings" || len(dbr.Media) != 1 || dbr.Media[0].LANK != "pub-dwj_1_AUDIO" {
		t.Errorf("unlisted subcategory not read with its media: %+v", dbr)
	}
}

// The top of the tree gains the catalog's own top categories, and one the
// mediator does not have is made of the catalog's list of its media, each
// read from the mediator; a medium it does not have either is left out.
func TestRootAddsCatalogCategoryTheMediatorLacks(t *testing.T) {
	c := catalogServer(t, true)
	cats, err := c.RootCategories(context.Background(), "E")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := keys(cats), []string{"Audio", "LatestAudioVideo"}; !slices.Equal(got, want) {
		t.Fatalf("root %v, want %v", got, want)
	}
	latest, err := c.Category(context.Background(), "E", "LatestAudioVideo", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if latest.Name != "Latest" || latest.Total != 2 || len(latest.Media) != 1 || latest.Media[0].Title != "David Waited on Jehovah" {
		t.Errorf("category made of the catalog: %+v", latest)
	}
	info, err := c.CategoryInfo(context.Background(), "E", "LatestAudioVideo")
	if err != nil || info.Name != "Latest" {
		t.Errorf("CategoryInfo = %+v, %v", info, err)
	}
	sub, err := c.CategoryInfo(context.Background(), "E", "DramaticBibleReadings")
	if err != nil || sub.Parent == nil || sub.Parent.Key != "Audio" {
		t.Errorf("CategoryInfo of an unlisted category = %+v, %v", sub, err)
	}
}

// Without a catalog the tree is the mediator's, and a category neither has is
// not found.
func TestCategoryWithoutCatalog(t *testing.T) {
	c := catalogServer(t, false)
	cat, err := c.Category(context.Background(), "E", "Audio", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := keys(cat.Subcategories); !slices.Equal(got, []string{"KingdomMelodies"}) {
		t.Errorf("subcategories %v, want the listed one alone", got)
	}
	if _, err := c.Category(context.Background(), "E", "LatestAudioVideo", 0, 0); !isNotFound(err) {
		t.Errorf("a category nobody has: err = %v, want not found", err)
	}
}

func TestParseCatalog(t *testing.T) {
	idx, err := parseCatalog(gzipped(t, testCatalog))
	if err != nil {
		t.Fatal(err)
	}
	if got := idx.Children[""]; !slices.Equal(got, []string{"Audio", "LatestAudioVideo"}) {
		t.Errorf("top categories %v", got)
	}
	if dbr := idx.Categories["DramaticBibleReadings"]; dbr.Parent != "Audio" || !slices.Equal(dbr.Media, []string{"pub-dwj_1_AUDIO"}) {
		t.Errorf("DramaticBibleReadings = %+v", dbr)
	}
	// not gzipped is read as is
	if plain, err := parseCatalog([]byte(testCatalog)); err != nil || len(plain.Categories) != len(idx.Categories) {
		t.Errorf("plain catalog: %d categories, %v", len(plain.Categories), err)
	}
	if _, err := parseCatalog([]byte(strings.Repeat("x", 10))); err == nil {
		t.Error("a catalog without categories was taken")
	}
}
