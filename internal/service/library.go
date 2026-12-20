package service

import (
	"strings"

	"github.com/dgrieser/jw-cli/internal/api/wol"
	"github.com/dgrieser/jw-cli/internal/model"
)

// LibraryKindOf is the kind of the library page a path names: the categories
// of the tree are all below "all-publications", and every other path is a
// publication ("lff", "lff/21", "w/2024/5").
func LibraryKindOf(path string) string {
	path = strings.Trim(path, "/")
	if path == "" || path == "all-publications" || strings.HasPrefix(path, "all-publications/") {
		return wol.LibraryKind
	}
	return wol.PublicationKind
}

// LibraryToResults lists a page of the publication tree as rows: the parts
// of a publication split over several pages first, then the cards of every
// group. A row that leads further down the tree is of the kind of the page it
// leads to (library, publication) and carries its path as Context; a document
// is an article with its docid.
func LibraryToResults(p wol.LibraryPage) []model.Result {
	var out []model.Result
	for _, t := range p.Tabs {
		if t.Selected {
			continue
		}
		out = append(out, model.Result{Kind: wol.PublicationKind, Title: t.Title, Context: t.Path})
	}
	for _, g := range p.Groups {
		for _, c := range g.Cards {
			r := model.Result{Title: c.Title, Snippet: c.Subtitle, WOLLink: c.URL, ImageURL: c.Thumbnail}
			switch c.Kind {
			case wol.LibraryKind, wol.PublicationKind:
				r.Kind, r.Context = c.Kind, c.Path
			default:
				r.Kind, r.DocID, r.Context = "article", c.DocID, g.Title
			}
			if r.Title == "" {
				r.Title, r.Snippet = r.Snippet, ""
			}
			out = append(out, r)
		}
	}
	return out
}
