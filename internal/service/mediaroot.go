package service

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/dgrieser/jw-cli/internal/model"
)

// The mediator, asked as the JW Library app, lists top categories that are
// the app's own groupings rather than a library to browse. Those that hold
// nothing found elsewhere are left out; the featured videos of the set-top
// boxes, of which one is found nowhere else, are the featured videos' too.

// redundantRootCategories are top categories whose media are all in other
// categories too: "All Videos" (four videos of Video Categories), "Midweek
// Meeting Videos" (two), and two more lists named "Featured": the one video
// the media start page shows large (FeaturedLibraryVideos, which it reads
// itself) and the featured videos of the languages without a library of
// their own. A top category with media of its own — "Satellite", "Other" —
// stays.
var redundantRootCategories = []string{"AllVideos", "MidweekMeeting", "FeaturedLibraryVideos", "FeaturedLibraryLandingUnpubLangs"}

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

// numberedOrder puts subcategories numbered alike in order: "Day 2", "Day
// 1", "Day 3" as Day 1, 2, 3. Numbered ones in an order of their own,
// counting up or down ("Monthly Programs 2026" first), and others stay as
// they are.
func numberedOrder(subs []model.Category) {
	if len(subs) < 3 {
		return
	}
	prefix := ""
	nums := make([]int, len(subs))
	for i, c := range subs {
		j := strings.LastIndex(c.Name, " ")
		if j < 0 {
			return
		}
		n, err := strconv.Atoi(c.Name[j+1:])
		if err != nil || i > 0 && c.Name[:j] != prefix {
			return
		}
		prefix, nums[i] = c.Name[:j], n
	}
	if slices.IsSorted(nums) || slices.IsSortedFunc(nums, func(a, b int) int { return b - a }) {
		return
	}
	order := make(map[string]int, len(subs))
	for i, c := range subs {
		order[c.Key] = nums[i]
	}
	slices.SortStableFunc(subs, func(a, b model.Category) int { return order[a.Key] - order[b.Key] })
}
