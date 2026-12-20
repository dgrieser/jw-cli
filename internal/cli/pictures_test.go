package cli

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// picturesMux is the library of libraryMux with one category whose article
// has a picture on the mock itself, to be downloaded.
func picturesMux(t *testing.T) *http.ServeMux {
	mux := libraryMux(t)
	mux.HandleFunc("/en/wol/library/r1/lp-e/all-publications/glossary", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`<html><body><article id="article"><h1><a class="backNav" href="/en/wol/library/r1/lp-e/all-publications">Glossary</a></h1>
		<ul class="directory">
		  <li class="row card"><a class="cardContainer" href="/en/wol/d/r1/lp-e/2024361"><div class="cardLine1">Rahab</div></a></li>
		  <li class="row card"><a class="cardContainer" href="/en/wol/d/r1/lp-e/2024362"><div class="cardLine1">Words</div></a></li>
		</ul></article></body></html>`))
	})
	mux.HandleFunc("/en/wol/d/r1/lp-e/2024361", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`<html><body><div id="article"><header><h1>Rahab</h1></header><div class="bodyTxt">
		<p>RAHAB hid the spies. (<a href="/en/wol/bc/r1/lp-e/2024361/0/0" class="b">Josh. 2:4</a>)</p>
		<figure><img src="/img/rahab.jpg" alt="Rahab" width="1200" height="675"/><figcaption>Rahab at the window</figcaption></figure>
		</div></div></body></html>`))
	})
	mux.HandleFunc("/en/wol/d/r1/lp-e/2024362", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`<html><body><div id="article"><header><h1>Words</h1></header><div class="bodyTxt"><p>No pictures.</p></div></div></body></html>`))
	})
	mux.HandleFunc("/img/rahab.jpg", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		w.Write([]byte("JPEG"))
	})
	return mux
}

// jw pictures walks the library down to its articles, downloads each one's
// pictures with their metadata into a folder of its own, and a second run
// does nothing again.
func TestPicturesCommand(t *testing.T) {
	upstream := httptest.NewServer(picturesMux(t))
	t.Cleanup(upstream.Close)
	cache, dir := t.TempDir(), t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		out, err := runLocalCmd(t, upstream.URL, append([]string{"--cache-dir", cache, "-l", "en", "pictures", "library", "-d", dir}, args...)...)
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return out
	}
	out := run()
	folder := filepath.Join(dir, "library", "Glossary", "2024361")
	if b, err := os.ReadFile(filepath.Join(folder, "rahab.jpg")); err != nil || string(b) != "JPEG" {
		t.Fatalf("picture not downloaded (%v):\n%s", err, out)
	}
	meta, err := os.ReadFile(filepath.Join(folder, "metadata.json"))
	if err != nil || !strings.Contains(string(meta), "Rahab at the window") || !strings.Contains(string(meta), "Josh. 2:4") ||
		!strings.Contains(string(meta), `"file": "rahab.jpg"`) {
		t.Errorf("metadata (%v):\n%s", err, meta)
	}
	if _, err := os.Stat(filepath.Join(dir, "library", "Glossary", "2024362")); !os.IsNotExist(err) {
		t.Errorf("a folder for an article without pictures")
	}
	if !strings.Contains(out, "without") {
		t.Errorf("no summary:\n%s", out)
	}
	done, _ := os.ReadFile(filepath.Join(dir, doneFile))
	for _, want := range []string{"jw article 2024361", "jw article 2024362", "jw library all-publications/glossary"} {
		if !strings.Contains(string(done), want+"\n") {
			t.Errorf(".done lacks %q:\n%s", want, done)
		}
	}
	if out := run(); strings.Contains(out, folder) {
		t.Errorf("the second run downloaded again:\n%s", out)
	}
}

// Through a jw serve, each step runs there and the pictures come here.
func TestPicturesRemote(t *testing.T) {
	upstream := httptest.NewServer(picturesMux(t))
	t.Cleanup(upstream.Close)
	dir := t.TempDir()
	out, err := runRemoteCmd(t, upstream.URL, "-l", "en", "pictures", "library", "-d", dir)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	folder := filepath.Join(dir, "library", "Glossary", "2024361")
	if _, err := os.Stat(filepath.Join(folder, "rahab.jpg")); err != nil {
		t.Errorf("picture not downloaded: %v\n%s", err, out)
	}
	// the listing comes from the server, the file name from here
	if meta, _ := os.ReadFile(filepath.Join(folder, "metadata.json")); !strings.Contains(string(meta), `"file": "rahab.jpg"`) {
		t.Errorf("metadata names no file:\n%s", meta)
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
