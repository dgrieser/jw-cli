package service

import (
	"context"
	"slices"

	"github.com/dgrieser/jw-cli/internal/model"
)

// The mediator, asked as the JW Library app, lists top categories that are
// the app's own groupings rather than a library to browse. Those that hold
// nothing found elsewhere are left out; the featured videos of the set-top
// boxes, of which one is found nowhere else, are the featured videos' too.

// redundantRootCategories are top categories whose media are all in other
// categories too: "All Videos" (four videos of Video Categories) and
// "Midweek Meeting Videos" (two). A top category with media of its own —
// "Satellite", "Other" — stays.
var redundantRootCategories = []string{"AllVideos", "MidweekMeeting"}

// Featured is the featured videos (the carousel of the media start page), and
// featuredMerged the featured videos of the set-top boxes, which are listed
// as Featured's own, after them.
const (
	FeaturedCategory = "FeaturedLibraryLanding"
	featuredMerged   = "FeaturedSetTopBoxes"
)

// RootCategories is the top of the media library: the mediator's top
// categories without the redundant ones and without the set-top boxes'
// featured videos, which come with Featured.
func (s *Service) RootCategories(ctx context.Context, lang string) ([]model.Category, error) {
	cats, err := s.Mediator.RootCategories(ctx, lang)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(cats, func(c model.Category) bool {
		return c.Key == featuredMerged || slices.Contains(redundantRootCategories, c.Key)
	}), nil
}

// featured is Featured with the set-top boxes' featured videos it does not
// have after its own, limit of them from offset (all for 0). The set-top
// boxes' list failing leaves Featured as it is.
func (s *Service) featured(ctx context.Context, lang string, limit, offset int) (model.Category, error) {
	cat, err := s.Mediator.Category(ctx, lang, FeaturedCategory, 0, 0)
	if err != nil {
		return cat, err
	}
	if more, err := s.Mediator.Category(ctx, lang, featuredMerged, 0, 0); err == nil {
		for _, m := range more.Media {
			if !slices.ContainsFunc(cat.Media, func(o model.MediaItem) bool { return o.LANK == m.LANK }) {
				cat.Media = append(cat.Media, m)
			}
		}
	}
	cat.Total = len(cat.Media)
	cat.Media = cat.Media[min(offset, len(cat.Media)):]
	if limit > 0 && limit < len(cat.Media) {
		cat.Media = cat.Media[:limit]
	}
	return cat, nil
}
