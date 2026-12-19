package cli

import (
	"fmt"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/dgrieser/jw-cli/internal/app"
	"github.com/dgrieser/jw-cli/internal/results"
	"github.com/dgrieser/jw-cli/internal/service"
)

func newSiteCmd(a *app.App) *cobra.Command {
	var limit int
	cmd := &cobra.Command{
		Use:   "site [path|url|index]",
		Short: "Browse the pages of jw.org as the site lays them out",
		Long: `Browse jw.org's own pages as a tree, as its sitemap lists them: the
news, the articles of "Bible Teachings" and "About Us", the medical library,
the pages of each country, the help for the site and the apps — the pages no
publication of the Online Library (jw.org's publications, under "jw pub") and
no category of the media library ("jw media browse") reaches — and the rest of
the site with them.

Without an argument the top of the site is listed. A section is opened by its
path below the language (shown with it), by its jw.org address, or by its
number in the last listing. Sections come first, each with the number of pages
below it, then the pages, newest first where they were changed on different
days. A page is titled after its address until it is read: jw show <n> reads
it, jw open <n> prints its address.

Examples:
  jw site                                   the top of jw.org
  jw site news/region                       the news, by country
  jw site https://www.jw.org/en/medical-library/
  jw site 3                                 the third section of the last listing
  jw show 5                                 read the fifth page`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			lng, err := a.Lang(cmd.Context())
			if err != nil {
				return err
			}
			path := argOrEmpty(args)
			if n, err := strconv.Atoi(path); err == nil {
				item, err := listingItem(a, n)
				if err != nil {
					return err
				}
				if item.Kind != "section" {
					return fmt.Errorf("result %d is no section of jw.org; read it with: jw show %d", n, n)
				}
				path = item.JWLink
			}
			page, err := a.Service().Site(cmd.Context(), lng, path)
			if err != nil {
				return err
			}
			items := service.SiteToResults(page, a.Text().SitePages)
			if limit > 0 && len(items) > limit {
				items = items[:limit]
			}
			header := page.Title
			if page.Path != "" {
				header = fmt.Sprintf("%s (%s)", page.Title, page.Path)
			}
			rs := results.ResultSet{Kind: "site", Query: page.Path, Lang: lng.Symbol, Items: items}
			return writeListing(a, rs, header)
		},
	}
	cmd.Flags().IntVarP(&limit, "limit", "n", 0, "maximum number of entries")
	return cmd
}
