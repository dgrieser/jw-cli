package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	pngenc "image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dgrieser/jw-cli/internal/app"
	"github.com/dgrieser/jw-cli/internal/httpx"
	"github.com/dgrieser/jw-cli/internal/model"
	"github.com/dgrieser/jw-cli/internal/results"
)

// Nobody waits half an hour on a test.
func init() {
	newPatience = func(_ float64, done <-chan struct{}) *httpx.Patience {
		return &httpx.Patience{
			Every: time.Microsecond, Pauses: []time.Duration{time.Millisecond, 5 * time.Millisecond},
			Waits: []time.Duration{time.Millisecond}, Tries: 5, ThrottledTries: 10, Done: done,
		}
	}
}

// pictureSite is a library of one category whose pages can be changed and
// made to fail, with every request to it counted.
type pictureSite struct {
	*httptest.Server
	mu   sync.Mutex
	docs []string                                           // the documents the category lists
	own  map[string]string                                  // pages by path
	fail map[string]func(n int, w http.ResponseWriter) bool // answers the n-th request of a path, or not
	hits map[string]int
}

const (
	glossaryPath = "/en/wol/library/r1/lp-e/all-publications/glossary"
	docPath      = "/en/wol/d/r1/lp-e/"
)

func newPictureSite(t *testing.T) *pictureSite {
	s := &pictureSite{docs: []string{"1", "2"}, own: map[string]string{}, fail: map[string]func(int, http.ResponseWriter) bool{}, hits: map[string]int{}}
	mux := languagesMux(t)
	mux.HandleFunc("/en", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`<a href="/en/wol/h/r1/lp-e">home</a>`))
	})
	s.own["/en/wol/library/r1/lp-e"] = `<article id="article"><h1>Library</h1><ul class="directory">
		<li class="row card"><a class="cardContainer" href="` + glossaryPath + `"><div class="cardLine1">Glossary</div></a></li></ul></article>`
	s.article("1", "/img/rahab.jpg")
	s.article("2")
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if r.Method == http.MethodGet {
			s.hits[r.URL.Path]++
		}
		if f := s.fail[r.URL.Path]; f != nil && f(s.hits[r.URL.Path], w) {
			return
		}
		if body, ok := s.own[r.URL.Path]; ok {
			fmt.Fprintf(w, "<html><body>%s</body></html>", body)
			return
		}
		switch {
		case r.URL.Path == glossaryPath:
			fmt.Fprint(w, `<html><body><article id="article"><h1>Glossary</h1><ul class="directory">`)
			for _, d := range s.docs {
				fmt.Fprintf(w, `<li class="row card"><a class="cardContainer" href="%s%s"><div class="cardLine1">Word %s</div></a></li>`, docPath, d, d)
			}
			fmt.Fprint(w, `</ul></article></body></html>`)
		case strings.HasPrefix(r.URL.Path, "/img/"):
			w.Header().Set("Content-Type", "image/jpeg")
			w.Write([]byte("JPEG " + r.URL.Path))
		default:
			mux.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

// article sets a document's page, with these pictures.
func (s *pictureSite) article(id string, pictures ...string) {
	var b strings.Builder
	fmt.Fprintf(&b, `<div id="article"><header><h1>Word %s</h1></header><div class="bodyTxt"><p>Hid the spies. (<a href="/en/wol/bc/r1/lp-e/%s/0/0" class="b">Josh. 2:4</a>)</p>`, id, id)
	for _, p := range pictures {
		fmt.Fprintf(&b, `<figure><img src="%s" alt="Rahab" width="1200" height="675"/><figcaption>Rahab at the window</figcaption></figure>`, p)
	}
	s.own[docPath+id] = b.String() + `</div></div>`
}

func (s *pictureSite) failWith(path string, times, status int, header ...string) {
	s.fail[path] = func(n int, w http.ResponseWriter) bool {
		if n > times {
			return false
		}
		for i := 0; i+1 < len(header); i += 2 {
			w.Header().Set(header[i], header[i+1])
		}
		w.WriteHeader(status)
		return true
	}
}

const always = 1 << 30

func (s *pictureSite) requests(path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hits[path]
}

// crawl is one run of jw pictures library into dir, checking every listing.
func (s *pictureSite) crawl(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	return runLocalCmd(t, s.URL, append([]string{"--cache-ttl", "0", "-l", "en", "pictures", "library", "-d", dir}, args...)...)
}

func (s *pictureSite) mustCrawl(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := s.crawl(t, dir, args...)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return out
}

func wantPicture(t *testing.T, dir, doc, name, from string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "library", "Glossary", doc, name))
	if err != nil || string(b) != "JPEG "+from {
		t.Errorf("picture %s of %s: %q, %v", name, doc, b, err)
	}
}

// jw pictures walks the library down to its articles, downloads each one's
// pictures with their metadata and page into a folder of its own, and a
// second run asks for none of it again.
func TestPicturesCommand(t *testing.T) {
	s, dir := newPictureSite(t), t.TempDir()
	out := s.mustCrawl(t, dir)
	wantPicture(t, dir, "1", "rahab.jpg", "/img/rahab.jpg")
	folder := filepath.Join(dir, "library", "Glossary", "1")
	meta, err := os.ReadFile(filepath.Join(folder, "metadata.json"))
	if err != nil || !strings.Contains(string(meta), "Rahab at the window") || !strings.Contains(string(meta), "Josh. 2:4") ||
		!strings.Contains(string(meta), `"file": "rahab.jpg"`) {
		t.Errorf("metadata (%v):\n%s", err, meta)
	}
	if pages, _ := filepath.Glob(filepath.Join(folder, "pages", "1-*.gz")); len(pages) != 1 {
		t.Errorf("the article's page is not kept: %v", pages)
	}
	if _, err := os.Stat(filepath.Join(dir, "library", "Glossary", "2")); !os.IsNotExist(err) {
		t.Errorf("a folder for an article without pictures")
	}
	if !strings.Contains(out, "1 with 1 pictures, 1 without, 0 failed") {
		t.Errorf("summary:\n%s", out)
	}
	// even with the files moved away: what is done is done
	if err := os.RemoveAll(folder); err != nil {
		t.Fatal(err)
	}
	if out := s.mustCrawl(t, dir); !strings.Contains(out, "0 with 0 pictures, 0 without, 0 failed, 2 done before") {
		t.Errorf("the second run:\n%s", out)
	}
	for _, path := range []string{docPath + "1", docPath + "2", "/img/rahab.jpg"} {
		if n := s.requests(path); n != 1 {
			t.Errorf("%s asked for %d times", path, n)
		}
	}
}

// What a listing lists since the last run is downloaded by the next one, in
// a category that is new as well, and nothing else is.
func TestPicturesNewArticles(t *testing.T) {
	s, dir := newPictureSite(t), t.TempDir()
	s.mustCrawl(t, dir)
	s.mu.Lock()
	s.docs = append(s.docs, "3")
	s.article("3", "/img/new.jpg")
	s.article("4", "/img/newer.jpg")
	s.own["/en/wol/library/r1/lp-e"] = strings.Replace(s.own["/en/wol/library/r1/lp-e"], "</ul>", `<li class="row card"><a class="cardContainer"
		href="/en/wol/library/r1/lp-e/all-publications/tracts"><div class="cardLine1">Tracts</div></a></li></ul>`, 1)
	s.own["/en/wol/library/r1/lp-e/all-publications/tracts"] = `<article id="article"><h1>Tracts</h1><ul class="directory">
		<li class="row card"><a class="cardContainer" href="` + docPath + `4"><div class="cardLine1">Four</div></a></li></ul></article>`
	s.mu.Unlock()
	out := s.mustCrawl(t, dir)
	wantPicture(t, dir, "3", "new.jpg", "/img/new.jpg")
	if _, err := os.Stat(filepath.Join(dir, "library", "Tracts", "4", "newer.jpg")); err != nil {
		t.Errorf("the new category's: %v", err)
	}
	if !strings.Contains(out, "Glossary: 1 new") || !strings.Contains(out, "2 with 2 pictures, 0 without, 0 failed, 2 done before") {
		t.Errorf("output:\n%s", out)
	}
	if n := s.requests(docPath + "1"); n != 1 {
		t.Errorf("an article that was done was asked for %d times", n)
	}
}

// A site that is busy, turns the run away or fails for a while costs time,
// not pictures.
func TestPicturesTroubleUpstream(t *testing.T) {
	page := func(n int, w http.ResponseWriter) bool {
		if n <= 3 {
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<html><head><title>Access Denied</title></head><body>no</body></html>")
		}
		return n <= 3
	}
	for _, path := range []string{"/img/rahab.jpg", docPath + "1", glossaryPath} {
		for name, set := range map[string]func(*pictureSite){
			"429":              func(s *pictureSite) { s.failWith(path, 7, 429) },
			"503, Retry-After": func(s *pictureSite) { s.failWith(path, 1, 503, "Retry-After", "1") },
			"403":              func(s *pictureSite) { s.failWith(path, 3, 403) },
			"500":              func(s *pictureSite) { s.failWith(path, 4, 500) },
			"a page, 200":      func(s *pictureSite) { s.fail[path] = page },
			"cut short":        func(s *pictureSite) { s.failWith(path, 2, 200, "Content-Length", "999") },
		} {
			t.Run(name+" "+path, func(t *testing.T) {
				t.Parallel()
				s, dir := newPictureSite(t), t.TempDir()
				set(s)
				out := s.mustCrawl(t, dir)
				wantPicture(t, dir, "1", "rahab.jpg", "/img/rahab.jpg")
				if !strings.Contains(out, "0 failed") {
					t.Errorf("output:\n%s", out)
				}
			})
		}
	}
}

// A page that is no challenge anyone knows, in place of a picture, is not
// saved as one either.
func TestPicturesNoPageForAPicture(t *testing.T) {
	s, dir := newPictureSite(t), t.TempDir()
	s.fail["/img/rahab.jpg"] = func(_ int, w http.ResponseWriter) bool {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, "<html><body>Come back later, there is a lot going on.</body></html>")
		return true
	}
	if out, err := s.crawl(t, dir); err == nil || !strings.Contains(out, "not a picture") {
		t.Errorf("%v:\n%s", err, out)
	}
	if files, _ := filepath.Glob(filepath.Join(dir, "library/*/*/*.jpg")); len(files) > 0 {
		t.Errorf("saved %v", files)
	}
}

// One picture that fails keeps the others neither from being saved nor, when
// it is tried again, from being let be.
func TestPicturesOneFails(t *testing.T) {
	s, dir := newPictureSite(t), t.TempDir()
	s.article("1", "/img/a.jpg", "/img/b.jpg", "/img/c.jpg")
	s.failWith("/img/b.jpg", always, 500)
	out, err := s.crawl(t, dir)
	if err == nil || !strings.Contains(out, "1 failed") {
		t.Fatalf("a failure went unsaid: %v\n%s", err, out)
	}
	wantPicture(t, dir, "1", "a.jpg", "/img/a.jpg")
	wantPicture(t, dir, "1", "c.jpg", "/img/c.jpg")
	s.mu.Lock()
	delete(s.fail, "/img/b.jpg")
	s.mu.Unlock()
	s.mustCrawl(t, dir)
	wantPicture(t, dir, "1", "b.jpg", "/img/b.jpg")
	for path, want := range map[string]int{"/img/a.jpg": 1, "/img/c.jpg": 1, docPath + "1": 1} {
		if n := s.requests(path); n != want {
			t.Errorf("%s asked for %d times", path, n)
		}
	}
}

// Pictures of the same name do not take each other's place.
func TestPicturesSameName(t *testing.T) {
	s, dir := newPictureSite(t), t.TempDir()
	s.article("1", "/img/x/296.jpg", "/img/y/296.jpg")
	s.mustCrawl(t, dir)
	wantPicture(t, dir, "1", "296.jpg", "/img/x/296.jpg")
	wantPicture(t, dir, "1", "296 (2).jpg", "/img/y/296.jpg")
	meta, _ := os.ReadFile(filepath.Join(dir, "library/Glossary/1/metadata.json"))
	if !strings.Contains(string(meta), `"file": "296 (2).jpg"`) {
		t.Errorf("metadata:\n%s", meta)
	}
}

// An article that is not there is no failure, and is not asked for each time.
func TestPicturesNotThere(t *testing.T) {
	s, dir := newPictureSite(t), t.TempDir()
	s.docs = append(s.docs, "9")
	if out := s.mustCrawl(t, dir); !strings.Contains(out, "0 failed, 1 not there") {
		t.Errorf("output:\n%s", out)
	}
	s.mustCrawl(t, dir)
	if n := s.requests(docPath + "9"); n != 1 {
		t.Errorf("asked for %d times", n)
	}
	s.mustCrawl(t, dir, "--refresh")
	if n := s.requests(docPath + "9"); n != 2 {
		t.Errorf("with --refresh, asked for %d times in all", n)
	}
}

// A listing that fails keeps the pass open, and what it listed before stands.
func TestPicturesListingFails(t *testing.T) {
	s, dir := newPictureSite(t), t.TempDir()
	s.mustCrawl(t, dir)
	s.mu.Lock()
	s.docs = append(s.docs, "3")
	s.article("3", "/img/new.jpg")
	s.failWith(glossaryPath, always, 500)
	s.mu.Unlock()
	if out, err := s.crawl(t, dir); err == nil || !strings.Contains(out, "2 done before") {
		t.Errorf("%v:\n%s", err, out)
	}
	s.mu.Lock()
	delete(s.fail, glossaryPath)
	s.mu.Unlock()
	if out := s.mustCrawl(t, dir); !strings.Contains(out, "1 listings") {
		t.Errorf("more than the listing that failed was read again:\n%s", out)
	}
	wantPicture(t, dir, "3", "new.jpg", "/img/new.jpg")
}

// Short runs reach the end together, each carrying on where the last stopped.
func TestPicturesLimit(t *testing.T) {
	s, dir := newPictureSite(t), t.TempDir()
	s.docs = nil
	for i := range 5 {
		id := fmt.Sprint(i + 1)
		s.docs = append(s.docs, id)
		s.article(id, "/img/"+id+".jpg")
	}
	for range 5 {
		s.mustCrawl(t, dir, "-n", "1")
	}
	for i := range 5 {
		id := fmt.Sprint(i + 1)
		wantPicture(t, dir, id, id+".jpg", "/img/"+id+".jpg")
	}
	if n := s.requests(glossaryPath); n != 1 {
		t.Errorf("the listing was read %d times in one walk", n)
	}
}

// When its time is up a run ends, whatever it waits for, and that is no
// failure.
func TestPicturesTimeIsUp(t *testing.T) {
	s, dir := newPictureSite(t), t.TempDir()
	s.failWith("/img/rahab.jpg", 1, 429, "Retry-After", "3600")
	start := time.Now()
	out := s.mustCrawl(t, dir, "--for", "1")
	if took := time.Since(start); took < 900*time.Millisecond || took > 10*time.Second {
		t.Errorf("ended after %s", took)
	}
	if !strings.Contains(out, "the time is up") || !strings.Contains(out, "left alone until") {
		t.Errorf("output:\n%s", out)
	}
	s.mustCrawl(t, dir)
	wantPicture(t, dir, "1", "rahab.jpg", "/img/rahab.jpg")
	if n := s.requests(docPath + "1"); n != 1 {
		t.Errorf("the article's page was asked for %d times", n)
	}
}

func TestPicturesQuiet(t *testing.T) {
	s, dir := newPictureSite(t), t.TempDir()
	if out := s.mustCrawl(t, dir, "--quiet"); strings.Count(out, "\n") != 1 {
		t.Errorf("output:\n%s", out)
	}
}

// The folder keeps its language: a cron job has not the reader's locale.
func TestPicturesLanguage(t *testing.T) {
	s, dir := newPictureSite(t), t.TempDir()
	s.mustCrawl(t, dir)
	t.Setenv("LC_ALL", "de_DE.UTF-8")
	if out, err := runLocalCmd(t, s.URL, "pictures", "library", "-d", dir); err != nil || !strings.Contains(out, "2 done before") {
		t.Errorf("without -l (%v):\n%s", err, out)
	}
	if out, err := runLocalCmd(t, s.URL, "-l", "de", "pictures", "library", "-d", dir); err == nil || !strings.Contains(err.Error(), "use another folder") {
		t.Errorf("another language in the same folder (%v):\n%s", err, out)
	}
}

func TestPicturesLocked(t *testing.T) {
	s, dir := newPictureSite(t), t.TempDir()
	unlock, err := lockFolder(filepath.Join(dir, lockFile))
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.crawl(t, dir)
	var ec *exitCodeError
	if !errors.As(err, &ec) || ec.code != exitBusy {
		t.Errorf("a second run: %v", err)
	}
	unlock()
	s.mustCrawl(t, dir)
}

// What a version before the journal finished stays finished.
func TestPicturesImportsDone(t *testing.T) {
	s, dir := newPictureSite(t), t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, doneFile), []byte("jw article 1\njw library all-publications/glossary\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out := s.mustCrawl(t, dir); !strings.Contains(out, "0 with 0 pictures, 1 without, 0 failed, 1 done before") {
		t.Errorf("output:\n%s", out)
	}
	if n := s.requests(docPath + "1"); n != 0 {
		t.Errorf("a finished article was asked for")
	}
}

// A gallery is added to: every walk lists it, and downloads its new pictures
// alone, their pages read once.
func TestPicturesGallery(t *testing.T) {
	var mu sync.Mutex
	hits := map[string]int{}
	tiles, video := []string{"501"}, false
	mux := bookDocsMux(t)
	front := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method == http.MethodGet {
			hits[r.URL.Path]++
		}
		item := strings.TrimPrefix(r.URL.Path, "/de/wol/gallery/r10/lp-x/nwtsty/40/")
		switch {
		case r.URL.Path == "/de/wol/gallery/r10/lp-x/nwtsty/40":
			fmt.Fprint(w, `<html><body><div class="gallery"><h1>Matthew</h1><ul class="grid"><li class="chapterItem"><h2 class="chapterTitle">Matthew 1</h2></li>`)
			for _, id := range tiles {
				fmt.Fprintf(w, `<li class="tile"><a href="/de/wol/gallery/r10/lp-x/nwtsty/40/%s" class="galleryItem"><img src="/t" data-img-large-src="/img/%s.jpg"/></a><span class="title">T%s</span></li>`, id, id, id)
			}
			if video {
				fmt.Fprint(w, `<li class="tile hasVideo"><a href="/de/wol/gallery/r10/lp-x/nwtsty/40/900" class="galleryItem"><img src="/t"/></a><span class="title">V</span></li>`)
			}
			fmt.Fprint(w, `</ul></div></body></html>`)
		case item != r.URL.Path:
			if item == "502" && hits[r.URL.Path] <= 2 {
				w.WriteHeader(503)
				return
			}
			fmt.Fprintf(w, `<html><body><div class="gallerySelectedItem"><div class="mediaTitle"><h2>T%s</h2></div><div class="mediaContent"><img src="/img/%s.jpg"/></div>
				<div class="mediaCaption"><div class="captionWrapper"><div>All about %s</div></div></div></div></body></html>`, item, item, item)
		case strings.HasPrefix(r.URL.Path, "/img/"):
			w.Header().Set("Content-Type", "image/jpeg")
			w.Write([]byte("JPEG"))
		default:
			mux.ServeHTTP(w, r)
		}
	})
	up := httptest.NewServer(front)
	t.Cleanup(up.Close)
	dir := t.TempDir()
	run := func() string {
		t.Helper()
		out, err := runLocalCmd(t, up.URL, "--cache-ttl", "0", "-l", "en", "pictures", "bible", "-d", dir)
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return out
	}
	run()
	mu.Lock()
	tiles = append(tiles, "502")
	mu.Unlock()
	if out := run(); !strings.Contains(out, "1 with 1 pictures") {
		t.Errorf("the added picture:\n%s", out)
	}
	run()
	folders, _ := filepath.Glob(filepath.Join(dir, "bible", "40 *"))
	if len(folders) != 1 {
		t.Fatalf("folders %v", folders)
	}
	meta, _ := os.ReadFile(filepath.Join(folders[0], "metadata.json"))
	for _, id := range tiles {
		if _, err := os.Stat(filepath.Join(folders[0], id+".jpg")); err != nil {
			t.Error(err)
		}
		if !strings.Contains(string(meta), "All about "+id) || !strings.Contains(string(meta), `"file": "`+id+`.jpg"`) {
			t.Errorf("metadata lacks %s:\n%s", id, meta)
		}
		if n := hits["/img/"+id+".jpg"]; n != 1 {
			t.Errorf("picture %s downloaded %d times", id, n)
		}
	}
	if n := hits["/de/wol/gallery/r10/lp-x/nwtsty/40/501"]; n != 1 {
		t.Errorf("a picture's page was read %d times", n)
	}

	// one taken off the site keeps its file and what was known about it,
	// marked since when; back on the site, it is a picture like any other
	rows := func() map[string]model.Result {
		t.Helper()
		var rs results.ResultSet
		b, err := os.ReadFile(filepath.Join(folders[0], "metadata.json"))
		if err != nil || json.Unmarshal(b, &rs) != nil {
			t.Fatalf("metadata: %v\n%s", err, b)
		}
		byFile := map[string]model.Result{}
		for _, r := range rs.Items {
			byFile[r.File] = r
		}
		if len(rs.Items) != 2 || len(byFile) != 2 {
			t.Fatalf("rows %+v", rs.Items)
		}
		return byFile
	}
	list := func(ids ...string) {
		mu.Lock()
		defer mu.Unlock()
		tiles = ids
	}
	list("502")
	run()
	gone := rows()["501.jpg"]
	if gone.RemovedSince == "" || gone.Image == nil || gone.Image.Description != "All about 501" || rows()["502.jpg"].RemovedSince != "" {
		t.Errorf("rows %+v", rows())
	}
	run()
	if again := rows()["501.jpg"]; again.RemovedSince != gone.RemovedSince {
		t.Errorf("removed since %s, then since %s", gone.RemovedSince, again.RemovedSince)
	}
	list("501", "502")
	run()
	if back := rows()["501.jpg"]; back.RemovedSince != "" || hits["/img/501.jpg"] != 1 {
		t.Errorf("back on the site: %+v, downloaded %d times", back, hits["/img/501.jpg"])
	}
	list() // the last ones too
	run()
	for name, r := range rows() {
		if r.RemovedSince == "" {
			t.Errorf("%s is not marked", name)
		}
	}
	list("501", "502")
	run()
	if back := rows()["501.jpg"]; back.RemovedSince != "" || hits["/img/501.jpg"] != 1 {
		t.Errorf("back again: %+v, downloaded %d times", back, hits["/img/501.jpg"])
	}

	// a video's page is not needed for the pictures
	mu.Lock()
	video = true
	mu.Unlock()
	run()
	if n := hits["/de/wol/gallery/r10/lp-x/nwtsty/40/900"]; n != 0 {
		t.Errorf("a video's page was read %d times", n)
	}
}

// Through a jw serve, each step runs there and the pictures come here; what
// is in trouble is asked for again from here.
func TestPicturesRemote(t *testing.T) {
	s, dir := newPictureSite(t), t.TempDir()
	s.article("1", "/img/a.jpg", "/img/b.jpg")
	s.failWith(docPath+"1", 2, 500)
	s.failWith("/img/a.jpg", 3, 429)
	out, err := runRemoteCmd(t, s.URL, "-l", "en", "pictures", "library", "-d", dir)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	wantPicture(t, dir, "1", "a.jpg", "/img/a.jpg")
	wantPicture(t, dir, "1", "b.jpg", "/img/b.jpg")
	// the listing comes from the server, the file name from here
	if meta, _ := os.ReadFile(filepath.Join(dir, "library/Glossary/1/metadata.json")); !strings.Contains(string(meta), `"file": "a.jpg"`) {
		t.Errorf("metadata names no file:\n%s", meta)
	}
}

// A journal cut short in its last line is read up to it and written on, and
// one that is mostly outdated is written anew with nothing lost.
func TestPictureState(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, stateFile)
	open := func() *pictureState {
		t.Helper()
		s, err := openPictureState(dir)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	s.setLanguage("X")
	pass := s.startPass("library", false)
	rows := []listedRow{{Title: "A", Command: "jw article 1"}}
	s.listed("jw library", rows)
	s.picture("jw article 1", "library/1", "http://x/a.jpg", "a.jpg")
	s.itemDone("jw article 1", "library/1")
	for range compactFrom * 3 {
		s.itemFailed("jw article 2", "library/2", false)
	}
	s.listingFailed("jw library")
	s.close()
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	_, _ = f.WriteString(`{"k":"item","c":"jw article 3","s":"do`)
	f.Close()

	check := func(s *pictureState) {
		t.Helper()
		it := s.item("jw article 1")
		if s.language() != "X" || s.startPass("library", false) != pass || it.Status != itemDone || it.Dir != "library/1" ||
			it.Pictures["http://x/a.jpg"] != "a.jpg" || s.item("jw article 2").Fails != compactFrom*3 || s.item("jw article 3").Status != "" {
			t.Errorf("read back as %+v", s)
		}
		if l := s.listing("jw library"); l.Fails != 1 || l.At == 0 || !slices.Equal(l.Rows, rows) {
			t.Errorf("listing %+v", l)
		}
	}
	s = open()
	check(s)
	if b, _ := os.ReadFile(path); bytes.Count(b, []byte("\n")) > 10 {
		t.Errorf("not compacted: %d bytes", len(b))
	}
	s.close()
	f, _ = os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	_, _ = f.WriteString(`{"k":"item","c":"jw article 3","s":"do`)
	f.Close()
	s = open()
	s.itemDone("jw article 4", "")
	s.close()
	s = open()
	defer s.close()
	check(s)
	if s.item("jw article 4").Status != itemDone {
		t.Error("the line after one cut short is lost")
	}
}

func TestEndOfRun(t *testing.T) {
	now := time.Date(2026, 12, 31, 23, 0, 0, 0, time.Local)
	for _, c := range []struct {
		span, until string
		want        time.Time
	}{
		{"", "", time.Time{}},
		{"3600", "", now.Add(time.Hour)},
		{"1h30m", "", now.Add(90 * time.Minute)},
		{"", "06:00", time.Date(2027, 1, 1, 6, 0, 0, 0, time.Local)},
		{"", "23:30", now.Add(30 * time.Minute)},
		{"60", "23:30", now.Add(time.Minute)},
		{"2h", "23:30", now.Add(30 * time.Minute)},
		{"", "2027-01-02 05:00", time.Date(2027, 1, 2, 5, 0, 0, 0, time.Local)},
	} {
		if got, err := endOfRun(now, c.span, c.until); err != nil || !got.Equal(c.want) {
			t.Errorf("--for %q --until %q: %v, %v, want %v", c.span, c.until, got, err, c.want)
		}
	}
	for _, c := range [][2]string{{"0", ""}, {"-5", ""}, {"soon", ""}, {"", "25:00"}, {"", "2026-01-01 05:00"}} {
		if got, err := endOfRun(now, c[0], c[1]); err == nil {
			t.Errorf("--for %q --until %q: %v", c[0], c[1], got)
		}
	}
}

// png is a picture of that size.
func png(t *testing.T, w, h int) string {
	t.Helper()
	var b bytes.Buffer
	if err := pngenc.Encode(&b, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// sizedSite is a site whose first article has four pictures of known sizes.
func sizedSite(t *testing.T) *pictureSite {
	s := newPictureSite(t)
	s.article("1", "/img/thumb.png", "/img/tall.png", "/img/wide.png", "/img/pano.png")
	for name, body := range map[string]string{
		"thumb": png(t, 200, 200), "tall": png(t, 400, 700), "wide": png(t, 1200, 675), "pano": png(t, 1800, 500),
	} {
		s.fail["/img/"+name+".png"] = func(_ int, w http.ResponseWriter) bool {
			w.Header().Set("Content-Type", "image/png")
			fmt.Fprint(w, body)
			return true
		}
	}
	return s
}

func metadataRows(t *testing.T, folder string) []model.Result {
	t.Helper()
	var rs results.ResultSet
	b, err := os.ReadFile(filepath.Join(folder, metadataFile))
	if err != nil || json.Unmarshal(b, &rs) != nil {
		t.Fatalf("metadata: %v\n%s", err, b)
	}
	return rs.Items
}

// Every picture's metadata says what its file is.
func TestPicturesMeasured(t *testing.T) {
	s, dir := sizedSite(t), t.TempDir()
	s.mustCrawl(t, dir)
	folder := filepath.Join(dir, "library", "Glossary", "1")
	check := func() {
		t.Helper()
		var got []string
		for _, r := range metadataRows(t, folder) {
			p := r.Picture
			if p == nil || p.Bytes == 0 {
				t.Fatalf("%s is not measured", r.File)
			}
			got = append(got, fmt.Sprintf("%s %s %s %s %dx%d", r.File, p.Role, p.Size, p.Shape, p.Width, p.Height))
		}
		want := []string{
			"thumb.png illustration thumbnail square 200x200", "tall.png illustration small portrait 400x700",
			"wide.png illustration medium landscape 1200x675", "pano.png illustration large panorama 1800x500",
		}
		if !slices.Equal(got, want) {
			t.Errorf("got %q", got)
		}
	}
	check()

	// a folder of a version that did not measure is caught up on, from the
	// files alone
	path := filepath.Join(folder, metadataFile)
	rs := results.ResultSet{Kind: "article-images", Items: metadataRows(t, folder)}
	for i := range rs.Items {
		rs.Items[i].Picture = nil
	}
	b, _ := json.Marshal(rs)
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(dir, stateFile)
	b, _ = os.ReadFile(state)
	if err := os.WriteFile(state, bytes.ReplaceAll(b, []byte(`,"measured":true`), nil), 0o644); err != nil {
		t.Fatal(err)
	}
	s.mustCrawl(t, dir)
	check()
	if n := s.requests("/img/wide.png"); n != 1 {
		t.Errorf("downloaded %d times", n)
	}
}

// What --skip leaves out is noted and not asked for again, until a run does
// not skip it any more.
func TestPicturesSkip(t *testing.T) {
	s, dir := sizedSite(t), t.TempDir()
	files := func() string {
		names, _ := filepath.Glob(filepath.Join(dir, "library", "Glossary", "1", "*.png"))
		for i := range names {
			names[i] = filepath.Base(names[i])
		}
		return strings.Join(names, " ")
	}
	skip := []string{"--skip", "Thumbnail,portrait", "--skip", "large"}
	if out := s.mustCrawl(t, dir, skip...); files() != "wide.png" || !strings.Contains(out, "3 pictures skipped") {
		t.Fatalf("files %s\n%s", files(), out)
	}
	for _, r := range metadataRows(t, filepath.Join(dir, "library", "Glossary", "1")) {
		if r.Picture == nil || r.Picture.Size == "" || r.Picture.Role != model.RoleIllustration || r.Skipped != (r.File == "") {
			t.Errorf("row %+v, picture %+v", r, r.Picture)
		}
	}
	s.mustCrawl(t, dir, skip...)
	if n := s.requests("/img/thumb.png"); n != 1 {
		t.Errorf("a picture left out was asked for %d times", n)
	}
	s.mustCrawl(t, dir, "--skip", "thumbnail")
	if files() != "pano.png tall.png wide.png" {
		t.Errorf("files %s", files())
	}
	// what is here stays
	s.mustCrawl(t, dir, "--skip", "medium")
	if files() != "pano.png tall.png thumb.png wide.png" {
		t.Errorf("files %s", files())
	}
	for path, want := range map[string]int{"/img/wide.png": 1, "/img/thumb.png": 2, docPath + "1": 1} {
		if n := s.requests(path); n != want {
			t.Errorf("%s asked for %d times, want %d", path, n, want)
		}
	}
}

func TestPicturesSkipAll(t *testing.T) {
	s, dir := sizedSite(t), t.TempDir()
	all := []string{"--skip", "thumbnail,small,medium,large"}
	s.mustCrawl(t, dir, all...)
	if _, err := os.Stat(filepath.Join(dir, "library", "Glossary", "1")); !os.IsNotExist(err) {
		t.Errorf("a folder without pictures: %v", err)
	}
	if out := s.mustCrawl(t, dir, all...); !strings.Contains(out, "2 done before") {
		t.Errorf("output:\n%s", out)
	}
	s.mustCrawl(t, dir)
	if rows := metadataRows(t, filepath.Join(dir, "library", "Glossary", "1")); len(rows) != 4 || rows[0].File != "thumb.png" {
		t.Errorf("rows %+v", rows)
	}
	for skip, want := range map[string]string{"illustration": "leaves nothing", "tiny": "want any of"} {
		if out, err := s.crawl(t, dir, "--skip", skip); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("--skip %s: %v\n%s", skip, err, out)
		}
	}
}

// The pictures of other articles on a page are left out without being asked
// for, until they are wanted.
func TestPicturesTeasers(t *testing.T) {
	s, dir := newPictureSite(t), t.TempDir()
	s.article("1", "/img/own.jpg")
	teasers := `<div class="youMayAlsoLike"><div class="synopsis sqs"><img src="/img/other.jpg" alt="Another"/></div></div></div>`
	s.own[docPath+"1"] = strings.TrimSuffix(s.own[docPath+"1"], "</div>") + teasers
	s.own[docPath+"2"] = `<div id="article"><header><h1>Word 2</h1></header><div class="bodyTxt"><p>Hid.</p></div>` + teasers
	s.mustCrawl(t, dir)
	folder := filepath.Join(dir, "library", "Glossary", "1")
	rows := metadataRows(t, folder)
	if len(rows) != 2 || rows[0].File != "own.jpg" || rows[0].Picture.Role != model.RoleIllustration ||
		!rows[1].Skipped || rows[1].Picture.Role != model.RoleTeaser {
		t.Errorf("rows %+v", rows)
	}
	if n := s.requests("/img/other.jpg"); n != 0 {
		t.Errorf("asked for %d times", n)
	}
	if _, err := os.Stat(filepath.Join(dir, "library", "Glossary", "2")); !os.IsNotExist(err) {
		t.Errorf("a folder for an article without pictures of its own: %v", err)
	}
	s.mustCrawl(t, dir, "--teasers")
	if rows = metadataRows(t, folder); rows[1].File != "other.jpg" || rows[1].Picture.Role != model.RoleTeaser {
		t.Errorf("with --teasers: %+v", rows)
	}
	wantPicture(t, dir, "2", "other.jpg", "/img/other.jpg")
	if out := s.mustCrawl(t, dir); !strings.Contains(out, "2 done before") || s.requests("/img/other.jpg") != 2 {
		t.Errorf("%d requests\n%s", s.requests("/img/other.jpg"), out)
	}
}

// coverSite is a media library of one video, whose square cover is there in
// the sizes of there; the CDN refuses what it does not have.
func coverSite(t *testing.T, there map[string]int) (base string, hits func(string) int) {
	mux, mu, n := languagesMux(t), sync.Mutex{}, map[string]int{}
	category := func(key, media string) {
		mux.HandleFunc("/apis/mediator/v1/categories/E/"+key, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"category": {"key": %q, "name": %q, "type": "ondemand", "subcategories": [], "media": [%s]}}`, key, key, media)
		})
	}
	item := func(host string) string {
		return fmt.Sprintf(`{"languageAgnosticNaturalKey": "pub-abc_1_VIDEO", "type": "video", "title": "A Video", "files": [],
			"images": {"sqr": {"md": "http://%[1]s/img/abc_univ_sqr_01_md.jpg"}, "pnr": {"lg": "http://%[1]s/img/abc_univ_pnr_01_lg.jpg"}}}`, host)
	}
	mux.HandleFunc("/apis/mediator/v1/categories/E", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"categories": [{"key": "Clips", "name": "Clips", "type": "ondemand", "subcategories": [], "media": []}]}`)
	})
	category("Clips", item("cdn.example"))
	mux.HandleFunc("/apis/mediator/v1/media-items/E/pub-abc_1_VIDEO", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"media": [%s]}`, item(r.Host))
	})
	mux.HandleFunc("/img/", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		n[r.Method+" "+strings.TrimPrefix(r.URL.Path, "/img/")]++
		if there["busy"] > 0 && r.Method == http.MethodHead {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		side, ok := there[strings.TrimSuffix(r.URL.Path[strings.LastIndex(r.URL.Path, "_")+1:], ".jpg")]
		if !ok {
			w.Header().Set("Server", "AmazonS3")
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, "<Error><Code>AccessDenied</Code></Error>")
			return
		}
		w.Header().Set("Content-Type", "image/png")
		fmt.Fprint(w, png(t, side, side))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL, func(what string) int {
		mu.Lock()
		defer mu.Unlock()
		return n[what]
	}
}

// The square cover is saved in the largest size there is, and takes the place
// of the smaller one an earlier version saved.
func TestPicturesSquareCovers(t *testing.T) {
	there := map[string]int{"md": 224}
	base, hits := coverSite(t, there)
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		out, err := runLocalCmd(t, base, append([]string{"--cache-ttl", "0", "-l", "en", "pictures", "media", "-d", dir}, args...)...)
		if err != nil || strings.Contains(out, "left alone") {
			t.Fatalf("%v\n%s", err, out)
		}
		return out
	}
	files := func() string {
		var names []string
		_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
			if filepath.Ext(path) == ".jpg" {
				names = append(names, filepath.Base(path))
			}
			return err
		})
		return strings.Join(names, " ")
	}
	// one that the site lists and does not have is not there; that is not
	// the host refusing
	if out := run(); !strings.Contains(out, "0 failed, 1 not there") || files() != "abc_univ_sqr_01_md.jpg" {
		t.Fatalf("files %s\n%s", files(), out)
	}
	there["lg"] = 342
	run("--refresh")
	if got := files(); got != "abc_univ_pnr_01_lg.jpg abc_univ_sqr_01_lg.jpg" {
		t.Fatalf("files %s", got)
	}

	// what an earlier version noted
	state := filepath.Join(dir, stateFile)
	age := func() {
		t.Helper()
		b, err := os.ReadFile(state)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(state, bytes.ReplaceAll(b, []byte(`,"r":1`), nil), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	age()
	there["xl"] = 600
	run("--skip", "small") // not wanted: the one that is here stays
	if got := files(); got != "abc_univ_pnr_01_lg.jpg abc_univ_sqr_01_lg.jpg" {
		t.Fatalf("files %s", got)
	}
	metas, _ := filepath.Glob(filepath.Join(dir, "media", "*", "*", metadataFile))
	if len(metas) != 1 {
		t.Fatalf("metadata %v", metas)
	}
	for _, r := range metadataRows(t, filepath.Dir(metas[0])) {
		if r.RemovedSince != "" {
			t.Errorf("marked as removed: %+v", r)
		}
	}
	run()
	if got := files(); got != "abc_univ_pnr_01_lg.jpg abc_univ_sqr_01_xl.jpg" {
		t.Fatalf("files %s", got)
	}
	rows := metadataRows(t, filepath.Dir(metas[0]))
	if len(rows) != 2 || rows[1].Context != "sqr xl" || rows[1].Picture.Width != 600 || rows[1].Picture.Role != model.RoleCover {
		t.Errorf("rows %+v", rows)
	}
	heads, gets := hits("HEAD abc_univ_sqr_01_xl.jpg"), hits("GET abc_univ_pnr_01_lg.jpg")
	if out := run(); !strings.Contains(out, "1 done before") || hits("HEAD abc_univ_sqr_01_xl.jpg") != heads || hits("GET abc_univ_pnr_01_lg.jpg") != gets {
		t.Errorf("done, and asked again:\n%s", out)
	}
}

// Asking for a larger square cover fails; the other pictures are saved, and
// the cover by the next run.
func TestPicturesSquareCoverBusy(t *testing.T) {
	there := map[string]int{"md": 224, "lg": 342, "busy": 1}
	base, _ := coverSite(t, there)
	dir := t.TempDir()
	run := func() (string, error) {
		return runLocalCmd(t, base, "--cache-ttl", "0", "-l", "en", "pictures", "media", "-d", dir)
	}
	saved := func(name string) bool {
		found, _ := filepath.Glob(filepath.Join(dir, "media", "*", "*", name))
		return len(found) == 1
	}
	if out, err := run(); err == nil || !saved("abc_univ_pnr_01_lg.jpg") || saved("abc_univ_sqr_01_md.jpg") {
		t.Fatalf("%v\n%s", err, out)
	}
	there["busy"] = 0
	if out, err := run(); err != nil || !saved("abc_univ_sqr_01_lg.jpg") {
		t.Fatalf("%v\n%s", err, out)
	}
}

// A run killed after it downloaded what was left out before, and before it
// wrote that into the metadata, leaves the item to be finished.
func TestPicturesKilledBeforeMetadata(t *testing.T) {
	s, dir := sizedSite(t), t.TempDir()
	s.mustCrawl(t, dir, "--skip", "thumbnail")
	folder := filepath.Join(dir, "library", "Glossary", "1")
	if err := os.WriteFile(filepath.Join(folder, "thumb.png"), []byte(png(t, 200, 200)), 0o644); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, stateFile))
	var line string
	for l := range strings.Lines(string(b)) {
		if strings.Contains(l, `"k":"picture"`) && strings.Contains(l, "wide.png") {
			line = strings.ReplaceAll(l, "wide.png", "thumb.png")
		}
	}
	if err := os.WriteFile(filepath.Join(dir, stateFile), append(b, line...), 0o644); err != nil || line == "" {
		t.Fatal(err, line)
	}
	s.mustCrawl(t, dir)
	if rows := metadataRows(t, folder); rows[0].File != "thumb.png" || rows[0].Skipped {
		t.Errorf("row %+v", rows[0])
	}
	if out := s.mustCrawl(t, dir); !strings.Contains(out, "2 done before") || s.requests("/img/thumb.png") != 1 {
		t.Errorf("%d requests\n%s", s.requests("/img/thumb.png"), out)
	}
}

// What failed stays a failure when the time is up during its second try.
func TestPicturesTimeUpInLastTry(t *testing.T) {
	s, dir := newPictureSite(t), t.TempDir()
	s.fail["/img/rahab.jpg"] = func(n int, w http.ResponseWriter) bool {
		if n > 5 {
			time.Sleep(1200 * time.Millisecond)
		}
		w.WriteHeader(500)
		return true
	}
	if out, err := s.crawl(t, dir, "--for", "1"); err == nil || !strings.Contains(out, "1 failed") {
		t.Errorf("%v\n%s", err, out)
	}
}

// Metadata that is not jw's, or of a jw that knows more, is let be.
func TestPicturesForeignMetadata(t *testing.T) {
	s, dir := newPictureSite(t), t.TempDir()
	write := func(sub, extra string) (string, string) {
		folder := filepath.Join(dir, filepath.FromSlash(sub))
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(folder, "a.png"), []byte(png(t, 9, 9)), 0o644)
		text := `{"kind":"article-images","items":[{"kind":"image","file":"a.png"` + extra + `}]}`
		path := filepath.Join(folder, metadataFile)
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return path, text
	}
	mine, mineText := write("holiday/2026", "")
	newer, newerText := write("library/x/1", `,"rating":5`)
	s.mustCrawl(t, dir)
	for path, text := range map[string]string{mine: mineText, newer: newerText} {
		if b, _ := os.ReadFile(path); string(b) != text {
			t.Errorf("%s was rewritten:\n%s", path, b)
		}
	}
}

// --teasers with --skip illustration downloads the one and not the other.
func TestPicturesOnlyTeasers(t *testing.T) {
	s := newPictureSite(t)
	s.article("1", "/img/own.jpg")
	s.own[docPath+"1"] = strings.TrimSuffix(s.own[docPath+"1"], "</div>") + `<div class="synopsis"><img src="/img/other.jpg"/></div></div>`
	dir := t.TempDir()
	a := app.New(app.Flags{})
	a.Stdout, a.Stderr = io.Discard, io.Discard
	a.SkipImage = func(p model.Picture) bool { return p.Is([]string{model.RoleIllustration}) }
	root := NewRootCmd(a)
	root.SetArgs([]string{"--cache-dir", t.TempDir(), "--base-cdn", s.URL, "--base-jworg", s.URL, "--base-wol", s.URL, "-l", "en", "article", "1", "--download-images", "-d", dir})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if s.requests("/img/own.jpg") != 0 || s.requests("/img/other.jpg") != 1 {
		t.Errorf("own %d, other %d", s.requests("/img/own.jpg"), s.requests("/img/other.jpg"))
	}
}

func TestSplitCommand(t *testing.T) {
	for _, cmd := range []string{"jw library lff/21", "jw article 'a b'", `jw site 'it'\''s'`} {
		args, ok := splitCommand(cmd)
		if !ok {
			t.Errorf("%s not split", cmd)
			continue
		}
		if back := jwCommand(args...); back != cmd {
			t.Errorf("%s -> %q -> %s", cmd, args, back)
		}
	}
	if _, ok := splitCommand("rm -rf /"); ok {
		t.Error("a command that is no jw command was split")
	}
}

// Off a terminal, the progress draws no status line: the output stays a
// clean list of folders, with the summary at the end.
func TestPicturesProgressOffTerminal(t *testing.T) {
	var out strings.Builder
	p := newPictureProgress(&out)
	p.update(func(p *pictureProgress) { p.saved, p.pictures, p.empty, p.before = 2, 7, 3, 4 })
	p.printf(&out, "%s\n", "pictures/library/x")
	p.finish()
	if strings.Contains(out.String(), "\r") || out.String() != "pictures/library/x\n" {
		t.Errorf("output %q", out.String())
	}
	if got := p.summary(); !strings.HasPrefix(got, "2 with 7 pictures, 3 without, 0 failed, 4 done before, 0 listings in 0:0") {
		t.Errorf("summary %q", got)
	}
	p.at = "library › Books"
	if got := p.status(); !strings.Contains(got, "5 items: 2 with 7 pictures, 3 without · 4 done before") || !strings.HasSuffix(got, "library › Books") {
		t.Errorf("status %q", got)
	}
}

func TestPictureProgressHelpers(t *testing.T) {
	if got := truncateColumns("library › Bücher › Enjoy Life", 12); got != "library › B…" {
		t.Errorf("truncated to %q", got)
	}
	if got := truncateColumns("short", 12); got != "short" {
		t.Errorf("truncated to %q", got)
	}
	for d, want := range map[time.Duration]string{65 * time.Second: "1:05", 3*time.Hour + 2*time.Minute + 1*time.Second: "3:02:01"} {
		if got := clock(d); got != want {
			t.Errorf("clock(%v) = %s, want %s", d, got, want)
		}
	}
}
