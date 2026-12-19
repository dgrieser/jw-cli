package jworg

import (
	"cmp"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/dgrieser/jw-cli/internal/api/pubmedia"
	"github.com/dgrieser/jw-cli/internal/httpx"
)

// Much of www.jw.org is in no publication of the Online Library and in no
// category of the media library: the news, the articles of "Bible Teachings"
// and "About Us" that no article series collects, the medical library, the
// pages of each country, the help for the site and the apps. jw.org lists no
// tree of them either — its navigation is menus — but it publishes a sitemap
// of every page in a language (/{locale}/sitemap.xml), whose addresses are the
// site's own tree: /en/news/region/albania/Major-Earthquake-Strikes-Albania/.
// The site's pages are browsed as that tree: a page whose address others sit
// below is a section of them.
//
// The sitemap names its pages by address alone. A page is titled after the
// last part of its address — the words of the language, spelled as jw.org
// spells them in addresses — until it is read.

// SiteLink is one page of the site tree.
type SiteLink struct {
	// Path is the page's address below the language, unescaped and without
	// slashes at either end ("news/region/albania"); "" is the home page.
	Path  string `json:"path"`
	Title string `json:"title"`
	URL   string `json:"url"`
	// LastMod is when the sitemap says the page last changed.
	LastMod string `json:"lastmod,omitempty"`
	// Pages is the number of pages below it, all levels down: a section has
	// some.
	Pages int `json:"pages,omitempty"`
}

// SitePage is one page of the site tree and the pages directly below it:
// the sections first, then the pages, each in the order of their titles —
// the pages of a section whose pages change (the news) newest first.
type SitePage struct {
	SiteLink
	// Parent is the page one level up; nil at the top.
	Parent   *SiteLink  `json:"parent,omitempty"`
	Sections []SiteLink `json:"sections,omitempty"`
	Links    []SiteLink `json:"links,omitempty"`
}

// siteNode is one page of the sitemap as it is kept.
type siteNode struct {
	LastMod  string   `json:"m,omitempty"`
	Children []string `json:"c,omitempty"` // the last parts of the paths below
	Pages    int      `json:"n,omitempty"`
}

// siteIndex is a language's sitemap as a tree, by path.
type siteIndex map[string]siteNode

// SitemapURL is the sitemap of jw.org in a language.
func (c *Client) SitemapURL(locale string) string {
	return c.hc.Base.JWOrg + "/" + url.PathEscape(locale) + "/sitemap.xml"
}

// pageURL is the address of a page of the tree.
func (c *Client) pageURL(locale, path string) string {
	u := c.hc.Base.JWOrg + "/" + url.PathEscape(locale) + "/"
	if path == "" {
		return u
	}
	segs := strings.Split(path, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return u + strings.Join(segs, "/") + "/"
}

// sitemap reads a language's sitemap, kept until it changes upstream.
func (c *Client) sitemap(ctx context.Context, locale string) (siteIndex, error) {
	u := c.SitemapURL(locale)
	return httpx.Memo(ctx, c.cache, "sitemap1-"+u, func(ctx context.Context) (siteIndex, error) {
		body, err := c.hc.GetText(ctx, u, nil)
		if err != nil {
			return nil, err
		}
		return parseSitemap(body, locale)
	})
}

// parseSitemap makes the tree of a sitemap's addresses below /{locale}/.
func parseSitemap(body, locale string) (siteIndex, error) {
	var set struct {
		URLs []struct {
			Loc     string `xml:"loc"`
			LastMod string `xml:"lastmod"`
		} `xml:"url"`
	}
	if err := xml.Unmarshal([]byte(body), &set); err != nil {
		return nil, fmt.Errorf("sitemap: %w", err)
	}
	idx := siteIndex{}
	prefix := "/" + strings.ToLower(locale) + "/"
	for _, e := range set.URLs {
		path, ok := sitePath(e.Loc, prefix)
		if !ok {
			continue
		}
		n := idx[path]
		n.LastMod = e.LastMod
		idx[path] = n
		// every page above it is a section, listed or not
		for child := path; child != ""; {
			parent, last := splitLast(child)
			p := idx[parent]
			if !slices.Contains(p.Children, last) {
				p.Children = append(p.Children, last)
			}
			idx[parent] = p
			child = parent
		}
	}
	if len(idx) == 0 {
		return nil, errors.New("sitemap: no pages")
	}
	var count func(path string) int
	count = func(path string) int {
		n := idx[path]
		total := 0
		for _, c := range n.Children {
			total += 1 + count(joinPath(path, c))
		}
		n.Pages = total
		idx[path] = n
		return total
	}
	count("")
	return idx, nil
}

// sitePath is the path of a sitemap address below prefix ("/en/"), false for
// one elsewhere.
func sitePath(loc, prefix string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(loc))
	if err != nil {
		return "", false
	}
	p := u.Path
	if !strings.HasPrefix(strings.ToLower(p+"/"), prefix) {
		return "", false
	}
	return strings.Trim(p[min(len(p), len(prefix)-1):], "/"), true
}

func splitLast(path string) (parent, last string) {
	if i := strings.LastIndexByte(path, '/'); i >= 0 {
		return path[:i], path[i+1:]
	}
	return "", path
}

func joinPath(parent, child string) string {
	if parent == "" {
		return child
	}
	return parent + "/" + child
}

// Site reads one page of jw.org's site tree in the language of locale ("en",
// "de"): path is below the language, "" the top.
func (c *Client) Site(ctx context.Context, locale, path string) (SitePage, error) {
	idx, err := c.sitemap(ctx, locale)
	if err != nil {
		return SitePage{}, err
	}
	path = strings.Trim(path, "/")
	n, ok := idx[path]
	if !ok {
		return SitePage{}, fmt.Errorf("%w: jw.org has no page %q", pubmedia.ErrNotFound, path)
	}
	page := SitePage{SiteLink: c.siteLink(locale, path, n)}
	if path != "" {
		parent, _ := splitLast(path)
		p := c.siteLink(locale, parent, idx[parent])
		page.Parent = &p
	}
	for _, child := range n.Children {
		cp := joinPath(path, child)
		link := c.siteLink(locale, cp, idx[cp])
		if link.Pages > 0 {
			page.Sections = append(page.Sections, link)
		} else {
			page.Links = append(page.Links, link)
		}
	}
	byTitle := func(a, b SiteLink) int { return strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title)) }
	slices.SortStableFunc(page.Sections, byTitle)
	if changing(page.Links) {
		slices.SortStableFunc(page.Links, func(a, b SiteLink) int {
			return cmp.Or(strings.Compare(b.LastMod, a.LastMod), byTitle(a, b))
		})
	} else {
		slices.SortStableFunc(page.Links, byTitle)
	}
	return page, nil
}

// changing reports whether the pages were changed on different days: a
// section of pages that are added to (the news) rather than of pages the
// site rewrote all at once.
func changing(links []SiteLink) bool {
	days := map[string]bool{}
	for _, l := range links {
		if len(l.LastMod) >= 10 {
			days[l.LastMod[:10]] = true
		}
	}
	return len(days) > 1
}

func (c *Client) siteLink(locale, path string, n siteNode) SiteLink {
	return SiteLink{Path: path, Title: SiteTitle(path), URL: c.pageURL(locale, path), LastMod: n.LastMod, Pages: n.Pages}
}

// SiteTitle is a page's title as its address spells it: the last part of the
// path, its hyphens spaces, "jw" JW. An address without capitals gets one
// on each word ("Nutzungsbedingungen JW Library" from
// "nutzungsbedingungen-jw-library"); one with keeps its own, but for the
// first letter. The home page is jw.org.
func SiteTitle(path string) string {
	if path == "" {
		return "jw.org"
	}
	_, last := splitLast(path)
	if un, err := url.PathUnescape(last); err == nil {
		last = un
	}
	// zero-width joiners and non-joiners jw.org leaves in some addresses
	last = strings.Map(func(r rune) rune {
		if r == '\u200c' || r == '\u200d' || r == '\u200b' {
			return -1
		}
		return r
	}, last)
	words := strings.FieldsFunc(last, func(r rune) bool { return r == '-' || r == '_' })
	// an address written in capitals keeps them ("Preaching-the-Good-News");
	// one without any gets one on each word
	cased := strings.IndexFunc(last, unicode.IsUpper) >= 0
	for i, w := range words {
		if strings.EqualFold(w, "jw") {
			words[i] = "JW"
		} else if r, size := utf8.DecodeRuneInString(w); unicode.IsLower(r) && (i == 0 || !cased) {
			words[i] = string(unicode.ToUpper(r)) + w[size:]
		}
	}
	return strings.Join(words, " ")
}
