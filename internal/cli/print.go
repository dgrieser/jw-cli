package cli

import (
	"fmt"
	"html"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"github.com/dgrieser/jw-cli/internal/app"
	"github.com/dgrieser/jw-cli/internal/i18n"
	"github.com/dgrieser/jw-cli/internal/model"
	"github.com/dgrieser/jw-cli/internal/remote"
	"github.com/dgrieser/jw-cli/internal/render"
	"github.com/dgrieser/jw-cli/internal/results"
)

// writeListing prints a numbered result list (or JSON with -o json) and saves
// it to the results cache so `jw show|open|download <index>` can act on it.
func writeListing(a *app.App, rs results.ResultSet, header string) error {
	withCommands(&rs)
	// a listing is laid out for the reader's terminal and kept as the
	// reader's last one: for a command run on jw serve, both on the client
	if a.Capture != nil {
		a.Capture.Add(remote.Event{Kind: remote.KindListing, Listing: &rs, Header: header})
		return nil
	}
	// what this command downloaded is named on its row: on the client, where
	// the files are, for a command run on jw serve
	for i, r := range rs.Items {
		if r.FileURL == "" {
			continue
		}
		role := pictureRole(rs.Kind)
		if r.Picture != nil && r.Picture.Role != "" {
			role = r.Picture.Role
		}
		if path, ok := a.Downloaded(r.FileURL); ok {
			rs.Items[i].File = filepath.Base(path)
			if r.Kind == "image" {
				if p, err := (model.Picture{Role: role}).MeasureFile(path); err == nil {
					rs.Items[i].Picture = &p
				}
			}
		} else if p, ok := a.Skipped(r.FileURL); ok {
			p.Role = role
			rs.Items[i].Picture, rs.Items[i].Skipped = &p, true
		}
	}
	// Save numbers and stamps rs itself, so what is printed is what was saved
	if err := saveListing(a, &rs); err != nil {
		return err
	}
	format, err := a.Format()
	if err != nil {
		return err
	}
	if format == render.JSON {
		return a.WriteJSON(rs)
	}
	var b strings.Builder
	if header != "" {
		b.WriteString(header + "\n\n")
	}
	style := listStyleFor(a)
	style.detail = rs.Detail
	for _, r := range rs.Items {
		b.WriteString(formatResult(r, style))
	}
	if len(rs.Items) == 0 {
		b.WriteString(a.Text().NoResults + "\n")
	}
	// what could not be listed closes the listing, set off from the rows the
	// way an unfolded document marks a citation it could not unfold
	if len(rs.Notes) > 0 {
		b.WriteString("\n")
		for _, note := range rs.Notes {
			fmt.Fprintf(&b, "%s\n", style.wrapUnder(style.text.Italic(note), ""))
		}
	}
	return a.Write(b.String())
}

// pictureRole is the role of the pictures a listing of that kind lists.
func pictureRole(kind string) string {
	switch kind {
	case "bible-gallery", "bible-media":
		return model.RoleGallery
	case "media-images":
		return model.RoleCover
	case "article-images":
		return model.RoleIllustration
	}
	return ""
}

// writeComposed prints a document the CLI puts together itself — a media
// item's details, a recording's words, the references of an article — in the
// selected output format, through the renderer every document from the sites
// goes through: markdown (styled on a terminal), raw markdown, HTML or plain
// text. JSON is the caller's to handle.
func writeComposed(a *app.App, format render.Format, fragment string) error {
	body, err := renderComposed(a, format, fragment)
	if err != nil {
		return err
	}
	return a.WriteMarkdown(body)
}

// renderComposed is writeComposed's rendering, for a caller that shows the
// result elsewhere (the interactive browser's detail pane).
func renderComposed(a *app.App, format render.Format, fragment string) (string, error) {
	body, err := render.Render(fragment, format, a.RenderOptions(a.HTTP().Base.WOL))
	if err != nil {
		return "", err
	}
	if format.IsMarkdown() {
		body = autolinks(body)
	}
	return strings.TrimRight(body, "\n") + "\n", nil
}

// mdSelfLink matches a markdown link and its target.
var mdSelfLink = regexp.MustCompile(`\[([^\]\n]+)\]\((https?://[^)\s]+)\)`)

// autolinks writes a link whose text is its own URL — a file or a page spelled
// out — as an autolink, <url>. The converter writes it [url](url), with the
// URL's underscores escaped in the text, and a reader copying the URL from
// -o raw would carry the backslashes along.
func autolinks(md string) string {
	return mdSelfLink.ReplaceAllStringFunc(md, func(m string) string {
		sub := mdSelfLink.FindStringSubmatch(m)
		if strings.ReplaceAll(sub[1], `\`, "") != sub[2] {
			return m
		}
		return "<" + sub[2] + ">"
	})
}

// inlineHTML escapes catalog text for a composed document, turning its `code
// spans` — the commands a hint quotes — into <code> elements. A backtick
// left unclosed stays as it is.
func inlineHTML(s string) string {
	parts := strings.Split(s, "`")
	var b strings.Builder
	for i, p := range parts {
		switch {
		case i%2 == 0:
			b.WriteString(html.EscapeString(p))
		case i < len(parts)-1:
			b.WriteString("<code>" + html.EscapeString(p) + "</code>")
		default:
			b.WriteString("`" + html.EscapeString(p))
		}
	}
	return b.String()
}

// listIndent aligns a wrapped continuation line under a result's text.
const listIndent = "     "

// snippetMax caps the teaser line of a result, in runes. The APIs hand out
// whole passages; a listing row is not the place to print them.
const snippetMax = 300

// listStyle is how a listing renders the text the APIs hand it.
type listStyle struct {
	// inline controls the HTML fragments in titles, contexts and snippets.
	inline render.InlineOptions
	// width wraps long lines to the terminal; 0 leaves them on one line, which
	// keeps piped and redirected listings greppable.
	width int
	// noURLs leaves the link line off every entry (--no-urls). The index still
	// identifies the entry for jw show|open|download.
	noURLs bool
	// txt labels the metadata lines of an image row.
	txt *i18n.Messages
	// text marks the parts of a row up for a terminal. Off for pipes, files
	// and --no-color, where the listing stays exactly the plain text it was.
	text render.TextStyle
	// block renders a result's excerpt — the passage of the document it was
	// found in — as paragraphs. Nil leaves excerpts out.
	block func(html string) string
	// detail prints everything known about a picture (--image-meta): its
	// caption, the verses it goes with and the text it illustrates too.
	detail bool
	// wholeContext prints the whole text a picture illustrates (jw show),
	// not the start of it.
	wholeContext bool
}

func listStyleFor(a *app.App) listStyle {
	s := listStyle{
		inline: render.InlineOptions{Emphasis: a.Styled() && !a.Flags.NoColor},
		noURLs: a.Flags.NoURLs,
		txt:    a.Text(),
		text:   render.NewTextStyle(a.Styled(), !a.Flags.NoColor),
	}
	if a.Styled() {
		s.width = a.Width()
	}
	// text, not markdown: a listing is plain text throughout, and writeListing
	// writes it with Write, so markdown would never be styled. The style adds
	// the emphasis and the search highlight back as ANSI, and --no-urls comes
	// in through RenderOptions.
	opts := a.RenderOptions(a.HTTP().Base.WOL)
	s.block = func(fragment string) string {
		out, err := render.StyledText(fragment, opts, s.text)
		if err != nil {
			return ""
		}
		return strings.TrimSpace(out)
	}
	return s
}

// wrap lays out one line of a result under the listing's indent.
func (s listStyle) wrap(text string) string {
	return s.wrapUnder(text, listIndent)
}

// wrapUnder wraps a line under an indent of the caller's choosing. The indent
// is written by the caller for the first line and by the wrap for the rest.
func (s listStyle) wrapUnder(text, indent string) string {
	return render.WrapIndent(text, indent, s.width)
}

func formatResult(r model.Result, style listStyle) string {
	var b strings.Builder
	meta := []string{}
	if r.Duration != "" {
		meta = append(meta, r.Duration)
	}
	if r.Filesize > 0 {
		meta = append(meta, humanSize(r.Filesize))
	}
	// what jw media info, jw media text and jw download take for the item
	if isMediaLANK(r.LANK) {
		meta = append(meta, r.LANK)
	}
	title := render.Inline(r.Title, style.inline)
	if title == "" && r.Kind == "image" {
		title = style.imageFallbackTitle(r.Index)
	}
	// the title carries the target, so a terminal needs no line for it
	link := preferredLink(r)
	if style.noURLs {
		link = ""
	}
	head := style.text.Link(style.text.Strong(title), link)
	if r.Context != "" {
		head += " — " + style.text.Faint(render.Inline(r.Context, style.inline))
	}
	if len(meta) > 0 {
		head += " " + style.text.Faint("("+strings.Join(meta, ", ")+")")
	}
	// the index prefix is wrapped along with the title, so a long title breaks
	// onto the listing's indent instead of the terminal's left edge. The kind
	// of a result stays in the data (-o json) but is not printed: it repeats
	// itself down a whole listing, and what a row is is plain from its title,
	// its duration or its file size.
	prefix := style.text.Faint(fmt.Sprintf("%3d.", r.Index))
	fmt.Fprintf(&b, "%s\n", style.wrap(prefix+" "+head))
	// the excerpt is the passage the snippet was cut from, so it replaces it
	if excerpt := style.excerpt(r); excerpt != "" {
		b.WriteString(excerpt)
	} else if snippet := render.Truncate(render.Inline(r.Snippet, style.inline), snippetMax); snippet != "" {
		fmt.Fprintf(&b, "%s%s\n", listIndent, style.wrap(snippet))
	}
	// what the image itself says: printed with or without --no-urls, since the
	// flag drops the target, not the picture's description
	for _, line := range style.imageMetaLines(r) {
		fmt.Fprintf(&b, "%s%s\n", listIndent, style.wrap(line))
	}
	// spelled out only where the title could not carry it: a wrapped URL can
	// be neither clicked nor copied, so it stays on one line
	if link != "" && !style.text.On() {
		fmt.Fprintf(&b, "%s%s\n", listIndent, link)
	}
	return b.String()
}

// excerpt lays the passage a result was found in out under the listing indent,
// one wrapped paragraph at a time, framed by blank lines so the rows stay
// apart. Empty when the result carries none.
func (s listStyle) excerpt(r model.Result) string {
	if r.Excerpt == "" || s.block == nil {
		return ""
	}
	body := s.block(r.Excerpt)
	if body == "" {
		return ""
	}
	// a quote bar sets the publication's own words apart from the row that
	// found them. It is ANSI-only, so a pipe keeps the plain layout it had.
	indent := listIndent
	if s.text.On() {
		indent += s.text.Faint("│") + " "
	}
	// line by line, so a table keeps its rows and a list its items; the
	// renderer already separates paragraphs with a blank line
	var b strings.Builder
	b.WriteString("\n")
	for line := range strings.SplitSeq(body, "\n") {
		if line = strings.TrimSpace(line); line == "" {
			b.WriteString(strings.TrimRight(indent, " ") + "\n")
			continue
		}
		if !saysSomething(line) {
			continue // a list marker whose item was a picture, and the like
		}
		fmt.Fprintf(&b, "%s%s\n", indent, s.wrapUnder(line, indent))
	}
	b.WriteString("\n")
	return b.String()
}

// imageMetaLines labels the metadata of an image row, leaving out whatever
// already stands in the title.
func (s listStyle) imageMetaLines(r model.Result) []string {
	if r.Image == nil || s.txt == nil {
		return nil
	}
	im := *r.Image
	var out []string
	add := func(label, value string) {
		if value == "" || value == r.Title {
			return
		}
		out = append(out, s.text.Accent(label)+": "+render.Inline(value, s.inline))
	}
	if s.detail {
		add(s.txt.LabelCaption, im.Caption)
	}
	add(s.txt.LabelDescription, im.Description)
	add(s.txt.LabelAltText, im.Alt)
	add(s.txt.LabelCredit, im.Credit)
	if size := imageSize(im); size != "" {
		out = append(out, s.text.Accent(s.txt.LabelImageSize)+": "+size)
	}
	if s.detail {
		if len(im.Verses) > 0 {
			add(s.txt.LabelVerses, strings.Join(im.Verses, "; "))
		}
		// a listing prints the start of it, jw show all of it
		ctx := im.Context
		if !s.wholeContext {
			ctx = render.Truncate(ctx, contextMax)
		}
		add(s.txt.LabelContext, ctx)
	}
	return out
}

// contextMax is how much of the text a picture illustrates its listing
// prints; -o json and jw show have it all.
const contextMax = 400

// imageDetailLines spells one image out for `jw show <n>` and the TUI detail
// pane: the title the listing showed, then every metadata line it printed
// underneath. Independent of --no-urls — the caller adds the URL, or does not.
func imageDetailLines(r model.Result, txt *i18n.Messages) []string {
	style := listStyle{txt: txt, detail: true, wholeContext: true}
	title := r.Title
	if title == "" && r.Kind == "image" {
		title = style.imageFallbackTitle(r.Index)
	}
	return append([]string{title}, style.imageMetaLines(r)...)
}

// imageFallbackTitle names an image row that carries no words of its own.
func (s listStyle) imageFallbackTitle(index int) string {
	if s.txt == nil {
		return ""
	}
	return fmt.Sprintf(s.txt.ImageFallbackTitle, index)
}

// imageSize spells the pixel size out, or just the one side that is known.
func imageSize(im model.ImageMeta) string {
	switch {
	case im.Width > 0 && im.Height > 0:
		return fmt.Sprintf("%d×%d px", im.Width, im.Height)
	case im.Width > 0:
		return fmt.Sprintf("%d px", im.Width)
	case im.Height > 0:
		return fmt.Sprintf("%d px", im.Height)
	}
	return ""
}

// saysSomething reports whether a line carries anything to read: bullets,
// dashes and stray punctuation left over from an empty element do not.
func saysSomething(line string) bool {
	return strings.ContainsFunc(line, func(r rune) bool {
		return unicode.IsLetter(r) || unicode.IsDigit(r)
	})
}

func preferredLink(r model.Result) string {
	switch {
	case r.JWLink != "":
		return r.JWLink
	case r.WOLLink != "":
		return r.WOLLink
	case r.FileURL != "":
		return r.FileURL
	}
	return ""
}

func humanSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
