// Package jworg parses article pages of www.jw.org (magazine articles,
// news, library items reached from search results).
package jworg

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"github.com/dgrieser/jw-cli/internal/htmlx"
	"github.com/dgrieser/jw-cli/internal/httpx"
	"github.com/dgrieser/jw-cli/internal/model"
)

type Client struct {
	hc *httpx.Client
	// cache keeps the site tree made of the sitemap (sitemap.go); nil makes
	// it on every use
	cache *httpx.Cache
}

func New(hc *httpx.Client) *Client { return &Client{hc: hc} }

// NewCached is New with a cache for the site tree.
func NewCached(hc *httpx.Client, cache *httpx.Cache) *Client {
	return &Client{hc: hc, cache: cache}
}

// ArticleByURL fetches and parses a www.jw.org article page.
func (c *Client) ArticleByURL(ctx context.Context, pageURL string) (model.Article, error) {
	var art model.Article
	_, err := c.hc.GetHTMLChecked(httpx.Fixed(ctx), pageURL, func(doc *goquery.Document) error {
		art = parse(doc, c.hc.Base.JWOrg)
		art.URL = pageURL
		if art.HTML == "" {
			// not kept: a page without content is jw.org turning the
			// reader away more often than a page that has none
			return fmt.Errorf("no article content found at %s: %w — %s", pageURL, ErrNoContent, describePage(doc))
		}
		return nil
	})
	if err != nil {
		return art, err
	}
	return art, nil
}

// contentSelectors: jw.org keeps article text in <article>, body copy in
// .bodyTxt (missing on some pubs like Insight, where the whole article is
// the body).
var contentSelectors = []string{"main article", "article", "#article", ".docSubContent", "main"}

func parse(doc *goquery.Document, base string) model.Article {
	var art model.Article
	var container *goquery.Selection
	for _, sel := range contentSelectors {
		if s := doc.Find(sel).First(); s.Length() > 0 {
			container = s
			break
		}
	}
	if container == nil {
		return art
	}
	art.Title = clean(container.Find("h1").First().Text())
	if art.Title == "" {
		art.Title = clean(doc.Find("head title").Text())
	}
	// docid from the article element class list: "... docId-1102025912 ..."
	if cls, ok := container.Attr("class"); ok {
		for tok := range strings.FieldsSeq(cls) {
			if idStr, found := strings.CutPrefix(tok, "docId-"); found {
				if id, err := strconv.Atoi(idStr); err == nil {
					art.DocID = id
				}
			}
		}
	}
	content := container.Find(".bodyTxt").First()
	if content.Length() == 0 {
		content = container
	}
	if html, err := goquery.OuterHtml(content); err == nil {
		art.HTML = html
	}
	art.Images = htmlx.Images(container, base)
	art.ScriptureRefs = htmlx.ScriptureRefs(container, base)
	return art
}

func clean(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
