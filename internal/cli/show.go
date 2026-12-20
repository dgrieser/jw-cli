package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dgrieser/jw-cli/internal/app"
	"github.com/dgrieser/jw-cli/internal/render"
	"github.com/dgrieser/jw-cli/internal/service"
)

func newShowCmd(a *app.App) *cobra.Command {
	var images imageFlags
	cmd := &cobra.Command{
		Use:   "show <index>",
		Short: "Display the content of a result from the last listing",
		Long: `Fetch and render the item behind a numbered result of the last
listing command (jw search, jw media browse, jw pub, ...): articles are
rendered in the selected output format, videos/audio show their details.
With the picture flags, the pictures of the article or the video are listed,
described or downloaded instead, as "jw article" and "jw media info" do.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			item, err := resolveIndexArg(a, args[0])
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			if mi, ok, err := mediaOf(ctx, a, item); ok {
				if err != nil {
					return err
				}
				if images.wanted() {
					return images.write(ctx, a, service.MediaPictures(mi), "media-images", mi.LANK, mi.Title)
				}
				// the files it lists are numbered for jw download, which
				// must then find them, not the listing this row came from
				return writeMediaInfo(a, mi)
			}
			switch {
			case strings.HasPrefix(item.Command, "jw library ") || strings.HasPrefix(item.Command, "jw site "):
				return fmt.Errorf("result %d leads further down; list it with: %s", item.Index, item.Command)
			case categoryKeyOf(item) != "":
				return fmt.Errorf("result %d is a category; browse it with: jw media browse %s", item.Index, categoryKeyOf(item))
			case images.wanted() && (item.Kind == "file" || item.Kind == "image"):
				return fmt.Errorf("result %d is a file; download it with: jw download %d", item.Index, item.Index)
			case item.Kind == "file" || item.Kind == "image" || item.FileURL != "":
				format, err := a.Format()
				if err != nil {
					return err
				}
				if format == render.JSON {
					return a.WriteJSON(item)
				}
				lines := imageDetailLines(item, a.Text())
				if !a.Flags.NoURLs && item.FileURL != "" {
					lines = append(lines, item.FileURL)
				}
				lines = append(lines, fmt.Sprintf(a.Text().DownloadHintIndex, item.Index))
				return a.Write(strings.Join(lines, "\n"))
			}
			// articles, publications, bible hits, indexes
			target := item.WOLLink
			if target == "" {
				target = item.JWLink
			}
			if target == "" && item.DocID != 0 {
				target = fmt.Sprint(item.DocID)
			}
			if target == "" {
				return fmt.Errorf("result %d (%s) has no readable content", item.Index, item.Title)
			}
			art, err := fetchArticle(ctx, a, target)
			if err != nil {
				return err
			}
			if images.wanted() {
				return images.write(ctx, a, service.ImagesToResults(art), "article-images", art.Title,
					fmt.Sprintf(a.Text().ImagesIn, art.Title))
			}
			return writeArticle(a, art)
		},
	}
	images.bind(cmd, "the article or video")
	return cmd
}
