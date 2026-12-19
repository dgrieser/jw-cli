package mediator

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"sync"

	"github.com/dgrieser/jw-cli/internal/api/pubmedia"
	"github.com/dgrieser/jw-cli/internal/httpx"
	"github.com/dgrieser/jw-cli/internal/model"
)

// The mediator does not list every category it has. Each category carries
// tags that keep it off some clients ("WWWExclude", "JWLExclude", ...), and
// some are listed by none: the conventions of past years, their audio, the
// dramatic Bible readings, the audio dramas, the soundtracks, the audio of
// the monthly programs, the whiteboard animations. They are read by their
// keys all the same — the mediator answers for them — but a walk down the
// tree it lists never reaches them, nor several hundred media that are in no
// other category.
//
// The JW Library app does not walk that tree: it reads a catalog of all the
// media of a language, which names every category, listed or not, with its
// parent and its media (app.jw-cdn.org/catalogs/media/{lang}.json.gz). The
// catalog is what completes the tree here: a category's subcategories are
// the ones the mediator lists followed by the ones only the catalog names
// under it, and the top of the tree gains the catalog's own top categories.
// A category the catalog names and the mediator does not have
// ("LatestAudioVideo") is made of the catalog's list of its media, each read
// from the mediator.
//
// The catalog is an addition, never a condition: one that cannot be read
// leaves the tree as the mediator lists it.

// catalogCategory is one category of the media catalog, without its
// subcategories: those are in catalogIndex.Children.
type catalogCategory struct {
	Key    string                       `json:"key"`
	Name   string                       `json:"name"`
	Type   string                       `json:"type"`
	Images map[string]map[string]string `json:"images,omitempty"`
	Parent string                       `json:"parent,omitempty"`
	// Media are the LANKs of the category's media, in the catalog's order.
	Media []string `json:"media,omitempty"`
}

// catalogIndex is the category tree of a media catalog.
type catalogIndex struct {
	Categories map[string]catalogCategory `json:"categories"`
	// Children are the keys of the subcategories of each category, in the
	// catalog's order; "" holds the top categories.
	Children map[string][]string `json:"children"`
}

// catalogURL is the media catalog of a language, empty when the client knows
// no place to read catalogs from.
func (c *Client) catalogURL(lang string) string {
	if c.hc.Base.App == "" {
		return ""
	}
	return c.hc.Base.App + "/catalogs/media/" + url.PathEscape(lang) + ".json.gz"
}

// catalog reads the category tree of the language's media catalog. Kept until
// the catalog changes upstream.
func (c *Client) catalog(ctx context.Context, lang string) (catalogIndex, error) {
	u := c.catalogURL(lang)
	if u == "" {
		return catalogIndex{}, errors.New("mediator: no media catalog")
	}
	return httpx.Memo(ctx, c.cache, "mediacatalog2-"+u, func(ctx context.Context) (catalogIndex, error) {
		body, err := c.hc.GetText(ctx, u, nil)
		if err != nil {
			return catalogIndex{}, err
		}
		return parseCatalog([]byte(body))
	})
}

// wireCatalogCategory is a category as the catalog writes it: with its
// subcategories nested, and its media by their keys in the catalog's
// language.
type wireCatalogCategory struct {
	Key           string                       `json:"key"`
	Name          string                       `json:"name"`
	Type          string                       `json:"type"`
	Images        map[string]map[string]string `json:"images"`
	Media         []string                     `json:"media"`
	Subcategories []wireCatalogCategory        `json:"subcategories"`
}

// parseCatalog reads the categories of a media catalog: gzipped JSON, one
// record a line, of which the categories are the ones of type "category".
// The catalog is read as is when it is not gzipped.
func parseCatalog(body []byte) (catalogIndex, error) {
	var r = bytes.NewReader(body)
	var lines *bufio.Scanner
	if zr, err := gzip.NewReader(r); err == nil {
		defer func() { _ = zr.Close() }()
		lines = bufio.NewScanner(zr)
	} else {
		lines = bufio.NewScanner(bytes.NewReader(body))
	}
	lines.Buffer(make([]byte, 0, 1<<20), 16<<20)
	idx := catalogIndex{Categories: map[string]catalogCategory{}, Children: map[string][]string{}}
	var add func(w wireCatalogCategory, parent string)
	add = func(w wireCatalogCategory, parent string) {
		if w.Key == "" {
			return
		}
		if _, seen := idx.Categories[w.Key]; seen {
			return
		}
		images := w.Images
		if len(images) == 0 {
			images = nil
		}
		idx.Categories[w.Key] = catalogCategory{
			Key: w.Key, Name: w.Name, Type: w.Type, Images: images,
			Parent: parent, Media: w.Media,
		}
		idx.Children[parent] = append(idx.Children[parent], w.Key)
		for _, s := range w.Subcategories {
			add(s, w.Key)
		}
	}
	// the catalog names a category's media by their keys in its language
	// ("pub-jwb-144_E_1_VIDEO"); a media item says which LANK that is
	lanks := map[string]string{}
	for lines.Scan() {
		line := lines.Bytes()
		if bytes.Contains(line, []byte(`"media-item"`)) {
			var rec struct {
				Type string `json:"type"`
				O    struct {
					LANK       string `json:"languageAgnosticNaturalKey"`
					NaturalKey string `json:"naturalKey"`
				} `json:"o"`
			}
			if json.Unmarshal(line, &rec) == nil && rec.Type == "media-item" && rec.O.NaturalKey != "" && rec.O.LANK != "" {
				lanks[rec.O.NaturalKey] = rec.O.LANK
			}
			continue
		}
		if !bytes.Contains(line, []byte(`"category"`)) {
			continue
		}
		var rec struct {
			Type string              `json:"type"`
			O    wireCatalogCategory `json:"o"`
		}
		if err := json.Unmarshal(line, &rec); err != nil || rec.Type != "category" {
			continue
		}
		add(rec.O, "")
	}
	if err := lines.Err(); err != nil {
		return catalogIndex{}, fmt.Errorf("media catalog: %w", err)
	}
	for key, c := range idx.Categories {
		for i, m := range c.Media {
			if lank, ok := lanks[m]; ok {
				c.Media[i] = lank
			}
		}
		idx.Categories[key] = c
	}
	if len(idx.Categories) == 0 {
		return catalogIndex{}, errors.New("media catalog: no categories")
	}
	return idx, nil
}

// unlisted are the categories the catalog names under parent ("" for the top
// of the tree) that are not among listed, in the catalog's order.
func (idx catalogIndex) unlisted(parent string, listed []model.Category) []catalogCategory {
	var out []catalogCategory
	for _, key := range idx.Children[parent] {
		if !slices.ContainsFunc(listed, func(c model.Category) bool { return c.Key == key }) {
			out = append(out, idx.Categories[key])
		}
	}
	return out
}

// withUnlisted completes the subcategories of parent ("" for the top of the
// tree) with those only the catalog names under it, read as the listed ones
// come: with their media. One that cannot be read is left out.
func (c *Client) withUnlisted(ctx context.Context, lang, parent string, listed []model.Category) []model.Category {
	idx, err := c.catalog(ctx, lang)
	if err != nil {
		return listed
	}
	extra := idx.unlisted(parent, listed)
	if len(extra) == 0 {
		return listed
	}
	read := make([]*model.Category, len(extra))
	var wg sync.WaitGroup
	for i, cc := range extra {
		wg.Go(func() {
			cat, err := c.category(ctx, lang, cc.Key, 0, 0)
			if err != nil {
				return
			}
			cat.Subcategories = nil // as a listed subcategory comes
			read[i] = &cat
		})
	}
	wg.Wait()
	out := slices.Clone(listed)
	for _, cat := range read {
		if cat != nil {
			out = append(out, *cat)
		}
	}
	return out
}

// fromCatalog makes a category the mediator does not have of what the
// catalog says of it: its name and its media, read one by one from the
// mediator — limit of them from offset, all when limit is 0. A medium the
// mediator does not have is left out.
func (c *Client) fromCatalog(ctx context.Context, lang, key string, limit, offset int) (model.Category, error) {
	idx, err := c.catalog(ctx, lang)
	if err != nil {
		return model.Category{}, notFound(fmt.Sprintf("category %q not found", key))
	}
	cc, ok := idx.Categories[key]
	if !ok {
		return model.Category{}, notFound(fmt.Sprintf("category %q not found", key))
	}
	cat := model.Category{Key: cc.Key, Name: cc.Name, Type: cc.Type, Images: cc.Images, Total: len(cc.Media)}
	if p, ok := idx.Categories[cc.Parent]; ok {
		cat.Parent = &model.CategoryRef{Key: p.Key, Name: p.Name}
	}
	for _, sub := range idx.Children[key] {
		s := idx.Categories[sub]
		cat.Subcategories = append(cat.Subcategories, model.Category{Key: s.Key, Name: s.Name, Type: s.Type, Images: s.Images})
	}
	lanks := cc.Media
	if offset > 0 {
		lanks = lanks[min(offset, len(lanks)):]
	}
	if limit > 0 && limit < len(lanks) {
		lanks = lanks[:limit]
	}
	media := make([]*model.MediaItem, len(lanks))
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i, lank := range lanks {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			if m, err := c.MediaItem(ctx, lang, lank); err == nil {
				media[i] = &m
			}
		})
	}
	wg.Wait()
	for _, m := range media {
		if m != nil {
			cat.Media = append(cat.Media, *m)
		}
	}
	return cat, nil
}

// isNotFound reports whether err is the mediator not having what was asked.
func isNotFound(err error) bool { return errors.Is(err, pubmedia.ErrNotFound) }

// catalogInfo is a category's name and parent as the media catalog names
// them, for one the mediator does not have.
func (c *Client) catalogInfo(ctx context.Context, lang, key string) (model.Category, bool) {
	idx, err := c.catalog(ctx, lang)
	if err != nil {
		return model.Category{}, false
	}
	cc, ok := idx.Categories[key]
	if !ok {
		return model.Category{}, false
	}
	cat := model.Category{Key: cc.Key, Name: cc.Name, Type: cc.Type, Images: cc.Images}
	if p, ok := idx.Categories[cc.Parent]; ok {
		cat.Parent = &model.CategoryRef{Key: p.Key, Name: p.Name}
	}
	return cat, true
}
