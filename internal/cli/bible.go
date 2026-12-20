package cli

import (
	"context"
	"fmt"
	"html"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dgrieser/jw-cli/internal/api/wol"
	"github.com/dgrieser/jw-cli/internal/app"
	"github.com/dgrieser/jw-cli/internal/model"
	"github.com/dgrieser/jw-cli/internal/render"
	"github.com/dgrieser/jw-cli/internal/service"
)

func newBibleCmd(a *app.App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "bible",
		Short: "Read the Bible with study notes, cross references, media, and research links",
	}
	cmd.AddCommand(
		newBibleReadCmd(a),
		newBibleNotesCmd(a),
		newBibleXrefsCmd(a),
		newBibleMediaCmd(a),
		newBibleResearchCmd(a),
		newBibleCitedCmd(a),
		newBibleIntroCmd(a),
		newBibleOutlineCmd(a),
		newBibleContentCmd(a),
		newBibleGalleryCmd(a),
		newBibleBooksCmd(a),
	)
	return cmd
}

func newBibleReadCmd(a *app.App) *cobra.Command {
	var (
		edition    string
		allBibles  bool
		depth      int
		assumeYes  bool
		noOutlines bool
		images     imageFlags
	)
	cmd := &cobra.Command{
		Use:   "read <reference...>",
		Short: "Read verses, verse ranges, chapters, or spans of chapters",
		Long: `Read bible text in any edition available in the Watchtower Online
Library. References accept full names, abbreviations, and book numbers, in
English or in the selected content language.

A reference reads a verse ("Pr 8:8"), a list of them ("Pr 8:8, 9"), a range
("Pr 8:8-11"), a whole chapter ("Pr 8"), a range of chapters ("Pr 8-9"), or a
span running from one chapter into another ("Pr 8:30-9:6"). A span is printed
one chapter at a time, since that is how the library serves it.

The headings of the book's outline of contents — or, for the Gospels and Acts,
of its overview — are printed between the verses, where the part of the book
they name begins; a passage opened in the middle of one is headed by it too.
--no-outlines leaves them out.

With --unfold the study material of every verse is printed under that verse:
its study notes, and the text behind every reference it carries — the marginal
references and the research-guide passages — followed that many levels deep.
Glossary entries explaining words in the verses are included too, starting at
--unfold 1; their own references are left as links.

With --bible-all the passage is read in every bible the library carries in the
selected language, one after the other, so translations can be compared. Which
editions those are is looked up per language; an edition that does not carry the
passage — the Kingdom Interlinear has the Greek Scriptures only — is named at
the end instead of failing the run.

Examples:
  jw bible read Matthew 24:14
  jw bible read "mt 24:3-14"
  jw bible read "Pr 8-9"
  jw bible read "Pr 8:30-9:6"
  jw bible read "Joh 3:16; Ro 5:8" -o text
  jw bible read "Psalm 83" --bible nwt
  jw bible read "Joh 3:16" --bible-all
  jw bible read -l de "Matthäus 24:14"
  jw bible read John 3:16 --unfold 1
  jw bible read "Ge 1" --no-outlines
  jw bible read "Luke 2" --images       the pictures of the study bible on the chapter
  jw bible read "Luke 2" --image-meta   ... with their verses and explanations`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			if allBibles && cmd.Flags().Changed("bible") {
				return fmt.Errorf("--bible and --bible-all cannot be combined")
			}
			format, err := a.Format()
			if err != nil {
				return err
			}
			lng, err := a.Lang(ctx)
			if err != nil {
				return err
			}
			if images.wanted() {
				return writeVersePictures(ctx, a, lng, strings.Join(args, " "), &images)
			}
			res, err := a.Service().ReadPassages(ctx, lng, service.ReadRequest{
				Refs: strings.Join(args, " "), Edition: edition, AllBibles: allBibles,
				Unfold:     unfoldConfig(a, depth, assumeYes),
				NoOutlines: noOutlines,
			}, a.Text())
			if err != nil {
				return err
			}
			if format == render.JSON {
				return a.WriteJSON(res.Passages)
			}
			body, err := service.FormatPassages(res, format, a.RenderOptions(a.HTTP().Base.WOL))
			if err != nil {
				return err
			}
			return a.WriteMarkdown(body)
		},
	}
	cmd.Flags().StringVarP(&edition, "bible", "b", "nwtsty", "bible edition, as available in the selected language: "+strings.Join(wol.BibleEditions, ", "))
	cmd.Flags().BoolVar(&allBibles, "bible-all", false, "read the passage in every bible available in the selected language")
	cmd.Flags().IntVar(&depth, "unfold", 0, "print the study notes and the text behind every reference, following references this many levels deep")
	cmd.Flags().BoolVarP(&assumeYes, "yes", "y", false, "do not ask before an unfold that needs many requests")
	cmd.Flags().BoolVar(&noOutlines, "no-outlines", false, "leave out the headings of the book's outline between the verses")
	images.bind(cmd, "the verses (the study bible's)")
	return cmd
}

func newBibleNotesCmd(a *app.App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "notes <reference...>",
		Short: "Show the study notes on a verse or verse range",
		Long: `List the study notes attached to each verse, printed below the
verse text they explain.`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			format, err := a.Format()
			if err != nil {
				return err
			}
			lng, err := a.Lang(cmd.Context())
			if err != nil {
				return err
			}
			entries, err := a.Service().Notes(cmd.Context(), lng, strings.Join(args, " "))
			if err != nil {
				return err
			}
			if format == render.JSON {
				return a.WriteJSON(entries)
			}
			if len(entries) == 0 {
				return a.Write(a.Text().NoStudyNotes)
			}
			var b strings.Builder
			for _, e := range entries {
				writeHeading(&b, format, e.Ref)
				if err := writeVerseText(&b, a, format, e.Verse); err != nil {
					return err
				}
				for _, n := range e.Notes {
					body, err := render.Render(n.HTML, format, a.RenderOptions(a.HTTP().Base.WOL))
					if err != nil {
						return err
					}
					fmt.Fprintf(&b, "%s\n\n", strings.TrimSpace(body))
				}
			}
			return a.WriteMarkdown(b.String())
		},
	}
	return cmd
}

func newBibleXrefsCmd(a *app.App) *cobra.Command {
	var resolve bool
	cmd := &cobra.Command{
		Use:   "xrefs <reference...>",
		Short: "Show the cross references (marginal references) of a verse",
		Long: `List the marginal cross references attached to each verse. With
-r|--resolve the full text of the referenced verses is fetched too.`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			format, err := a.Format()
			if err != nil {
				return err
			}
			lng, err := a.Lang(ctx)
			if err != nil {
				return err
			}
			entries, err := a.Service().XRefs(ctx, lng, strings.Join(args, " "), resolve)
			if err != nil {
				return err
			}
			if format == render.JSON {
				return a.WriteJSON(entries)
			}
			if len(entries) == 0 {
				return a.Write(a.Text().NoCrossRefs)
			}
			var b strings.Builder
			for _, e := range entries {
				writeHeading(&b, format, e.Ref)
				// the citations left unresolved run as one list, in the
				// format's own list, up to the next resolved one
				var list []string
				for _, x := range e.XRefs {
					if x.ResolvedHTML == "" {
						list = append(list, formatLink(format, x.Citation, ""))
						continue
					}
					writeList(&b, format, list)
					list = nil
					body, err := render.Render(x.ResolvedHTML, format, a.RenderOptions(a.HTTP().Base.WOL))
					if err != nil {
						return err
					}
					writeSubHeading(&b, format, x.Citation)
					fmt.Fprintf(&b, "%s\n\n", strings.TrimSpace(body))
				}
				writeList(&b, format, list)
			}
			return a.WriteMarkdown(b.String())
		},
	}
	cmd.Flags().BoolVarP(&resolve, "resolve", "r", false, "fetch the full text of the referenced verses")
	return cmd
}

func newBibleMediaCmd(a *app.App) *cobra.Command {
	var (
		images  imageFlags
		quality string
	)
	cmd := &cobra.Command{
		Use:   "media <reference...>",
		Short: "Show images and clips attached to a verse (with captions)",
		Long: `List the pictures and video clips the study bible attaches to the verses,
with their captions; jw bible read takes the same flags.

Examples:
  jw bible media "Luke 2:7"
  jw bible media "Luke 2:7" --image-meta     with the verse, explanation and credit
  jw bible media "Luke 2" --download-images -d pics/`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			lng, err := a.Lang(ctx)
			if err != nil {
				return err
			}
			if images.download && cmd.Flags().Changed("quality") {
				return downloadVerseMedia(ctx, a, lng, strings.Join(args, " "), &images, quality)
			}
			return writeVersePictures(ctx, a, lng, strings.Join(args, " "), &images)
		},
	}
	images.bind(cmd, "the verses")
	cmd.Flags().StringVarP(&quality, "quality", "q", "best",
		"with --download-images, the video quality of a clip's video (the whole video is saved; the listing names the clip's stretch): best, worst, 1080p, 720p, 480p, 360p, 240p")
	return cmd
}

// writeVersePictures lists, or downloads, the pictures and clips the study
// bible attaches to the verses of refs, each picture in its full size.
func writeVersePictures(ctx context.Context, a *app.App, lng model.Language, refs string, images *imageFlags) error {
	items, err := a.Service().BibleMedia(ctx, lng, refs, images.download)
	if err != nil {
		return err
	}
	return images.write(ctx, a, items, "bible-media", refs, fmt.Sprintf(a.Text().MediaOn, refs))
}

// downloadVerseMedia downloads a verse's pictures, and the videos its clips
// are stretches of in the quality asked for: no rendition holds a clip alone.
func downloadVerseMedia(ctx context.Context, a *app.App, lng model.Language, refs string, images *imageFlags, quality string) error {
	items, err := a.Service().BibleMedia(ctx, lng, refs, true)
	if err != nil {
		return err
	}
	var pictures []model.Result
	for _, it := range items {
		if it.Kind != "video" || it.LANK == "" {
			pictures = append(pictures, it)
			continue
		}
		item, err := a.Service().MediaItem(ctx, lng.Symbol, it.LANK)
		if err != nil {
			return err
		}
		if err := downloadMedia(ctx, a, item, downloadOpts{quality: quality, qualitySet: true, dir: images.dir}); err != nil {
			return err
		}
	}
	if len(pictures) == 0 {
		return nil
	}
	return images.write(ctx, a, pictures, "bible-media", refs, fmt.Sprintf(a.Text().MediaOn, refs))
}

func newBibleResearchCmd(a *app.App) *cobra.Command {
	var excerpts bool
	cmd := &cobra.Command{
		Use:   "research <reference...>",
		Short: "Show research-guide references on a verse (publications discussing it)",
		Long: `List the Research Guide entries attached to a verse: publications
that discuss it. Every listing is printed below the verse text it belongs to.
With -x|--excerpts the referenced passage of each publication is fetched and
shown, including a link to the full article.`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			format, err := a.Format()
			if err != nil {
				return err
			}
			lng, err := a.Lang(ctx)
			if err != nil {
				return err
			}
			entries, err := a.Service().Research(ctx, lng, strings.Join(args, " "), excerpts)
			if err != nil {
				return err
			}
			if format == render.JSON {
				return a.WriteJSON(entries)
			}
			if len(entries) == 0 {
				return a.Write(a.Text().NoResearch)
			}
			var b strings.Builder
			for _, e := range entries {
				writeHeading(&b, format, e.Ref)
				if err := writeVerseText(&b, a, format, e.Verse); err != nil {
					return err
				}
				// the entries without a passage run as one list, in the
				// format's own list, up to the next entry with one
				var list []string
				for _, it := range e.Items {
					label := formatLink(format, it.Title, linkTarget(a, firstNonEmpty(it.ArticleURL, it.PCPath)))
					// where the entry is, as a heading names it, else the index
					// that lists it
					if src := firstNonEmpty(it.Citation, it.Source); src != "" {
						label += " (" + formatLink(format, src, "") + ")"
					}
					var body string
					if it.ExcerptHTML != "" {
						out, err := render.Render(it.ExcerptHTML, format, a.RenderOptions(a.HTTP().Base.WOL))
						if err == nil {
							body = strings.TrimSpace(out)
						}
					}
					if body == "" && it.ExcerptErr != "" {
						note := "<p><em>" + html.EscapeString(fmt.Sprintf(a.Text().ResearchExcerptFailed, it.ExcerptErr)) + "</em></p>"
						if out, err := render.Render(note, format, a.RenderOptions(a.HTTP().Base.WOL)); err == nil {
							body = strings.TrimSpace(out)
						}
					}
					if body == "" {
						list = append(list, label)
						continue
					}
					writeList(&b, format, list)
					list = nil
					writeSubHeading(&b, format, label)
					fmt.Fprintf(&b, "%s\n\n", body)
				}
				writeList(&b, format, list)
			}
			return a.WriteMarkdown(b.String())
		},
	}
	cmd.Flags().BoolVarP(&excerpts, "excerpts", "x", false, "fetch the referenced excerpt of each publication")
	return cmd
}

func newBibleBooksCmd(a *app.App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "books",
		Short: "List the 66 bible books with their numbers",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format, err := a.Format()
			if err != nil {
				return err
			}
			// best effort: without a resolvable language the English names stand
			lng, _ := a.Lang(cmd.Context())
			books := a.Service().Books(cmd.Context(), lng)
			for i := range books {
				books[i].Command = jwCommand("bible", "gallery", strconv.Itoa(books[i].Number))
			}
			if format == render.JSON {
				return a.WriteJSON(books)
			}
			var b strings.Builder
			for _, book := range books {
				fmt.Fprintf(&b, "%2d. %s\n", book.Number, book.Name)
			}
			return a.Write(b.String())
		},
	}
	return cmd
}

// writeVerseText renders the verse itself, printed above the study material
// listed for it. A verse without text is skipped.
func writeVerseText(b *strings.Builder, a *app.App, f render.Format, v model.Verse) error {
	if strings.TrimSpace(v.HTML) == "" {
		return nil
	}
	body, err := render.Render(v.HTML, f, a.RenderOptions(a.HTTP().Base.WOL))
	if err != nil {
		return err
	}
	if body = strings.TrimSpace(body); body != "" {
		fmt.Fprintf(b, "%s\n\n", body)
	}
	return nil
}

func writeHeading(b *strings.Builder, f render.Format, text string) {
	switch f {
	case render.Markdown, render.Raw:
		fmt.Fprintf(b, "## %s\n\n", text)
	case render.HTML:
		fmt.Fprintf(b, "<h2>%s</h2>\n", text)
	default:
		fmt.Fprintf(b, "%s\n\n", text)
	}
}

// writeSubHeading heads one entry under a verse. An entry that brings a passage
// with it is headed rather than bulleted: a list item holding several
// paragraphs is legal markdown, but the terminal renderer runs them into the
// bullet's own line, and the passage then reads as part of the citation.
func writeSubHeading(b *strings.Builder, f render.Format, text string) {
	switch f {
	case render.Markdown, render.Raw:
		fmt.Fprintf(b, "### %s\n\n", text)
	case render.HTML:
		fmt.Fprintf(b, "<h3>%s</h3>\n", text)
	default:
		fmt.Fprintf(b, "%s\n\n", text)
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
