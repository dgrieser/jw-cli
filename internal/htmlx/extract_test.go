package htmlx

import (
	"slices"
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"
)

func parseSel(t *testing.T, fragment string) *goquery.Selection {
	t.Helper()
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(fragment))
	if err != nil {
		t.Fatal(err)
	}
	return doc.Selection
}

// A wol figure: the illustration, the rights line beside it, the caption below
// it. The pixel size is stated on the tag.
const wolFigure = `<div class="bodyTxt"><figure>
<img src="/en/wol/mp/r1/lp-e/wcg/2025/297" alt="An archaeologist examining clay beehives." width="1200" height="675"/>
<p class="imgCredit">Institute of Archaeology © Tel Rehov Excavations</p>
<figcaption><p>Clay beehives in Israel</p></figcaption>
</figure></div>`

func TestImagesMetadata(t *testing.T) {
	imgs := Images(parseSel(t, wolFigure), "https://wol.jw.org")
	if len(imgs) != 1 {
		t.Fatalf("got %d images, want 1: %+v", len(imgs), imgs)
	}
	got := imgs[0]
	if got.URL != "https://wol.jw.org/en/wol/mp/r1/lp-e/wcg/2025/297" {
		t.Errorf("url = %q", got.URL)
	}
	if got.Caption != "Clay beehives in Israel" {
		t.Errorf("caption = %q", got.Caption)
	}
	if got.Alt != "An archaeologist examining clay beehives." {
		t.Errorf("alt = %q", got.Alt)
	}
	if got.Credit != "Institute of Archaeology © Tel Rehov Excavations" {
		t.Errorf("credit = %q", got.Credit)
	}
	if got.Width != 1200 || got.Height != 675 {
		t.Errorf("size = %dx%d, want 1200x675", got.Width, got.Height)
	}
}

// A jw.org figure states nothing on a tag: the source, the alt text and the
// zoom size are data attributes of a responsive span, and the credit is a
// sibling paragraph.
const jworgFigure = `<div class="bodyTxt"><figure>
<span class="jsRespImg" data-img-att-alt="A map of the journey"
  data-img-size-lg="https://cms-imgp.example/x_lg.jpg"
  data-zoom="https://cms-imgp.example/x_xl.jpg" data-zoom-width="1600" data-zoom-height="900">
  <noscript><img src="https://assets.example/x_xs.jpg" alt="A map of the journey"></noscript>
</span>
<p class="p52 imgCredit">© Example Picture Library</p>
</figure></div>`

func TestImagesResponsiveSpan(t *testing.T) {
	imgs := Images(parseSel(t, jworgFigure), "https://www.jw.org")
	if len(imgs) != 1 {
		t.Fatalf("got %d images, want 1: %+v", len(imgs), imgs)
	}
	got := imgs[0]
	if got.URL != "https://cms-imgp.example/x_xl.jpg" {
		t.Errorf("url = %q, want the zoom rendition", got.URL)
	}
	if got.Alt != "A map of the journey" {
		t.Errorf("alt = %q", got.Alt)
	}
	if got.Credit != "© Example Picture Library" {
		t.Errorf("credit = %q", got.Credit)
	}
	if got.Width != 1600 || got.Height != 900 {
		t.Errorf("size = %dx%d, want 1600x900", got.Width, got.Height)
	}
}

// Two figures in a row: neither may borrow the other's caption or credit.
func TestImagesMetadataStaysWithItsFigure(t *testing.T) {
	const two = `<div class="bodyTxt">
<figure><img src="/a.jpg" alt="a"/><p class="imgCredit">Credit A</p><figcaption>Caption A</figcaption></figure>
<figure><img src="/b.jpg" alt="b"/></figure>
</div>`
	imgs := Images(parseSel(t, two), "https://wol.jw.org")
	if len(imgs) != 2 {
		t.Fatalf("got %d images, want 2", len(imgs))
	}
	if imgs[0].Credit != "Credit A" || imgs[0].Caption != "Caption A" {
		t.Errorf("first figure: %+v", imgs[0])
	}
	if imgs[1].Credit != "" || imgs[1].Caption != "" {
		t.Errorf("second figure borrowed metadata: %+v", imgs[1])
	}
}

// A citation whose link spells only what changes from the one before it is
// listed as the full reference; one naming its book stands as it is.
func TestScriptureRefsContinue(t *testing.T) {
	const wolDoc = `<p>(<a href="/en/wol/bc/r1/lp-e/1/7/0" data-bid="8-1" class="b">Nu 14:5,</a>
<a href="/en/wol/bc/r1/lp-e/1/7/1" data-bid="8-2" class="b">20-38</a>;
<a href="/en/wol/bc/r1/lp-e/1/8/0" data-bid="9-1" class="b">1 Sam. 18:5</a>,
<a href="/en/wol/bc/r1/lp-e/1/8/1" data-bid="9-2" class="b">9-11</a>;
<a href="/en/wol/bc/r1/lp-e/1/9/0" data-bid="10-1" class="b">Ps. 83</a>,
<a href="/en/wol/bc/r1/lp-e/1/9/1" data-bid="10-2" class="b">84</a>;
<a href="/en/wol/bc/r1/lp-e/1/10/0" data-bid="11-1" class="b">Pr 8:30–9:2</a>,
<a href="/en/wol/bc/r1/lp-e/1/10/1" data-bid="11-2" class="b">6</a>)</p>`
	refs := ScriptureRefs(parseSel(t, wolDoc), "https://wol.jw.org")
	want := []string{"Nu 14:5", "Nu 14:20-38", "1 Sam. 18:5", "1 Sam. 18:9-11", "Ps. 83", "Ps. 84", "Pr 8:30–9:2", "Pr 9:6"}
	if len(refs) != len(want) {
		t.Fatalf("got %d references, want %d: %+v", len(refs), len(want), refs)
	}
	for i, w := range want {
		if refs[i].Text != w {
			t.Errorf("reference %d = %q, want %q", i, refs[i].Text, w)
		}
	}
	if refs[1].BID != "8-2" || refs[1].BCPath != "https://wol.jw.org/en/wol/bc/r1/lp-e/1/7/1" {
		t.Errorf("continued reference lost its link: %+v", refs[1])
	}
}

func TestCompleteCitation(t *testing.T) {
	for _, c := range []struct{ text, prev, want string }{
		{"20-38", "", "20-38"}, // nothing to lend it the rest
		{"John 3:16", "Nu 14:5", "John 3:16"},
		{"2 John 5", "Nu 14:5", "2 John 5"},
		{"6:31-34", "Mark 1:40, 41", "Mark 6:31-34"},
		{"5, 6", "Isaiah 35:1", "Isaiah 35:5, 6"},
		{"16", "約翰福音3：15", "約翰福音3：16"}, // the full-width colon
	} {
		if got := completeCitation(c.text, c.prev); got != c.want {
			t.Errorf("completeCitation(%q, %q) = %q, want %q", c.text, c.prev, got, c.want)
		}
	}
}

// A study article as wol has it: numbered paragraphs, a picture whose
// caption points to the one it illustrates, and one that points nowhere.
const wolStudy = `<div id="article">
<p class="qu">3. What did Isaiah foretell?</p>
<p data-pid="10"><span class="parNum" data-pnum="3"><strong><sup>3</sup></strong></span> Isaiah foretold the increase. <strong>(Read</strong> <a href="/en/wol/bc/r1/lp-e/1/3/0" data-bid="4-1" class="b">Isaiah 60:22</a>.)<a class="fn" data-fnid="1" href="/fn">a</a> It came true.</p>
<p data-pid="11"><span class="parNum" data-pnum="4"><strong><sup>4</sup></strong></span> Why does it matter?</p>
<div><figure>
<img src="/en/wol/mp/r1/lp-e/w26/2026/598" alt="A graph"/>
<figcaption><p>Miraculous growth (See paragraph 3)</p></figcaption>
</figure></div>
<p data-pid="12"><span class="parNum" data-pnum="5"><strong><sup>5</sup></strong></span> We love one another. (<a href="/en/wol/bc/r1/lp-e/1/5/0" data-bid="5-1" class="b">John 13:35</a>)</p>
<div><figure><img src="/en/wol/mp/r1/lp-e/w26/2026/600"/></figure></div>
<p data-pid="13"><span class="parNum" data-pnum="6"><strong><sup>6</sup></strong></span> So we keep on.</p>
</div>`

func TestImagesContext(t *testing.T) {
	imgs := Images(parseSel(t, wolStudy), "https://wol.jw.org")
	if len(imgs) != 2 {
		t.Fatalf("got %d images, want 2: %+v", len(imgs), imgs)
	}
	// the paragraph the caption points to, without its number and its
	// footnote's marker, and the verse it cites
	if want := "Isaiah foretold the increase. (Read Isaiah 60:22.) It came true."; imgs[0].Context != want {
		t.Errorf("context = %q, want %q", imgs[0].Context, want)
	}
	if want := []string{"Isaiah 60:22"}; !slices.Equal(imgs[0].Verses, want) {
		t.Errorf("verses = %q, want %q", imgs[0].Verses, want)
	}
	// a picture pointing nowhere: the paragraphs around it
	if want := "We love one another. (John 13:35) … So we keep on."; imgs[1].Context != want {
		t.Errorf("context = %q, want %q", imgs[1].Context, want)
	}
	if want := []string{"John 13:35"}; !slices.Equal(imgs[1].Verses, want) {
		t.Errorf("verses = %q, want %q", imgs[1].Verses, want)
	}
}

func TestVerseText(t *testing.T) {
	verse := `<a class="cl vx vp study" href="/x"><strong>2</strong> </a>Now in those days<a class="b" data-bid="75-1" href="/b">+</a> a decree went out.<a class="fn" href="/f">*</a>`
	if got, want := VerseText(verse), "Now in those days a decree went out."; got != want {
		t.Errorf("VerseText = %q, want %q", got, want)
	}
}
