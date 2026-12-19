package service

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/dgrieser/jw-cli/internal/api/jworg"
	"github.com/dgrieser/jw-cli/internal/model"
)

// Site reads one page of jw.org's site tree (jworg.Site) in the language:
// the pages of jw.org that neither the Online Library's publications nor the
// media library's categories reach — the news, the medical library, the
// countries, the help — along with the rest of the site.
func (s *Service) Site(ctx context.Context, lng model.Language, path string) (jworg.SitePage, error) {
	return s.JWOrg.Site(ctx, siteLocale(lng), SitePath(path, siteLocale(lng)))
}

// siteLocale is the language part of jw.org's addresses in the language.
func siteLocale(lng model.Language) string {
	return strings.ToLower(firstNonEmptyString(lng.Locale, "en"))
}

// SitePath is the path of the site tree a page address names: a path as it
// is ("news/region"), or a jw.org address in the language, whose language
// part is taken off.
func SitePath(arg, locale string) string {
	arg = strings.TrimSpace(arg)
	if u, err := url.Parse(arg); err == nil && u.Host != "" {
		arg = u.Path
		if un, err := url.PathUnescape(arg); err == nil {
			arg = un
		}
		arg = strings.Trim(arg, "/")
		switch lower := strings.ToLower(arg); {
		case lower == strings.ToLower(locale):
			arg = ""
		case strings.HasPrefix(lower, strings.ToLower(locale)+"/"):
			arg = arg[len(locale)+1:]
		}
	}
	return strings.Trim(arg, "/")
}

// SiteToResults lists a page of the site tree: its sections, each with the
// number of pages below it, then its pages, each with the day it last
// changed.
func SiteToResults(p jworg.SitePage, pagesFormat string) []model.Result {
	out := make([]model.Result, 0, len(p.Sections)+len(p.Links))
	for _, l := range p.Sections {
		out = append(out, model.Result{
			Kind:    "section",
			Title:   l.Title,
			Snippet: fmt.Sprintf(pagesFormat, l.Pages),
			Context: l.Path,
			JWLink:  l.URL,
		})
	}
	for _, l := range p.Links {
		r := model.Result{Kind: "article", Title: l.Title, JWLink: l.URL}
		if len(l.LastMod) >= 10 {
			r.Context = l.LastMod[:10]
		}
		out = append(out, r)
	}
	return out
}
