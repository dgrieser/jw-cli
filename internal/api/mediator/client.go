// Package mediator is a client for the jw.org mediator API
// (https://b.jw-cdn.org/apis/mediator/v1), which backs JW Broadcasting:
// languages, video/audio category trees, and media items.
package mediator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/dgrieser/jw-cli/internal/api/pubmedia"
	"github.com/dgrieser/jw-cli/internal/httpx"
	"github.com/dgrieser/jw-cli/internal/model"
)

type Client struct {
	hc *httpx.Client
	// cache keeps what is derived from the media catalog (catalog.go); nil
	// derives it on every use
	cache *httpx.Cache
}

func New(hc *httpx.Client) *Client { return &Client{hc: hc} }

// NewCached is New with a cache for what is derived from the media catalog.
func NewCached(hc *httpx.Client, cache *httpx.Cache) *Client {
	return &Client{hc: hc, cache: cache}
}

// clientType is the client the mediator is asked as: the JW Library app,
// which is shown more of the tree than the web site ("www") — the categories
// of the monthly programs by year, the Governing Body updates, the dramas and
// dramatic Bible readings, the convention releases, the teaching toolbox —
// and every category the web site is shown.
const clientType = "jwl"

func (c *Client) base() string { return c.hc.Base.CDN + "/apis/mediator/v1" }

type wireLanguage struct {
	Code           string `json:"code"`
	Locale         string `json:"locale"`
	Name           string `json:"name"`
	Vernacular     string `json:"vernacular"`
	Script         string `json:"script"`
	IsRTL          bool   `json:"isRTL"`
	IsSignLanguage bool   `json:"isSignLanguage"`
}

// Languages lists every language there is content in: the full list (1099
// languages), not the 312 that have a website of their own on jw.org — the
// library and the media are in many more, Assamese, Kachin and Acholi among
// them. Should the mediator stop answering the full list, the web list still
// serves the common languages.
func (c *Client) Languages(ctx context.Context) ([]model.Language, error) {
	var resp struct {
		Languages []wireLanguage `json:"languages"`
	}
	err := c.hc.GetJSON(ctx, c.base()+"/languages/E/all", nil, &resp)
	var se *httpx.StatusError
	if errors.As(err, &se) && se.StatusCode == http.StatusNotFound {
		err = c.hc.GetJSON(ctx, c.base()+"/languages/E/web", nil, &resp)
	}
	if err != nil {
		return nil, err
	}
	langs := make([]model.Language, 0, len(resp.Languages))
	for _, l := range resp.Languages {
		langs = append(langs, model.Language{
			Symbol: l.Code,
			// the mediator spells a region or script with an underscore
			// ("pt_pt", "cmn_hant"), the sites and BCP 47 with a hyphen
			Locale:         strings.ReplaceAll(l.Locale, "_", "-"),
			Name:           l.Name,
			Vernacular:     l.Vernacular,
			Script:         l.Script,
			RTL:            l.IsRTL,
			IsSignLanguage: l.IsSignLanguage,
		})
	}
	if len(langs) == 0 {
		return nil, fmt.Errorf("mediator returned no languages")
	}
	return langs, nil
}

type wireFile struct {
	ProgressiveDownloadURL string  `json:"progressiveDownloadURL"`
	Checksum               string  `json:"checksum"`
	Filesize               int64   `json:"filesize"`
	MimeType               string  `json:"mimetype"`
	Label                  string  `json:"label"`
	FrameHeight            int     `json:"frameHeight"`
	FrameWidth             int     `json:"frameWidth"`
	FrameRate              float64 `json:"frameRate"`
	BitRate                float64 `json:"bitRate"`
	Duration               float64 `json:"duration"`
	Subtitled              bool    `json:"subtitled"`
	Subtitles              *struct {
		URL string `json:"url"`
	} `json:"subtitles"`
}

type wireMediaItem struct {
	LANK                    string                       `json:"languageAgnosticNaturalKey"`
	Type                    string                       `json:"type"`
	Title                   string                       `json:"title"`
	Description             string                       `json:"description"`
	Duration                float64                      `json:"duration"`
	DurationFormattedMinSec string                       `json:"durationFormattedMinSec"`
	FirstPublished          string                       `json:"firstPublished"`
	PrimaryCategory         string                       `json:"primaryCategory"`
	AvailableLanguages      []string                     `json:"availableLanguages"`
	Files                   []wireFile                   `json:"files"`
	Images                  map[string]map[string]string `json:"images"`
}

func (w wireMediaItem) toModel() model.MediaItem {
	m := model.MediaItem{
		LANK:               w.LANK,
		Type:               w.Type,
		Title:              w.Title,
		Description:        w.Description,
		DurationSec:        w.Duration,
		DurationFormatted:  w.DurationFormattedMinSec,
		FirstPublished:     w.FirstPublished,
		PrimaryCategory:    w.PrimaryCategory,
		AvailableLanguages: w.AvailableLanguages,
		Images:             w.Images,
	}
	for _, f := range w.Files {
		mf := model.MediaFile{
			URL:         f.ProgressiveDownloadURL,
			Label:       f.Label,
			MimeType:    f.MimeType,
			Checksum:    f.Checksum,
			FrameHeight: f.FrameHeight,
			FrameWidth:  f.FrameWidth,
			FrameRate:   f.FrameRate,
			BitRate:     f.BitRate,
			Filesize:    f.Filesize,
			Duration:    f.Duration,
			Subtitled:   f.Subtitled,
		}
		if f.Subtitles != nil {
			mf.SubtitlesURL = f.Subtitles.URL
		}
		m.Files = append(m.Files, mf)
	}
	return m
}

type wireCategory struct {
	Key           string                       `json:"key"`
	Name          string                       `json:"name"`
	Description   string                       `json:"description"`
	Type          string                       `json:"type"`
	Images        map[string]map[string]string `json:"images"`
	Subcategories wireCategories               `json:"subcategories"`
	Media         []wireMediaItem              `json:"media"`
	Parent        *struct {
		Key  string `json:"key"`
		Name string `json:"name"`
	} `json:"parentCategory"`
}

// wireCategories is a list of subcategories as the mediator writes it: an
// array, or — for a category without any, in some languages — an empty
// object. An object with entries is read as its values, in key order.
type wireCategories []wireCategory

func (w *wireCategories) UnmarshalJSON(b []byte) error {
	var list []wireCategory
	if err := json.Unmarshal(b, &list); err == nil {
		*w = list
		return nil
	}
	var byKey map[string]wireCategory
	if err := json.Unmarshal(b, &byKey); err != nil {
		return err
	}
	keys := make([]string, 0, len(byKey))
	for k := range byKey {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	*w = make(wireCategories, 0, len(keys))
	for _, k := range keys {
		*w = append(*w, byKey[k])
	}
	return nil
}

func (w wireCategory) toModel() model.Category {
	c := model.Category{
		Key:         w.Key,
		Name:        w.Name,
		Description: w.Description,
		Type:        w.Type,
		Images:      w.Images,
	}
	if w.Parent != nil && w.Parent.Key != "" {
		c.Parent = &model.CategoryRef{Key: w.Parent.Key, Name: w.Parent.Name}
	}
	for _, s := range w.Subcategories {
		c.Subcategories = append(c.Subcategories, s.toModel())
	}
	for _, m := range w.Media {
		c.Media = append(c.Media, m.toModel())
	}
	return c
}

// RootCategories lists the top-level category tree for a language symbol:
// the categories the mediator lists, followed by those only the media
// catalog names at the top (catalog.go).
func (c *Client) RootCategories(ctx context.Context, lang string) ([]model.Category, error) {
	u := fmt.Sprintf("%s/categories/%s?detailed=1&clientType=%s", c.base(), url.PathEscape(lang), clientType)
	var resp struct {
		Categories []wireCategory `json:"categories"`
	}
	if err := c.hc.GetJSON(ctx, u, nil, &resp); err != nil {
		return nil, err
	}
	cats := make([]model.Category, 0, len(resp.Categories))
	for _, w := range resp.Categories {
		cats = append(cats, w.toModel())
	}
	return c.withUnlisted(ctx, lang, "", cats), nil
}

// Category fetches one category (with subcategories and media) by key. Its
// subcategories are the ones the mediator lists followed by those only the
// media catalog names under it; a category the mediator does not have at all
// is made of what the catalog says of it (catalog.go).
func (c *Client) Category(ctx context.Context, lang, key string, limit, offset int) (model.Category, error) {
	cat, err := c.category(ctx, lang, key, limit, offset)
	if err != nil {
		return cat, err
	}
	cat.Subcategories = c.withUnlisted(ctx, lang, key, cat.Subcategories)
	return cat, nil
}

// category is Category with the subcategories the mediator lists alone.
func (c *Client) category(ctx context.Context, lang, key string, limit, offset int) (model.Category, error) {
	cat, err := c.listed(ctx, lang, key, limit, offset)
	if isNotFound(err) {
		if made, cerr := c.fromCatalog(ctx, lang, key, limit, offset); cerr == nil {
			return made, nil
		}
	}
	return cat, err
}

// listed is one category as the mediator answers for it.
func (c *Client) listed(ctx context.Context, lang, key string, limit, offset int) (model.Category, error) {
	u := fmt.Sprintf("%s/categories/%s/%s?detailed=1&clientType=%s", c.base(), url.PathEscape(lang), url.PathEscape(key), clientType)
	if limit > 0 {
		u += "&limit=" + strconv.Itoa(limit)
	}
	if offset > 0 {
		u += "&offset=" + strconv.Itoa(offset)
	}
	var resp struct {
		Category   wireCategory `json:"category"`
		Pagination *struct {
			TotalCount int `json:"totalCount"`
		} `json:"pagination"`
	}
	if err := c.hc.GetJSON(ctx, u, nil, &resp); err != nil {
		return model.Category{}, categoryError(key, err)
	}
	cat := resp.Category.toModel()
	if resp.Pagination != nil {
		cat.Total = resp.Pagination.TotalCount
	}
	if cat.Key == "" {
		return cat, notFound(fmt.Sprintf("category %q not found", key))
	}
	return cat, nil
}

// categoryError is the error of reading a category: the mediator answering
// 404 (with a JSON list, which does not decode as a category) is the
// category not being there.
func categoryError(key string, err error) error {
	var se *httpx.StatusError
	if errors.As(err, &se) && se.StatusCode == http.StatusNotFound {
		return notFound(fmt.Sprintf("category %q not found", key))
	}
	return err
}

// CategoryInfo fetches a category's name and parent without its contents —
// what walking up the tree needs, at a fraction of a detailed fetch. A
// category only the media catalog has is named as the catalog names it.
func (c *Client) CategoryInfo(ctx context.Context, lang, key string) (model.Category, error) {
	u := fmt.Sprintf("%s/categories/%s/%s?clientType=%s&limit=1", c.base(), url.PathEscape(lang), url.PathEscape(key), clientType)
	var resp struct {
		Category wireCategory `json:"category"`
	}
	err := c.hc.GetJSON(ctx, u, nil, &resp)
	if err == nil && resp.Category.Key == "" {
		err = notFound(fmt.Sprintf("category %q not found", key))
	}
	if err = categoryError(key, err); err != nil {
		if isNotFound(err) {
			if made, ok := c.catalogInfo(ctx, lang, key); ok {
				return made, nil
			}
		}
		return model.Category{}, err
	}
	cat := resp.Category.toModel()
	cat.Subcategories, cat.Media = nil, nil
	return cat, nil
}

// MediaItem fetches one media item by its language-agnostic natural key.
func (c *Client) MediaItem(ctx context.Context, lang, lank string) (model.MediaItem, error) {
	u := fmt.Sprintf("%s/media-items/%s/%s?clientType=%s", c.base(), url.PathEscape(lang), url.PathEscape(lank), clientType)
	var resp struct {
		Media []wireMediaItem `json:"media"`
	}
	if err := c.hc.GetJSON(httpx.Fixed(ctx), u, nil, &resp); err != nil {
		return model.MediaItem{}, err
	}
	if len(resp.Media) == 0 {
		return model.MediaItem{}, notFound(fmt.Sprintf("media item %q not found in language %s", lank, lang))
	}
	return resp.Media[0].toModel(), nil
}

// notFound is a media item or category the mediator does not have. To
// errors.Is it is pubmedia.ErrNotFound, the sentinel for what the sites do not
// have — which the server answers with 404 rather than taking the request for
// a bad one — without that sentinel's words in the message.
type notFound string

func (e notFound) Error() string { return string(e) }
func (e notFound) Unwrap() error { return pubmedia.ErrNotFound }
