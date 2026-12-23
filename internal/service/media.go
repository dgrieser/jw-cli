package service

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/dgrieser/jw-cli/internal/model"
)

// CategoriesToResults turns mediator categories into listing rows.
func CategoriesToResults(cats []model.Category) []model.Result {
	var out []model.Result
	for _, c := range cats {
		out = append(out, model.Result{
			Kind:        "category",
			Title:       c.Name,
			Snippet:     c.Description,
			Context:     c.Key,
			CategoryKey: c.Key,
		})
	}
	return out
}

// MediaToResults turns mediator media items into listing rows.
func MediaToResults(media []model.MediaItem) []model.Result {
	var out []model.Result
	for _, m := range media {
		out = append(out, model.Result{
			Kind:     m.Type,
			Title:    m.Title,
			LANK:     m.LANK,
			Duration: m.DurationFormatted,
			ImageURL: BestImage(m.Images),
		})
	}
	return out
}

// BestImage picks the most useful rendition out of a mediator image map.
func BestImage(images map[string]map[string]string) string {
	for _, typ := range []string{"lss", "sqr", "wss", "pnr", "cvr"} {
		if sizes, ok := images[typ]; ok {
			for _, size := range []string{"lg", "xl", "md", "sm", "xs"} {
				if u := sizes[size]; u != "" {
					return u
				}
			}
		}
	}
	return ""
}

// imageSizes are the mediator's sizes of a picture, largest first.
var imageSizes = []string{"xl", "lg", "md", "sm", "xs"}

// mediaPictures lists the pictures of a media item as rows: the largest of
// each shape the mediator has ("wss" wide, "sqr" square, "pnr" panorama,
// "cvr" cover ...), named by the item's title and described by its
// description.
func mediaPictures(item model.MediaItem) []model.Result {
	shapes := slices.Sorted(maps.Keys(item.Images))
	var out []model.Result
	for _, shape := range shapes {
		for _, size := range imageSizes {
			u := item.Images[shape][size]
			if u == "" {
				continue
			}
			out = append(out, model.Result{
				Kind: "image", Title: item.Title, Context: shape + " " + size,
				FileURL: u, ImageURL: u,
				Image: &model.ImageMeta{Caption: item.Title, Description: item.Description},
			})
			break
		}
	}
	return out
}

// squareFile is the file of a square cover: what comes before its size, the
// size, and what comes after.
var squareFile = regexp.MustCompile(`^(.*_sqr(?:_\d+)?_)(xs|sm|md|lg|xl)(\.\w+)$`)

// LargerSquares are the larger files a square cover may have, largest first;
// none for any other picture. The mediator names the app only the md one (224
// pixels), the site the lg one (342), and neither the xl one (600).
func LargerSquares(url string) []string {
	m := squareFile.FindStringSubmatch(url)
	if m == nil {
		return nil
	}
	var out []string
	for _, size := range imageSizes[:slices.Index(imageSizes, m[2])] {
		out = append(out, m[1]+size+m[3])
	}
	return out
}

// MediaPictures lists the pictures of a media item as rows: the largest of
// each shape there is. With an error, the site did not say whether there is a
// larger square one, and the one the mediator names stands.
func (s *Service) MediaPictures(ctx context.Context, item model.MediaItem) ([]model.Result, error) {
	rows := mediaPictures(item)
	for i, r := range rows {
		for _, u := range LargerSquares(r.FileURL) {
			ok, err := s.HTTP.HasFile(ctx, u)
			if err != nil {
				return rows, err
			}
			if ok {
				shape, _, _ := strings.Cut(r.Context, " ")
				rows[i].Context = shape + " " + squareFile.FindStringSubmatch(u)[2]
				rows[i].FileURL, rows[i].ImageURL = u, u
				break
			}
		}
	}
	return rows, nil
}

// PickBest is the largest rendition of a media item: the highest frame, and of
// equal frames the largest file.
func PickBest(mi model.MediaItem) (model.MediaFile, error) {
	if len(mi.Files) == 0 {
		return model.MediaFile{}, fmt.Errorf("no files for %s", mi.Title)
	}
	best := mi.Files[0]
	for _, f := range mi.Files[1:] {
		if f.FrameHeight > best.FrameHeight || (f.FrameHeight == best.FrameHeight && f.Filesize > best.Filesize) {
			best = f
		}
	}
	return best, nil
}
