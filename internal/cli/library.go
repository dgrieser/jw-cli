package cli

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dgrieser/jw-cli/internal/api/wol"
	"github.com/dgrieser/jw-cli/internal/app"
	"github.com/dgrieser/jw-cli/internal/results"
	"github.com/dgrieser/jw-cli/internal/service"
)

func newLibraryCmd(a *app.App) *cobra.Command {
	var limit int
	cmd := &cobra.Command{
		Use:   "library [path|url|index]",
		Short: "Browse the publications of the Online Library as it shelves them",
		Long: `Browse the publication tree of the Online Library (wol.jw.org): its
categories (Bibles, Books, Watchtower, ...), the publications and issues in
them, and the articles of each publication.

Without an argument the categories at the top are listed. A category or
publication is opened by its path (shown with it, the same in every
language), by its wol.jw.org address, or by its number in the last listing.
Categories and publications lead further down; articles are read with
jw show <n>, and every row names the command that opens it in JSON output
("command"), to which the picture flags can be added.

Examples:
  jw library                                the categories
  jw library all-publications/books         the books
  jw library lff                            the lessons of "Enjoy Life Forever!"
  jw library 3                              the third entry of the last listing
  jw show 5 --images                        the pictures of the fifth article
  jw library lff -o json | jq -r '.items[].command'`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			lng, err := a.Lang(ctx)
			if err != nil {
				return err
			}
			path := strings.Trim(argOrEmpty(args), "/")
			kind := service.LibraryKindOf(path)
			var page wol.LibraryPage
			switch k, p, isURL := wol.ParseLibraryURL(path); {
			case isURL:
				// an address names its page in its own language
				page, err = a.Service().Shelf(ctx, lng, k, p)
			default:
				if n, convErr := strconv.Atoi(path); convErr == nil {
					item, err := listingItem(a, n)
					if err != nil {
						return err
					}
					if item.Kind != wol.LibraryKind && item.Kind != wol.PublicationKind {
						return fmt.Errorf("result %d is no category or publication of the library; read it with: jw show %d", n, n)
					}
					path, kind = item.Context, item.Kind
				}
				page, err = a.Service().Library(ctx, lng, kind, path)
			}
			if err != nil {
				return err
			}
			items := service.LibraryToResults(page)
			if limit > 0 && len(items) > limit {
				items = items[:limit]
			}
			header := page.Title
			if page.Path != "" {
				header = fmt.Sprintf("%s (%s)", page.Title, page.Path)
			}
			if header == "" {
				header = "wol.jw.org"
			}
			rs := results.ResultSet{Kind: "library", Query: page.Path, Lang: lng.Symbol, Items: items}
			return writeListing(a, rs, header)
		},
	}
	cmd.Flags().IntVarP(&limit, "limit", "n", 0, "maximum number of entries")
	return cmd
}
