package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// libraryMux serves the publication tree: the categories, the books, a
// publication whose contents are split over tabs, and one article of it.
func libraryMux(t *testing.T) *http.ServeMux {
	mux := articleMux(t)
	mux.HandleFunc("/en/wol/library/r1/lp-e", wolFixture(t, "library_en.html"))
	mux.HandleFunc("/en/wol/library/r1/lp-e/all-publications/books", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`<html><body><article id="article"><h1><a class="backNav" href="/en/wol/library/r1/lp-e/all-publications">Books</a></h1>
		<ul class="directory">
		  <li class="row card"><a class="cardContainer" href="/en/wol/publication/r1/lp-e/lff">
		    <div class="cardLine1">Enjoy Life Forever! (lff)</div></a></li>
		  <li class="row card"><a class="cardContainer" href="/en/wol/d/r1/lp-e/2024360">
		    <div class="cardLine1">Caleb—He Fought Loyally</div></a></li>
		</ul></article></body></html>`))
	})
	mux.HandleFunc("/en/wol/publication/r1/lp-e/lff", wolFixture(t, "publication_lff.html"))
	return mux
}

type libraryRows struct {
	Items []struct {
		Kind    string `json:"kind"`
		Title   string `json:"title"`
		Context string `json:"context"`
		DocID   int    `json:"docid"`
		Command string `json:"command"`
	} `json:"items"`
}

// The tree is walked by path, address or number, and every row names the
// command that opens it.
func TestLibraryCommand(t *testing.T) {
	out, err := runCmd(t, libraryMux(t), "library", "-l", "en", "--no-color")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Books — all-publications/books") {
		t.Errorf("the categories lack the books:\n%s", out)
	}
	out, err = runCmd(t, libraryMux(t), "library", "all-publications/books", "-l", "en", "-o", "json")
	if err != nil {
		t.Fatal(err)
	}
	var rows libraryRows
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("%v:\n%s", err, out)
	}
	if len(rows.Items) != 2 || rows.Items[0].Command != "jw library lff" || rows.Items[1].Command != "jw article 2024360" {
		t.Errorf("rows %+v", rows.Items)
	}
	out, err = runCmd(t, libraryMux(t), "library", "lff", "-l", "en", "-o", "json")
	if err != nil {
		t.Fatal(err)
	}
	rows = libraryRows{}
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatal(err)
	}
	var tabs, docs int
	for _, r := range rows.Items {
		switch {
		case r.Kind == "publication" && strings.HasPrefix(r.Command, "jw library lff/"):
			tabs++
		case r.Kind == "article" && r.DocID != 0 && r.Command != "":
			docs++
		}
	}
	if tabs == 0 || docs == 0 {
		t.Errorf("lff: %d parts, %d articles:\n%s", tabs, docs, out)
	}
}

// A category of the last listing is opened by its number, an article's
// pictures are listed with jw show <n> --images.
func TestLibraryByIndex(t *testing.T) {
	upstream := httptest.NewServer(libraryMux(t))
	t.Cleanup(upstream.Close)
	cache := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		out, err := runLocalCmd(t, upstream.URL, append([]string{"--cache-dir", cache, "-l", "en", "--no-color"}, args...)...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		return out
	}
	run("library", upstream.URL+"/en/wol/library/r1/lp-e/all-publications/books")
	if out := run("show", "2", "--image-meta"); !strings.Contains(out, "Caleb in Hebron") || !strings.Contains(out, "In the text: ") {
		t.Errorf("pictures of article 2:\n%s", out)
	}
	run("library", "all-publications/books")
	if out := run("library", "1"); !strings.Contains(out, "Enjoy Life Forever") {
		t.Errorf("publication 1:\n%s", out)
	}
	run("library", "all-publications/books")
	if _, err := runLocalCmd(t, upstream.URL, "--cache-dir", cache, "-l", "en", "library", "2"); err == nil || !strings.Contains(err.Error(), "jw show 2") {
		t.Errorf("an article opened as a category: %v", err)
	}
	if _, err := runLocalCmd(t, upstream.URL, "--cache-dir", cache, "-l", "en", "show", "1"); err == nil || !strings.Contains(err.Error(), "jw library lff") {
		t.Errorf("a publication read as an article: %v", err)
	}
}

func TestShellQuote(t *testing.T) {
	for in, want := range map[string]string{
		"lff/21":     "lff/21",
		"":           "''",
		"a b":        "'a b'",
		"it's":       `'it'\''s'`,
		"https://x/": "https://x/",
	} {
		if got := shellQuote(in); got != want {
			t.Errorf("shellQuote(%q) = %s, want %s", in, got, want)
		}
	}
}
