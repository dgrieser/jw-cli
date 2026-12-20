package wol

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"

	"github.com/dgrieser/jw-cli/internal/model"
)

func chapterClient(t *testing.T) *Client {
	mux := http.NewServeMux()
	mux.HandleFunc("/en/wol/b/r1/lp-e/nwtsty/43/3", serveFile(t, "testdata/chapter_john3.html"))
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
		if r.Header.Get("X-Requested-With") != "XMLHttpRequest" {
			http.Error(w, "expected XHR", 400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		// asked without a locale, wol answers without one — in the passage's
		// own links as much as in its url
		w.Write([]byte(`{"did": 1204433, "items": [{
			"content": "<p>Jehovah loved the world of <a href=\"/wol/bc/r1/lp-e/2014486/1/0\">redeemable</a> mankind...</p>",
			"title": "God So Loved the World",
			"url": "/wol/d/r1/lp-e/2014486",
			"publicationTitle": "The Watchtower, 7/1/2014"
		}]}`))
	})
	return testClient(t, mux)
}

var cfgEN = Config{Locale: "en", Rsconf: "r1", Lp: "lp-e"}

func TestChapterVerses(t *testing.T) {
	c := chapterClient(t)
	doc, err := c.Chapter(context.Background(), cfgEN, "nwtsty", 43, 3)
	if err != nil {
		t.Fatal(err)
	}

	// single verse
	verses, err := doc.Verses(16, 16)
	if err != nil {
		t.Fatal(err)
	}
	if len(verses) != 1 || verses[0].ID != 43003016 {
		t.Fatalf("verses = %+v", verses)
	}
	if !strings.Contains(verses[0].HTML, "God loved the world so much") {
		t.Errorf("verse text missing: %s", verses[0].HTML)
	}

	// multi-segment verse is concatenated
	verses, err = doc.Verses(17, 17)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(verses[0].HTML, "did not send his Son") ||
		!strings.Contains(verses[0].HTML, "second segment") {
		t.Errorf("segments not concatenated: %s", verses[0].HTML)
	}

	// range and whole chapter
	if vs, _ := doc.Verses(16, 17); len(vs) != 2 {
		t.Errorf("range: got %d verses", len(vs))
	}
	if vs, _ := doc.Verses(0, 0); len(vs) != 2 {
		t.Errorf("whole chapter: got %d verses", len(vs))
	}
	if _, err := doc.Verses(99, 99); err == nil {
		t.Error("want error for missing verse")
	}
}

func TestStudySection(t *testing.T) {
	c := chapterClient(t)
	doc, err := c.Chapter(context.Background(), cfgEN, "nwtsty", 43, 3)
	if err != nil {
		t.Fatal(err)
	}
	sec, ok := doc.StudySection(16)
	if !ok {
		t.Fatal("study section for v16 not found")
	}
	if sec.Verse != "John 3:16" {
		t.Errorf("verse label = %q", sec.Verse)
	}
	if len(sec.Notes) != 2 || sec.Notes[0].Lemma != "loved:" {
		t.Errorf("notes = %+v", sec.Notes)
	}
	if !strings.Contains(sec.Notes[0].HTML, "a·ga·paʹo") {
		t.Errorf("note html: %s", sec.Notes[0].HTML)
	}
	if len(sec.XRefs) != 1 {
		t.Fatalf("xrefs = %+v", sec.XRefs)
	}
	x := sec.XRefs[0]
	if !strings.Contains(x.Citation, "Ge 22:2, 16") || !strings.Contains(x.SourcePath, "/marginalreference/") {
		t.Errorf("xref = %+v", x)
	}
	if len(sec.Media) != 1 {
		t.Fatalf("media = %+v", sec.Media)
	}
	m := sec.Media[0]
	if !strings.Contains(m.URL, "/thumbnail") || !strings.Contains(m.Caption, "Jesus explains birth") ||
		!strings.Contains(m.FinderLink, "lank=pub-gnj_3_VIDEO") {
		t.Errorf("media = %+v", m)
	}
	if len(sec.Research) != 3 {
		t.Fatalf("research = %+v", sec.Research)
	}
	if sec.Research[0].PCPath == "" || !strings.Contains(sec.Research[0].Title, "God So Loved") {
		t.Errorf("research[0] = %+v", sec.Research[0])
	}
	if sec.Research[1].ArticleURL == "" {
		t.Errorf("research[1] should have a direct article URL: %+v", sec.Research[1])
	}
	// the index the entry was listed under, which is what an expansion prefers
	// one of two entries for the same passage by
	if sec.Research[0].Kind != model.ResearchGuideItem {
		t.Errorf("research[0] kind = %q", sec.Research[0].Kind)
	}
	if sec.Research[2].Kind != model.PublicationIndexItem {
		t.Errorf("research[2] kind = %q", sec.Research[2].Kind)
	}

	// verse 17 has only xrefs
	sec17, ok := doc.StudySection(17)
	if !ok || len(sec17.XRefs) != 1 || len(sec17.Notes) != 0 {
		t.Errorf("sec17 = %+v ok=%v", sec17, ok)
	}
	if _, ok := doc.StudySection(99); ok {
		t.Error("no section expected for v99")
	}
}

func TestMarginalReferenceAndTooltip(t *testing.T) {
	c := chapterClient(t)
	ctx := context.Background()
	html, err := c.MarginalReference(ctx, c.hc.Base.WOL+"/en/wol/marginalreference/r1/lp-e/nwtsty/43/3/96")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, "For God so loved") {
		t.Errorf("marginal html: %s", html)
	}
	// the locale-less endpoint answers with locale-less links, which lead
	// nowhere; the locale the caller asked with goes back in
	if !strings.Contains(html, `href="/en/wol/dx/r1/lp-e/1001070105/788"`) {
		t.Errorf("the links of a marginal reference lost their locale: %s", html)
	}
	tip, err := c.Tooltip(ctx, c.hc.Base.WOL+"/en/wol/pc/r1/lp-e/1204433/5/0")
	if err != nil {
		t.Fatal(err)
	}
	if tip.Title != "God So Loved the World" || !strings.Contains(tip.ContentHTML, "loved the world of") {
		t.Errorf("tooltip = %+v", tip)
	}
	if want := c.hc.Base.WOL + "/en/wol/d/r1/lp-e/2014486"; tip.URL != want {
		t.Errorf("tooltip url = %s, want it absolute and localized as %s", tip.URL, want)
	}
	if !strings.Contains(tip.ContentHTML, `href="/en/wol/bc/r1/lp-e/2014486/1/0"`) {
		t.Errorf("the links of a citation lost their locale: %s", tip.ContentHTML)
	}
}

// Each bible-navigation link holds the full name, the abbreviation and the
// official abbreviation in adjacent spans with no whitespace between the
// tags, so they must be read per span, not via a.Text().
func TestLocalizedBookNames(t *testing.T) {
	cfgDE := Config{Locale: "de", Rsconf: "r10", Lp: "lp-x"}
	mux := http.NewServeMux()
	mux.HandleFunc("/de/wol/binav/r10/lp-x", func(w http.ResponseWriter, r *http.Request) {
		var b strings.Builder
		// the tabs above the grid come first, and end in numbers too
		b.WriteString(`<html><body><ul class="tabs"><li><a href="/de/wol/publication/r10/lp-x/nwtsty/0">EINFÜHRUNG</a></li>` +
			`<li><a href="/de/wol/publication/r10/lp-x/nwtsty/26">BÜCHER</a></li></ul>`)
		for i := 1; i <= 66; i++ {
			name, abbr, official := fmt.Sprintf("Buch%d", i), fmt.Sprintf("Bu%d.", i), fmt.Sprintf("B%d", i)
			switch i {
			case 26:
				name, abbr, official = "Hesekiel", "Hes.", "Hes"
			case 43:
				name, abbr, official = "Johannes", "Joh.", "Joh"
			}
			fmt.Fprintf(&b, `<a class="bookLink" href="/de/wol/binav/r10/lp-x/nwtsty/%d">`+
				`<div class="navIcons"><span class="icon"></span></div>`+
				`<span class="title ellipsized name">%s</span>`+
				`<span class="title ellipsized abbreviation">%s</span>`+
				`<span class="title ellipsized official">%s</span></a>`, i, name, abbr, official)
		}
		b.WriteString("</body></html>")
		w.Write([]byte(b.String()))
	})
	c := testClient(t, mux)
	names, err := c.LocalizedBookNames(context.Background(), cfgDE)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Johannes", "Joh.", "Joh"}
	if !slices.Equal(names[43], want) {
		t.Errorf("names[43] = %q, want %q", names[43], want)
	}
	// not the "BÜCHER" tab, whose link ends in 26 as well
	if want := []string{"Hesekiel", "Hes.", "Hes"}; !slices.Equal(names[26], want) {
		t.Errorf("names[26] = %q, want %q", names[26], want)
	}
}

// A link without the per-form spans still yields its text as a single name.
func TestBookNameVariantsUnstructured(t *testing.T) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(`<a title="Johannes">John</a>`))
	if err != nil {
		t.Fatal(err)
	}
	got := bookNameVariants(doc.Find("a").First())
	want := []string{"Johannes", "John"}
	if !slices.Equal(got, want) {
		t.Errorf("variants = %q, want %q", got, want)
	}
}

// A picture in the study pane points at its gallery page and names the
// full-size rendition beside the thumbnail it shows.
func TestStudySectionGalleryPicture(t *testing.T) {
	c := chapterClient(t)
	doc, err := c.Chapter(context.Background(), cfgEN, "nwtsty", 43, 3)
	if err != nil {
		t.Fatal(err)
	}
	sec, ok := doc.StudySection(17)
	if !ok {
		t.Fatal("no study section for John 3:17")
	}
	if len(sec.Media) != 1 {
		t.Fatalf("media = %+v", sec.Media)
	}
	m := sec.Media[0]
	if !strings.HasSuffix(m.URL, "/en/wol/mp/r1/lp-e/nwtsty/2026/665") {
		t.Errorf("url = %q, want the full-size rendition", m.URL)
	}
	if !strings.HasSuffix(m.ThumbnailURL, "/thumbnail") {
		t.Errorf("thumbnail = %q", m.ThumbnailURL)
	}
	if !strings.Contains(m.SourceURL, "/en/wol/gallery/r1/lp-e/nwtsty/43/1001072075") {
		t.Errorf("source = %q, want the gallery page", m.SourceURL)
	}
	if m.Caption != "Roman Judge" {
		t.Errorf("caption = %q", m.Caption)
	}
}

// GalleryItem reads what the study pane does not carry: the explanatory
// caption and the rights line.
func TestGalleryItem(t *testing.T) {
	mux := http.NewServeMux()
	var hits int
	mux.HandleFunc("/en/wol/gallery/r1/lp-e/nwtsty/43/1001072075", func(w http.ResponseWriter, r *http.Request) {
		hits++
		serveFile(t, "testdata/gallery_item.html")(w, r)
	})
	c := testClient(t, mux)
	// the fragment the study pane appends must not reach the request
	url := c.hc.Base.WOL + "/en/wol/gallery/r1/lp-e/nwtsty/43/1001072075#chapter=3"
	got, err := c.GalleryItem(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	if got.Caption != "Roman Judge" {
		t.Errorf("caption = %q", got.Caption)
	}
	if !strings.Contains(got.Description, "raised seat") {
		t.Errorf("description = %q", got.Description)
	}
	if got.Credit != "© Example Picture Library" {
		t.Errorf("credit = %q", got.Credit)
	}
	if got.Alt != "A judge on his seat" {
		t.Errorf("alt = %q", got.Alt)
	}
	if !strings.HasSuffix(got.URL, "/en/wol/mp/r1/lp-e/nwtsty/2026/665") {
		t.Errorf("url = %q", got.URL)
	}
	if got.SourceURL != url {
		t.Errorf("source = %q, want the URL it was asked for", got.SourceURL)
	}
	// the verses the page relates the picture to, then those its
	// description cites
	if want := []string{"Joh 3:17", "Ac 18:12"}; !slices.Equal(got.Verses, want) {
		t.Errorf("verses = %q, want %q", got.Verses, want)
	}
	// second call is served from the cache
	if _, err := c.GalleryItem(context.Background(), url); err != nil {
		t.Fatal(err)
	}
	if hits != 1 {
		t.Errorf("gallery page fetched %d times, want 1", hits)
	}
}

func TestBibles(t *testing.T) {
	mux := http.NewServeMux()
	hits := 0
	mux.HandleFunc("/en/wol/bibles/r1/lp-e", func(w http.ResponseWriter, r *http.Request) {
		hits++
		serveFile(t, "testdata/bibles_en.html")(w, r)
	})
	c := testClient(t, mux)

	got, err := c.Bibles(context.Background(), cfgEN)
	if err != nil {
		t.Fatal(err)
	}
	want := []BibleEdition{
		{Symbol: "nwtsty", Title: "New World Translation of the Holy Scriptures (Study Edition)", Year: "2026"},
		{Symbol: "nwt", Title: "New World Translation of the Holy Scriptures", Year: "2013"},
		{Symbol: "int", Title: "The Kingdom Interlinear Translation of the Greek Scriptures", Year: "1985"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("bibles = %+v, want %+v", got, want)
	}
	if l := got[1].Label(); l != "New World Translation of the Holy Scriptures (nwt, 2013)" {
		t.Errorf("label = %q", l)
	}

	// the list is cached, so a second call does not fetch the page again
	if _, err := c.Bibles(context.Background(), cfgEN); err != nil {
		t.Fatal(err)
	}
	if hits != 1 {
		t.Errorf("fetched the bible list %d times, want 1", hits)
	}
}

func TestBibleEditionLabel(t *testing.T) {
	for _, tc := range []struct {
		in   BibleEdition
		want string
	}{
		{BibleEdition{Symbol: "nwt"}, "nwt"},
		{BibleEdition{Symbol: "nwt", Title: "New World Translation"}, "New World Translation (nwt)"},
		{BibleEdition{Symbol: "nwt", Title: "New World Translation", Year: "2013"}, "New World Translation (nwt, 2013)"},
	} {
		if got := tc.in.Label(); got != tc.want {
			t.Errorf("Label(%+v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// The live study pane gives one item per index, holding every entry that index
// lists — and spells a single entry over several links, the publication name
// and the issue each carrying one, all pointing at the same passage. Reading
// only the first link of an item loses almost everything.
func TestStudySectionReadsEveryIndexEntry(t *testing.T) {
	const page = `<html><body><div id="article">
	<p><span id="v24-31-15-1" class="v">15 Das sagt Jehova.</span></p>
	<div id="studyDiscover">
	<div class="section" data-key="24-31-15">
	  <h3 class="title">Jeremia 31:15</h3>
	  <div class="group index collapsible">
	    <div class="header"><h4 class="title">Indexe</h4></div>
	    <ul class="content">
	      <li class="item ref-rsg"><div class="subtitle">Studienleitfaden</div>
	        <p class="su"><a href="/de/wol/pc/r10/lp-x/1204413/441/0">Antworten auf Fragen zur Bibel, Artikel 146</a></p>
	        <p class="su"><a href="/de/wol/pc/r10/lp-x/1204413/446/0">Der Wachtturm,</a><a href="/de/wol/pc/r10/lp-x/1204413/446/0"> 15. 12. 2014, S. 21</a></p>
	        <p class="su"><a href="/de/wol/d/r10/lp-x/1102014204">Einsichten, Band 2, S. 659-660</a></p>
	      </li>
	      <li class="item ref-dx"><div class="subtitle">Index der Publikationen</div>
	        <p class="sx"><a href="/de/wol/pc/r10/lp-x/1200270024/253/0">ijwbq Artikel 146;</a></p>
	        <p class="sx"><a href="/de/wol/pc/r10/lp-x/1200270024/253/2">it-1 381,</a></p>
	      </li>
	    </ul>
	  </div>
	</div></div></div></body></html>`
	mux := http.NewServeMux()
	mux.HandleFunc("/de/wol/b/r10/lp-x/nwtsty/24/31", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(page))
	})
	c := testClient(t, mux)
	cfgDE := Config{Locale: "de", Rsconf: "r10", Lp: "lp-x"}
	doc, err := c.Chapter(context.Background(), cfgDE, "nwtsty", 24, 31)
	if err != nil {
		t.Fatal(err)
	}
	sec, ok := doc.StudySection(15)
	if !ok {
		t.Fatal("no study section for verse 15")
	}
	// five links, of which two name one passage between them
	if len(sec.Research) != 5 {
		for _, item := range sec.Research {
			t.Logf("%+v", item)
		}
		t.Fatalf("research entries = %d, want 5", len(sec.Research))
	}
	if got := sec.Research[1].Title; got != "Der Wachtturm, 15. 12. 2014, S. 21" {
		t.Errorf("links onto one passage should read as one entry, got %q", got)
	}
	// a link that is not a passage is an article of its own
	if sec.Research[2].ArticleURL == "" || sec.Research[2].PCPath != "" {
		t.Errorf("research[2] = %+v, want a direct article URL", sec.Research[2])
	}
	// the index that listed an entry travels with it, in the page's own words
	for i, want := range []string{"Studienleitfaden", "Studienleitfaden", "Studienleitfaden",
		"Index der Publikationen", "Index der Publikationen"} {
		if sec.Research[i].Source != want {
			t.Errorf("research[%d] source = %q, want %q", i, sec.Research[i].Source, want)
		}
	}
	if sec.Research[0].Kind != model.ResearchGuideItem || sec.Research[4].Kind != model.PublicationIndexItem {
		t.Errorf("kinds = %q, %q", sec.Research[0].Kind, sec.Research[4].Kind)
	}
}
