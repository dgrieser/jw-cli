package service

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dgrieser/jw-cli/internal/api/pubmedia"
	"github.com/dgrieser/jw-cli/internal/model"
)

// The mediator's category of the latest videos is jw.org's pick of them: it
// leaves out much of what came out lately — the audio, the talks of the
// morning worship, the songs. What the media library published since a day
// is found by walking its whole category tree instead.

// mediaLibraries are the roots of the category tree the media are in, when
// the top of the tree cannot be read. Read, every top category is walked:
// some media are in no category below these two (the "Other" videos, the
// monthly programs by year, featured lists of their own).
var mediaLibraries = []string{"VideoOnDemand", "Audio"}

// mediaRoots are the top categories the walk starts from: all of them, or
// mediaLibraries when the top cannot be read.
func (s *Service) mediaRoots(ctx context.Context, lang string) []string {
	cats, err := s.Mediator.RootCategories(ctx, lang)
	if err != nil || len(cats) == 0 {
		return mediaLibraries
	}
	keys := make([]string, 0, len(cats))
	for _, c := range cats {
		keys = append(keys, c.Key)
	}
	return keys
}

// describedLibrary is the category of the videos with audio descriptions:
// the library's videos again, described. What is new lists them, marked
// Described; jw.org's row of the latest videos leaves them out (Undescribed).
const describedLibrary = "VODAudioDescriptions"

// describedCategory reports whether a category holds recordings with audio
// descriptions: the library of them, a category of it ("SeriesGoodNewsAD"),
// one of described audio ("2020ConventionADAudio"), or a category of the
// described tracks of a publication (describedKey).
func describedCategory(key string) bool {
	return key == describedLibrary || strings.HasSuffix(key, "AD") ||
		strings.HasSuffix(key, "ADAudio") || strings.HasSuffix(key, describedKey)
}

// Undescribed is media without the recordings with audio descriptions, as
// jw.org's row of the latest videos has them (it tags them
// LatestVideosExclude).
func Undescribed(media []model.MediaItem) []model.MediaItem {
	return slices.DeleteFunc(slices.Clone(media), func(m model.MediaItem) bool { return m.Described })
}

// maxCategoryDepth bounds the walk down the category tree, which is a few
// levels deep.
const maxCategoryDepth = 4

// RecentMedia lists the media of every category published since since,
// newest first, each once, those with audio descriptions marked Described. A category that cannot be read leaves its media
// out, and the error says so; it is an error only when no category could be
// read.
func (s *Service) RecentMedia(ctx context.Context, lang string, since time.Time) ([]model.MediaItem, error) {
	var (
		mu    sync.Mutex
		found = map[string]model.MediaItem{}
		// when each publication's first medium the mediator lists came out
		pubStart = map[string]time.Time{}
		errs     []error
		wg       sync.WaitGroup
		read     bool
	)
	var walk func(key string, depth int, described bool)
	walk = func(key string, depth int, described bool) {
		described = described || describedCategory(key)
		// with the audio tracks of publications the mediator does not list
		cat, err := s.Category(ctx, lang, key, 0, 0)
		mu.Lock()
		defer mu.Unlock()
		if err != nil {
			// a category the tree names but the mediator has not (yet) is
			// no failure
			if !errors.Is(err, pubmedia.ErrNotFound) {
				errs = append(errs, err)
			}
			return
		}
		read = true
		for _, c := range append([]model.Category{cat}, cat.Subcategories...) {
			inDescribed := described || describedCategory(c.Key)
			for _, m := range c.Media {
				if m.LANK == "" {
					continue
				}
				m.Described = m.Described || inDescribed
				if sym, ok := mediaPub(m.LANK); ok && !m.FileDated {
					if at := Published(m); !at.IsZero() && (pubStart[sym].IsZero() || at.Before(pubStart[sym])) {
						pubStart[sym] = at
					}
				}
				if had, ok := found[m.LANK]; ok {
					// the mediator's date over a file's, described wherever
					// it was found so
					if had.FileDated && !m.FileDated {
						had, m = m, had
					}
					had.Described = had.Described || m.Described
					found[m.LANK] = had
					continue
				}
				found[m.LANK] = m
			}
		}
		if depth >= maxCategoryDepth {
			return
		}
		for _, sub := range cat.Subcategories {
			if sub.Type == "container" {
				wg.Go(func() { walk(sub.Key, depth+1, described) })
			}
		}
	}
	for _, key := range s.mediaRoots(ctx, lang) {
		wg.Go(func() { walk(key, 0, false) })
	}
	wg.Wait()
	if !read && len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	// a track dated by its file is not out before its publication: a file is
	// made ready before the release, and changed long after it
	// so is described every form of a recording described in one: the audio
	// pub-media has of a video the mediator lists among the described
	describedStems := map[string]bool{}
	for _, m := range found {
		if m.Described {
			describedStems[MediaStem(m.LANK)] = true
		}
	}
	var media []model.MediaItem
	for _, m := range found {
		m.Described = m.Described || describedStems[MediaStem(m.LANK)]
		if sym, ok := mediaPub(m.LANK); ok && m.FileDated {
			if start := pubStart[sym]; Published(m).Before(start) {
				m.FirstPublished = start.Format(time.RFC3339)
			}
		}
		if Published(m).After(since) {
			media = append(media, m)
		}
	}
	// in an order of their own first, the walk's being whichever category
	// answered first
	slices.SortFunc(media, func(a, b model.MediaItem) int {
		return cmp.Compare(a.LANK, b.LANK)
	})
	NewestFirst(media)
	return media, errors.Join(errs...)
}

// mediaPub is the publication a medium's key names: "jwb-144" of
// "pub-jwb-144_101_AUDIO".
func mediaPub(lank string) (string, bool) {
	rest, ok := strings.CutPrefix(lank, "pub-")
	if !ok {
		return "", false
	}
	i := strings.LastIndex(rest, "_")
	if i <= 0 {
		return "", false
	}
	sym := rest[:i]
	if j := strings.LastIndex(sym, "_"); j > 0 {
		sym = sym[:j]
	}
	return sym, true
}

// Published is when a media item was first published; the zero time when
// the mediator does not say.
func Published(m model.MediaItem) time.Time {
	t, err := time.Parse(time.RFC3339, m.FirstPublished)
	if err != nil {
		return time.Time{}
	}
	return t
}

// NewestFirst sorts media by when they were first published, newest first;
// those published at once, and those without a date, keep their order.
func NewestFirst(media []model.MediaItem) {
	slices.SortStableFunc(media, func(a, b model.MediaItem) int {
		return Published(b).Compare(Published(a))
	})
}

// MediaStem is a media item's natural key without saying whether it is the
// video or the recording: the video of a talk and its audio share it
// (pub-jwb-142_1_VIDEO, pub-jwb-142_1_AUDIO).
func MediaStem(lank string) string {
	for _, suffix := range []string{"_VIDEO", "_AUDIO"} {
		if stem, ok := strings.CutSuffix(lank, suffix); ok {
			return stem
		}
	}
	return lank
}
