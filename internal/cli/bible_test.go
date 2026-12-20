package cli

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func bibleMux(t *testing.T) *http.ServeMux {
	mux := languagesMux(t)
	mux.HandleFunc("/en", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`<a href="/en/wol/h/r1/lp-e">home</a>`))
	})
	mux.HandleFunc("/en/wol/b/r1/lp-e/nwtsty/43/3", func(w http.ResponseWriter, r *http.Request) {
		b, err := os.ReadFile(filepath.Join("..", "api", "wol", "testdata", "chapter_john3.html"))
		if err != nil {
			t.Errorf("fixture: %v", err)
			http.Error(w, "missing", 500)
			return
		}
		w.Write(b)
	})
	mux.HandleFunc("/en/wol/gallery/r1/lp-e/nwtsty/43/1001072075", func(w http.ResponseWriter, r *http.Request) {
		b, err := os.ReadFile(filepath.Join("..", "api", "wol", "testdata", "gallery_item.html"))
		if err != nil {
			t.Errorf("fixture: %v", err)
			http.Error(w, "missing", 500)
			return
		}
		w.Write(b)
	})
	// a marginal reference answers with JSON, and only without the locale
	// segment: asked with it, the whole page comes back
	mux.HandleFunc("/wol/marginalreference/r1/lp-e/nwtsty/43/3/96", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`[{"title":"Genesis 22:2","content":"<p class=\"sl\"><span class=\"v\">` +
			`<a class=\"vl\" href=\"/wol/dx/r1/lp-e/1001070105/788\">2 </a>For God so loved the world</span></p>"}]`))
	})
	// the citation JSON lives at the locale-less path; /en/wol/pc/... is a
	// navigation redirect to the target page
	mux.HandleFunc("/wol/pc/r1/lp-e/1204433/5/0", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"items": [{"content": "<p>Jehovah loved the world of redeemable mankind.</p>",
			"title": "God So Loved the World", "url": "/en/wol/d/r1/lp-e/2014486"}]}`))
	})
	return mux
}

// wolFixture serves a fixture that lives with the wol client's own tests.
func wolFixture(t *testing.T, name string) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		b, err := os.ReadFile(filepath.Join("..", "api", "wol", "testdata", name))
		if err != nil {
			t.Errorf("fixture %s: %v", name, err)
			http.Error(w, "missing", 500)
			return
		}
		w.Write(b)
	}
}

// bibleAllMux adds what --bible-all needs: the language's bible list, the same
// chapter in a second edition, and a third edition whose page carries no verses
// — the shape of an edition that does not run to this book.
func bibleAllMux(t *testing.T) *http.ServeMux {
	mux := bibleMux(t)
	mux.HandleFunc("/en/wol/bibles/r1/lp-e", wolFixture(t, "bibles_en.html"))
	mux.HandleFunc("/en/wol/b/r1/lp-e/nwt/43/3", wolFixture(t, "chapter_john3.html"))
	mux.HandleFunc("/en/wol/b/r1/lp-e/int/43/3", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`<html><body><p>The Greek Scriptures only.</p></body></html>`))
	})
	return mux
}

func TestBibleReadAllBibles(t *testing.T) {
	out, err := runCmd(t, bibleAllMux(t), "bible", "read", "-l", "en", "-o", "raw", "--bible-all", "John 3:16")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"## John 3:16 — New World Translation of the Holy Scriptures (Study Edition) (nwtsty, 2026)",
		"## John 3:16 — New World Translation of the Holy Scriptures (nwt, 2013)",
		// the edition without the passage is named, not fatal
		"John 3:16 is not available in: int",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if n := strings.Count(out, "God loved the world so much"); n != 2 {
		t.Errorf("verse printed %d times, want 2:\n%s", n, out)
	}
}

func TestBibleReadAllBiblesJSON(t *testing.T) {
	out, err := runCmd(t, bibleAllMux(t), "bible", "read", "-l", "en", "-o", "json", "--bible-all", "John 3:16")
	if err != nil {
		t.Fatal(err)
	}
	var passages []struct {
		Ref        string `json:"ref"`
		Bible      string `json:"bible"`
		BibleTitle string `json:"bibleTitle"`
	}
	if err := json.Unmarshal([]byte(out), &passages); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	if len(passages) != 2 {
		t.Fatalf("passages = %+v", passages)
	}
	if passages[0].Bible != "nwtsty" || passages[1].Bible != "nwt" {
		t.Errorf("editions not carried into json: %+v", passages)
	}
	if passages[1].BibleTitle != "New World Translation of the Holy Scriptures (nwt, 2013)" {
		t.Errorf("title = %q", passages[1].BibleTitle)
	}
}

// A single edition is the default, and says nothing about which one it is.
func TestBibleReadSingleEditionHasNoBibleField(t *testing.T) {
	out, err := runCmd(t, bibleAllMux(t), "bible", "read", "-l", "en", "-o", "raw", "John 3:16")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "## John 3:16\n") || strings.Contains(out, "nwtsty,") {
		t.Errorf("heading names an edition:\n%s", out)
	}
}

func TestBibleReadAllBiblesRejectsBible(t *testing.T) {
	_, err := runCmd(t, bibleAllMux(t), "bible", "read", "-l", "en", "--bible-all", "--bible", "nwt", "John 3:16")
	if err == nil || !strings.Contains(err.Error(), "cannot be combined") {
		t.Fatalf("err = %v", err)
	}
}

func TestBibleRead(t *testing.T) {
	out, err := runCmd(t, bibleMux(t), "bible", "read", "-l", "en", "John 3:16")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "## John 3:16") || !strings.Contains(out, "God loved the world so much") {
		t.Fatalf("read output:\n%s", out)
	}
}

func TestBibleReadRangeText(t *testing.T) {
	out, err := runCmd(t, bibleMux(t), "bible", "read", "-l", "en", "-o", "text", "joh 3:16-17")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "John 3:16-17") || !strings.Contains(out, "did not send his Son") {
		t.Fatalf("range output:\n%s", out)
	}
	if strings.Contains(out, "<") {
		t.Errorf("html leaked:\n%s", out)
	}
}

// TestBibleReadUnfold covers the study material of the verse being read: the
// notes print under the verse, the research-guide passage it points at is
// unfolded, and the entry that names a whole article is listed instead.
func TestBibleReadUnfold(t *testing.T) {
	out, err := runCmd(t, bibleMux(t), "bible", "read", "-l", "en", "-o", "raw", "--unfold", "1", "John 3:16")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"## John 3:16",
		"God loved the world so much",
		"### Study notes",
		"**loved:**",
		"**everlasting life:**",
		// the indexes come under one heading, with none of their own
		"### Index",
		"Insight, Volume 2, page 274",
		"Jehovah loved the world of redeemable mankind",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	// a verse reads in the order its study pane does: what it says about
	// itself, then what the indexes point at, under Index
	notes := strings.Index(out, "### Study notes")
	research := strings.Index(out, "### Index")
	passage := strings.Index(out, "Jehovah loved the world of redeemable mankind")
	if notes < 0 || notes >= research || research >= passage {
		t.Errorf("notes %d, index %d, its passage %d: out of order:\n%s",
			notes, research, passage, out)
	}
	if strings.Contains(out, "### References") || strings.Contains(out, "### Research Guide") ||
		strings.Contains(out, "### Publications Index") {
		t.Errorf("the indexes come under Index alone:\n%s", out)
	}
	// an entry does not repeat the name of its index beside itself
	if strings.Contains(out, "page 274](") && strings.Contains(out, "274) (Research Guide)") {
		t.Errorf("an entry repeated the name of the index heading it sits under:\n%s", out)
	}
}

// TestBibleReadUnfoldInlinePerVerse pins where the study material of a verse
// goes: under that verse, not after the whole passage. The second verse follows
// the expansion of the first, and brings its own.
func TestBibleReadUnfoldInlinePerVerse(t *testing.T) {
	out, err := runCmd(t, bibleMux(t), "bible", "read", "-l", "en", "-o", "raw", "--unfold", "1", "joh 3:16-17")
	if err != nil {
		t.Fatal(err)
	}
	// every verse is headed, so its expansion reads as belonging to it
	for _, want := range []string{"## John 3:16-17", "### John 3:16", "### John 3:17", "#### Study notes"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	// the fixture gives verse 16 study notes and a research-guide passage and
	// verse 17 a marginal reference, so verse 16 brings the study material
	first, second := strings.Index(out, "### John 3:16\n"), strings.Index(out, "### John 3:17")
	note16 := strings.Index(out, "**loved:**")
	text17 := strings.Index(out, "did not send his Son")
	if first >= note16 || note16 >= second || second >= text17 {
		t.Errorf("verse 16 %d, its note %d, verse 17 %d, its text %d: the study material of a verse "+
			"belongs between that verse and the next:\n%s", first, note16, second, text17, out)
	}
}

// TestBibleReadUnfoldRuleClosesTheVerse pins where the rule goes: after
// everything a verse brought, parting it from the next verse, rather than
// between the verse and its own study material.
func TestBibleReadUnfoldRuleClosesTheVerse(t *testing.T) {
	out, err := runCmd(t, bibleMux(t), "bible", "read", "-l", "en", "-o", "raw", "--unfold", "1", "joh 3:16-17")
	if err != nil {
		t.Fatal(err)
	}
	rule := strings.Index(out, "\n---")
	notes := strings.Index(out, "#### Study notes")
	next := strings.Index(out, "### John 3:17")
	if rule < 0 || notes < 0 || next < 0 {
		t.Fatalf("rule %d, study notes %d, next verse %d:\n%s", rule, notes, next, out)
	}
	if notes >= rule || rule >= next {
		t.Errorf("the rule at %d belongs after the study material at %d and before the next verse at %d:\n%s",
			rule, notes, next, out)
	}
	// the last verse of a passage has nothing after it to be parted from
	if strings.Count(out, "\n---") != 1 {
		t.Errorf("want one rule, between the two verses:\n%s", out)
	}
}

// TestBibleReadUnfoldJSON keeps the expansion in the data model, not only in the
// rendered page.
func TestBibleReadUnfoldJSON(t *testing.T) {
	out, err := runCmd(t, bibleMux(t), "bible", "read", "-l", "en", "-o", "json", "--unfold", "1", "John 3:16")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `"unfold"`) || !strings.Contains(out, "Study notes") {
		t.Errorf("json missing the expansion:\n%s", out)
	}
}

// TestBibleReadWithoutUnfoldStaysBare pins that the study material is something
// --unfold asks for: reading a verse still prints the verse.
func TestBibleReadWithoutUnfoldStaysBare(t *testing.T) {
	out, err := runCmd(t, bibleMux(t), "bible", "read", "-l", "en", "John 3:16")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "Study notes") || strings.Contains(out, "References") {
		t.Errorf("unasked-for study material:\n%s", out)
	}
}

func TestBibleNotes(t *testing.T) {
	out, err := runCmd(t, bibleMux(t), "bible", "notes", "-l", "en", "John 3:16")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"## John 3:16", "**loved:**", "everlasting life"} {
		if !strings.Contains(out, want) {
			t.Errorf("notes missing %q:\n%s", want, out)
		}
	}
}

func TestBibleNotesWholeChapter(t *testing.T) {
	out, err := runCmd(t, bibleMux(t), "bible", "notes", "-l", "en", "John 3")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "**loved:**") {
		t.Fatalf("whole-chapter notes output:\n%s", out)
	}
}

func TestBibleXrefs(t *testing.T) {
	out, err := runCmd(t, bibleMux(t), "bible", "xrefs", "-l", "en", "John 3:16")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Ge 22:2, 16; Joh 1:14") {
		t.Fatalf("xrefs output:\n%s", out)
	}
}

// The unresolved references are a list in the format asked for, not markdown
// dashes in the middle of HTML.
func TestBibleXrefsHTML(t *testing.T) {
	out, err := runCmd(t, bibleMux(t), "bible", "xrefs", "-l", "en", "-o", "html", "John 3:16")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "<ul><li>Ge 22:2, 16; Joh 1:14") || strings.Contains(out, "- Ge 22:2") {
		t.Fatalf("xrefs -o html:\n%s", out)
	}
}

func TestBibleXrefsResolve(t *testing.T) {
	out, err := runCmd(t, bibleMux(t), "bible", "xrefs", "-l", "en", "-r", "John 3:16")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "For God so loved") {
		t.Fatalf("resolved xrefs output:\n%s", out)
	}
}

func TestBibleMedia(t *testing.T) {
	out, err := runCmd(t, bibleMux(t), "bible", "media", "-l", "en", "John 3:16")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Jesus explains birth") {
		t.Fatalf("media output:\n%s", out)
	}
}

// A verse picture is listed with everything the page says about it: the
// caption from the study pane, the explanation and the rights line from its
// gallery page.
func TestBibleMediaImageMetadata(t *testing.T) {
	out, err := runCmd(t, bibleMux(t), "bible", "media", "-l", "en", "John 3:17")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Roman Judge", "Description: A Roman judge", "Credit: © Example Picture Library"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	// the full-size rendition, not the thumbnail the study pane shows
	if !strings.Contains(out, "/en/wol/mp/r1/lp-e/nwtsty/2026/665") || strings.Contains(out, "/thumbnail") {
		t.Errorf("wrong image URL:\n%s", out)
	}
}

// --no-urls hides where the picture is, not what it shows.
func TestBibleMediaImageMetadataNoURLs(t *testing.T) {
	out, err := runCmd(t, bibleMux(t), "bible", "media", "-l", "en", "--no-urls", "John 3:17")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Roman Judge", "A Roman judge", "Example Picture Library"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	assertNoURLs(t, out)
}

func TestBibleResearchExcerpts(t *testing.T) {
	out, err := runCmd(t, bibleMux(t), "bible", "research", "-l", "en", "-x", "John 3:16")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"God So Loved the World", "redeemable mankind", "/en/wol/d/r1/lp-e/2014486"} {
		if !strings.Contains(out, want) {
			t.Errorf("research missing %q:\n%s", want, out)
		}
	}
}

func TestBibleBooks(t *testing.T) {
	out, err := runCmd(t, bibleMux(t), "bible", "books", "-l", "en")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, " 1. Genesis") || !strings.Contains(out, "66. Revelation") {
		t.Fatalf("books output:\n%s", out)
	}
}

// jw bible read takes the picture flags of every command with pictures:
// --image-meta lists the verse's picture with the verse it is attached to,
// the ones its gallery page relates it to, and the verse's words.
func TestBibleReadImageMeta(t *testing.T) {
	out, err := runCmd(t, bibleMux(t), "bible", "read", "-l", "en", "--image-meta", "John 3:17")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Roman Judge", "Verses: John 3:17; Ac 18:12", "In the text: "} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	// without --image-meta the listing stays short
	out, err = runCmd(t, bibleMux(t), "bible", "media", "-l", "en", "John 3:17")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "Verses:") || strings.Contains(out, "In the text:") {
		t.Errorf("--image-meta lines without the flag:\n%s", out)
	}
}
