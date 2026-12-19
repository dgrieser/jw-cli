package server

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/dgrieser/jw-cli/internal/api/jworg"
	"github.com/dgrieser/jw-cli/internal/service"
)

// The publications pages lead, besides wol's categories, into jw.org's own
// pages as its sitemap lays them out (jworg.Site): the news, the medical
// library, the countries, the help — what no publication and no media
// category reaches. A section lists its sections, then its pages; a page
// opens in the reader.

// siteHref is the browser's page of a path of the site tree.
func siteHref(path string, page basePage) string {
	if path == "" {
		return page.WithLang("/pub/site")
	}
	segs := strings.Split(path, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return page.WithLang("/pub/site/" + strings.Join(segs, "/"))
}

func (s *Server) uiPubSite(w http.ResponseWriter, r *http.Request) {
	lng, err := s.language(r)
	if err != nil {
		s.failUI(w, r, err)
		return
	}
	path := strings.Trim(r.PathValue("path"), "/")
	site, err := s.svc.Site(r.Context(), lng, path)
	if err != nil {
		// a path the language's site does not have — the words of another
		// language — leads back to the top of the tree
		if status, _ := classify(r.Context(), err); status == http.StatusNotFound && path != "" {
			http.Redirect(w, r, s.base(r, "").WithLang("/pub/site"), http.StatusSeeOther)
			return
		}
		s.failUI(w, r, err)
		return
	}
	txt := text(lng)
	page := pubPage{basePage: s.base(r, site.Title).withSite(site.URL), Heading: site.Title}
	page.Crumbs = []crumb{{Label: txt.UINavPublications, Href: page.WithLang("/pub")}}
	if site.Path != "" {
		page.Crumbs = append(page.Crumbs, crumb{Label: txt.SiteSection, Href: siteHref("", page.basePage)})
		segs := strings.Split(site.Path, "/")
		for i := 1; i < len(segs) && len(page.Crumbs) < maxCrumbs; i++ {
			up := strings.Join(segs[:i], "/")
			page.Crumbs = append(page.Crumbs, crumb{Label: jworg.SiteTitle(up), Href: siteHref(up, page.basePage)})
		}
		page.Crumbs = withHere(page.Crumbs, page.Heading)
	} else {
		page.Heading = txt.SiteSection
	}
	page.Groups = siteGroups(site, txt.SitePages, page.basePage)
	s.render(w, http.StatusOK, "pub", page)
}

// siteGroups lays out a page of the site tree: its sections as a list of
// links, each with the number of pages below it, and its pages as a table
// of contents, each under the day it last changed.
func siteGroups(site jworg.SitePage, pagesFormat string, page basePage) []pubGroup {
	var sections, pages pubGroup
	for _, r := range service.SiteToResults(site, pagesFormat) {
		if r.Kind == "section" {
			sections.Chips = append(sections.Chips, pubTile{Title: r.Title, Subtitle: r.Snippet, Href: siteHref(r.Context, page)})
			continue
		}
		pages.Docs = append(pages.Docs, pubTile{Title: r.Context, Subtitle: r.Title, Href: articleHref(r.JWLink, page.Lang)})
	}
	var out []pubGroup
	for _, g := range []pubGroup{sections, pages} {
		if len(g.Chips) > 0 || len(g.Docs) > 0 {
			out = append(out, g)
		}
	}
	return out
}

// apiPubSite is one page of jw.org's site tree as JSON: the top with no
// path, a section or page below it with one.
func (s *Server) apiPubSite(w http.ResponseWriter, r *http.Request) {
	lng, err := s.language(r)
	if err != nil {
		failJSON(w, r, err)
		return
	}
	site, err := s.svc.Site(r.Context(), lng, r.PathValue("path"))
	if err != nil {
		failJSON(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, site)
}
