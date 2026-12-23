package wol

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"github.com/dgrieser/jw-cli/internal/htmlx"
	"github.com/dgrieser/jw-cli/internal/httpx"
	"github.com/dgrieser/jw-cli/internal/model"
)

// The gallery item page of the study bible. A verse's media entry links to it
// and it is the only place the picture's metadata is written down: the study
// pane itself carries a thumbnail and a one-line title, while the gallery page
// adds the full-size rendition, the explanatory caption and the rights line.
const (
	selGalleryItem    = ".gallerySelectedItem"
	selGalleryTitle   = ".mediaTitle h2"
	selGalleryImg     = ".mediaContent img"
	selGalleryCaption = ".mediaCaption .captionWrapper"
	selGalleryCredit  = ".imgCredit"
	// the caption wrapper also holds the credit and the related-scripture list;
	// the description is the div that is neither
	selGalleryNonCaption = selGalleryCredit + ", .relatedScriptures"
	// the verses the page relates the picture to
	selRelatedScriptures = ".relatedScriptures .citations a"
)

// GalleryItem fetches the metadata of one study-bible media item from its
// gallery page: the full-size image, its long caption and its rights line.
// Kept until the page changes upstream. Best effort by design — a caller that only wants the
// thumbnail can ignore the error.
func (c *Client) GalleryItem(ctx context.Context, itemURL string) (model.MediaAsset, error) {
	if itemURL == "" {
		return model.MediaAsset{}, fmt.Errorf("no gallery item URL")
	}
	// the study pane appends the chapter the item was reached from
	// ("#chapter=2"); the page itself is the same either way
	fetchURL := itemURL
	if i := strings.IndexByte(fetchURL, '#'); i >= 0 {
		fetchURL = fetchURL[:i]
	}
	read := func(ctx context.Context) (asset model.MediaAsset, err error) {
		_, err = c.hc.GetHTMLChecked(httpx.Fixed(ctx), fetchURL, func(doc *goquery.Document) error {
			var err error
			if asset, err = parseGalleryItem(doc.Selection, c.hc.Base.WOL); err != nil {
				return fmt.Errorf("read gallery item %s: %w", itemURL, err)
			}
			return nil
		})
		return asset, err
	}
	var asset model.MediaAsset
	var err error
	if httpx.Archiving(ctx) {
		asset, err = read(ctx) // the archive is to have the page itself
	} else {
		asset, err = httpx.Memo(ctx, c.cache, "gallery4-"+fetchURL, read)
	}
	if err != nil {
		return model.MediaAsset{}, err
	}
	asset.SourceURL = itemURL
	return asset, nil
}

func parseGalleryItem(sel *goquery.Selection, base string) (model.MediaAsset, error) {
	item := sel.Find(selGalleryItem).First()
	if item.Length() == 0 {
		return model.MediaAsset{}, fmt.Errorf("no gallery item on the page (layout changed?)")
	}
	asset := model.MediaAsset{Caption: cleanSpace(item.Find(selGalleryTitle).First().Text())}
	if img := item.Find(selGalleryImg).First(); img.Length() > 0 {
		src, _ := img.Attr("src")
		asset.URL = absURL(base, src)
		asset.Alt = cleanSpace(img.AttrOr("alt", ""))
	}
	// a video names the link its player reads the renditions from
	if v := item.Find(selVideoSrc).First(); v.Length() > 0 {
		asset.VideoSource = absURL(base, v.AttrOr("data-json-src", ""))
		if asset.URL == "" {
			asset.ThumbnailURL = absURL(base, v.AttrOr("data-img-src", ""))
		}
	}
	wrapper := item.Find(selGalleryCaption).First()
	asset.Credit = cleanSpace(wrapper.Find(selGalleryCredit).First().Text())
	var description *goquery.Selection
	wrapper.Children().EachWithBreak(func(_ int, div *goquery.Selection) bool {
		if div.Is(selGalleryNonCaption) {
			return true
		}
		if txt := cleanSpace(div.Text()); txt != "" {
			asset.Description = txt
			description = div
			return false
		}
		return true
	})
	// the verses the picture goes with: the ones the page relates it to, then
	// the ones its description cites
	item.Find(selRelatedScriptures).Each(func(_ int, a *goquery.Selection) {
		if v := strings.TrimRight(cleanSpace(a.Text()), ",;"); v != "" && !slices.Contains(asset.Verses, v) {
			asset.Verses = append(asset.Verses, v)
		}
	})
	if description != nil {
		for _, r := range htmlx.ScriptureRefs(description, base) {
			if !slices.Contains(asset.Verses, r.Text) {
				asset.Verses = append(asset.Verses, r.Text)
			}
		}
	}
	if asset.URL == "" && asset.Caption == "" && asset.Description == "" {
		return model.MediaAsset{}, fmt.Errorf("gallery item carries no image and no caption")
	}
	return asset, nil
}
