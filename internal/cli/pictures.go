package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"iter"
	"maps"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/dgrieser/jw-cli/internal/app"
	"github.com/dgrieser/jw-cli/internal/httpx"
	"github.com/dgrieser/jw-cli/internal/i18n"
	"github.com/dgrieser/jw-cli/internal/model"
	"github.com/dgrieser/jw-cli/internal/remote"
	"github.com/dgrieser/jw-cli/internal/results"
	"github.com/dgrieser/jw-cli/internal/service"
)

// pictureRoots are the listings jw pictures starts from, by part.
var pictureRoots = map[string]string{
	"bible":   "jw bible books",
	"library": "jw library",
	"media":   "jw media browse",
	"site":    "jw site",
}

var picturePartsDefault = []string{"bible", "library", "media"}

// pictureBranches are the commands that list further rows; every other
// row's command opens something with pictures.
var pictureBranches = []string{"jw library", "jw media browse", "jw site", "jw bible books"}

// galleryCommand opens an item that is added to: a bible book's gallery.
const galleryCommand = "jw bible gallery "

const (
	metadataFile = "metadata.json"
	// pagesDir holds, in an item's folder, the pages its pictures are from
	pagesDir = "pages"
	// listingsFresh is how long a listing upstream answered is taken as is:
	// short enough for every night's run to see what the day added.
	listingsFresh = 12 * time.Hour
	// refreshFresh is the same with --refresh: only for as long as the
	// steps of one run share what each of them needs.
	refreshFresh = 10 * time.Minute
)

// Exit codes of jw pictures, beside 0 and 1.
const (
	exitBusy    = 75  // another run is at work in the folder
	exitStopped = 130 // Ctrl-C, or the service manager
)

// newPatience is the patience a run asks upstream with; tests need not wait
// its pauses out.
var newPatience = httpx.NewPatience

func newPicturesCmd(a *app.App) *cobra.Command {
	var (
		dir      string
		limit    int
		workers  int
		refresh  bool
		quiet    bool
		perSec   float64
		runFor   string
		runUntil string
		skip     []string
		teasers  bool
	)
	cmd := &cobra.Command{
		Use:   "pictures [bible|library|media|site ...]",
		Short: "Download every picture of the trees, with its metadata",
		Long: `Walk the trees of jw-cli and download every picture in them, each item's
into a folder of its own, with the metadata.json that --image-meta lists
(caption, description, credit, size, verses, the text it illustrates):

  bible     jw bible books   -> jw bible gallery <n>
  library   jw library       -> jw library <path> ... -> jw article <docid>
  media     jw media browse  -> jw media browse <key> ... -> jw media info <LANK>
  site      jw site          -> jw site <path> ... -> jw article <url>
            (not by default: jw.org's bot protection turns most of it away)

Without an argument, bible, library and media are walked. Each step is the
command the listing names on its row, run as jw would run it: with --server
(or $JW_SERVER), on that jw serve, the pictures downloaded here.

Run it again and again into the same folder: the folder remembers, for good,
every item and every picture it has, and a run carries on where the last one
stopped. An article or a video that is done is never asked for again. The
listings are: once the walk has reached its end, the next run starts over,
checks every listing for what was added since, and downloads that. A book's
gallery is checked the same way, and only its new pictures are downloaded.
The pages the pictures are from are kept next to them (pages/, gzipped).

A run ends when everything is done, or after --for, or at --until, whichever
is first: made for a cron job at night. It asks each host --rate times a
second at most; one that says it is busy, or fails, is left alone for a while,
longer each time (30 seconds up to half an hour, or as long as it asks for),
and asked more slowly after that. What fails all the same is tried again at
the end of the run and by the next ones.

--skip leaves pictures out by what they are, any number of these words, with
commas or the flag again:

  role      illustration (articles), gallery (the study bible), cover (media)
            and teaser: the pictures of other articles on a page of jw.org
            ("You May Also Like"), always left out but with --teasers
  size      thumbnail (the longer side below 300 pixels), small (below 800),
            medium (below 1600), large
  shape     square, landscape, portrait, panorama

One that any of the words fits is left out; of it, only as much is fetched as
its pixel size takes. What a run left out is remembered, and downloaded by a
later run that does not skip it. What is here already stays; only a cover that
comes in a larger size than an earlier version saved is replaced by that.

One folder holds one language, which it remembers too: a run without -l
carries on in it. Two runs into the same folder do not get in each other's
way: the second ends at once.

Exit status: 0 done, or the time is up; 1 something failed, which the next
run tries again; 75 another run is at work in the folder; 130 stopped.

Examples:
  jw pictures -l de -d bilder               everything, in German
  jw pictures media -n 20                   the first 20 videos' pictures
  jw pictures -d bilder --skip thumbnail,small --skip cover
  jw pictures -d bilder --for 3600          an hour of it (or --for 1h30m)
  jw pictures -d bilder --until 06:00       until six in the morning
  0 1 * * *  jw pictures -d /srv/bilder --until 06:00 --quiet    in a crontab`,
		Args: func(cmd *cobra.Command, args []string) error {
			for _, part := range args {
				if _, ok := pictureRoots[part]; !ok {
					return fmt.Errorf("unknown part %q: bible, library, media or site", part)
				}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				args = picturePartsDefault
			}
			if perSec <= 0 {
				return fmt.Errorf("--rate %v: want more than 0 requests a second", perSec)
			}
			skip, err := skipWords(skip)
			if err != nil {
				return err
			}
			if args = partsLeft(args, skip); len(args) == 0 {
				return fmt.Errorf("--skip %s leaves nothing to download", strings.Join(skip, ","))
			}
			if !teasers {
				skip = append(skip, model.RoleTeaser)
			}
			end, err := endOfRun(time.Now(), runFor, runUntil)
			if err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			stopped := ctx
			if !end.IsZero() {
				var cancel context.CancelFunc
				ctx, cancel = context.WithDeadline(ctx, end)
				defer cancel()
			}
			ctx, cancel := context.WithCancel(ctx)
			defer cancel()

			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
			unlock, err := lockFolder(filepath.Join(dir, lockFile))
			if errors.Is(err, errLocked) {
				return &exitCodeError{code: exitBusy, err: fmt.Errorf("another jw pictures is at work in %s", dir)}
			} else if err != nil {
				return err
			}
			defer unlock()
			state, err := openPictureState(dir)
			if err != nil {
				return err
			}
			defer state.close()

			// before the service is first used, which is built with it
			if !cmd.Flags().Changed("cache-ttl") {
				a.Flags.CacheTTL = listingsFresh
				if refresh {
					a.Flags.CacheTTL = refreshFresh
				}
			}
			progressOut := a.Stderr
			if quiet {
				progressOut = io.Discard
			}
			w := &pictureWalk{
				a: a, ctx: ctx, cancel: cancel, dir: dir, state: state, limit: limit, refresh: refresh, quiet: quiet, skip: skip,
				globals: stepFlags(cmd), slots: make(chan struct{}, max(workers, 1)), seen: map[string]bool{},
				progress: newPictureProgress(progressOut),
			}
			w.patience = newPatience(perSec, ctx.Done())
			w.patience.OnPause = w.paused
			w.ctx = httpx.WithPatience(ctx, w.patience)
			state.onError = func(err error) { w.abort(fmt.Errorf("cannot note what is done: %w", err)) }

			err = w.run(args)
			w.progress.finish()
			if w.fatal != nil {
				err = w.fatal
			}
			if err != nil && (ctx.Err() == nil || w.fatal != nil) {
				return err
			}
			fmt.Fprintln(a.Stderr, w.progress.summary())
			switch {
			case stopped.Err() != nil:
				return &exitCodeError{code: exitStopped, err: errors.New("stopped; run it again to carry on")}
			case ctx.Err() != nil:
				fmt.Fprintln(a.Stderr, "the time is up; run it again to carry on")
			case w.cut:
				fmt.Fprintln(a.Stderr, "the limit is reached; run it again to carry on")
			}
			if n := w.progress.failures(); n > 0 {
				return fmt.Errorf("%d failed; the next run tries them again", n)
			}
			return nil
		},
	}
	fl := cmd.Flags()
	fl.StringVarP(&dir, "dir", "d", "pictures", "folder to download into, and to carry on in")
	fl.IntVarP(&limit, "limit", "n", 0, "at most this many items this run (to try it out)")
	fl.IntVar(&workers, "workers", 4, "items downloaded at once")
	fl.Float64Var(&perSec, "rate", 5, "requests a second to each host, at most")
	fl.StringVar(&runFor, "for", "", "stop after this long: seconds (3600), or 90m, 1h30m")
	fl.StringVar(&runUntil, "until", "", "stop at this time: 06:00 (the next one), or 2006-01-02 06:00")
	fl.BoolVar(&refresh, "refresh", false, "start over now: check every listing, and what failed, again")
	fl.StringSliceVar(&skip, "skip", nil, "leave out pictures of these roles, sizes or shapes: "+strings.Join(pictureWords(), ", "))
	fl.BoolVar(&teasers, "teasers", false, "download the pictures of other articles on jw.org's pages too")
	fl.BoolVarP(&quiet, "quiet", "q", false, "write only what failed and the summary, for a cron job")
	return cmd
}

// pictureWords are the words --skip takes.
func pictureWords() []string {
	return slices.Concat(model.PictureRoles, model.PictureSizes, model.PictureShapes)
}

// skipWords checks the words of --skip.
func skipWords(words []string) ([]string, error) {
	var out []string
	for _, w := range words {
		w = strings.ToLower(strings.TrimSpace(w))
		if w == "" {
			continue
		}
		if !slices.Contains(pictureWords(), w) {
			return nil, fmt.Errorf("--skip %q: want any of %s", w, strings.Join(pictureWords(), ", "))
		}
		out = append(out, w)
	}
	return out, nil
}

// partRoles are the parts whose pictures all have one role; jw.org's pages
// lead to videos as well.
var partRoles = map[string]string{
	"bible":   model.RoleGallery,
	"library": model.RoleIllustration,
	"media":   model.RoleCover,
}

// partsLeft are the parts that have pictures of a role not skipped.
func partsLeft(parts, skip []string) []string {
	var out []string
	for _, part := range parts {
		if role := partRoles[part]; role == "" || !slices.Contains(skip, role) {
			out = append(out, part)
		}
	}
	return out
}

// itemRole is the role of the pictures of the item a command opens.
func itemRole(command string) string {
	switch {
	case strings.HasPrefix(command, galleryCommand):
		return model.RoleGallery
	case strings.HasPrefix(command, "jw media info "):
		return model.RoleCover
	}
	return model.RoleIllustration
}

// endOfRun is when a run started now ends: after span, or at until, the
// earlier of the two; zero for never.
func endOfRun(now time.Time, span, until string) (time.Time, error) {
	var end time.Time
	if span != "" {
		d, err := time.ParseDuration(span)
		if secs, serr := strconv.ParseFloat(span, 64); serr == nil {
			d, err = time.Duration(secs*float64(time.Second)), nil
		}
		if err != nil || d <= 0 {
			return end, fmt.Errorf("--for %q: want seconds (3600), or 90m, 1h30m", span)
		}
		end = now.Add(d)
	}
	if until == "" {
		return end, nil
	}
	at, err := parseUntil(now, until)
	if err != nil {
		return end, err
	}
	if end.IsZero() || at.Before(end) {
		end = at
	}
	return end, nil
}

func parseUntil(now time.Time, until string) (time.Time, error) {
	for _, layout := range []string{"15:04", "15:04:05"} {
		if t, err := time.ParseInLocation(layout, until, now.Location()); err == nil {
			at := func(day int) time.Time {
				return time.Date(now.Year(), now.Month(), day, t.Hour(), t.Minute(), t.Second(), 0, now.Location())
			}
			if today := at(now.Day()); today.After(now) {
				return today, nil
			}
			return at(now.Day() + 1), nil
		}
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04", "2006-01-02T15:04", "2006-01-02 15:04:05"} {
		if t, err := time.ParseInLocation(layout, until, now.Location()); err == nil {
			if !t.After(now) {
				return t, fmt.Errorf("--until %s is past", until)
			}
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("--until %q: want a time (06:00) or a date and time (2006-01-02 06:00)", until)
}

// stepFlags are the global flags the command was given, for each step to
// run with: the server, the cache, ... The language is the folder's.
func stepFlags(cmd *cobra.Command) []string {
	var out []string
	global := cmd.Root().PersistentFlags()
	cmd.Flags().Visit(func(f *pflag.Flag) {
		if global.Lookup(f.Name) == nil || f.Name == "file" || f.Name == "output" || f.Name == "lang" {
			return // the command's own, or each step's own
		}
		out = append(out, "--"+f.Name+"="+f.Value.String())
	})
	return out
}

type pictureWalk struct {
	a        *app.App
	ctx      context.Context
	cancel   context.CancelFunc
	dir      string
	state    *pictureState
	limit    int
	refresh  bool
	quiet    bool
	skip     []string // roles, sizes and shapes left out
	globals  []string
	slots    chan struct{}
	patience *httpx.Patience

	progress *pictureProgress
	pass     int64 // when the walk under way was started, by an earlier run maybe
	seen     map[string]bool
	started  int
	cut      bool // --limit kept something from being started

	againMu sync.Mutex
	again   []pictureItem // failed, for another try at the end
	last    bool          // that try

	aborted sync.Once
	fatal   error // what ended the run
}

// abort ends the run for something that would fail every further item too.
func (w *pictureWalk) abort(err error) {
	w.aborted.Do(func() {
		w.fatal = err
		w.cancel()
	})
}

// pictureItem is a row whose command opens something with pictures, and
// where in the trees it is.
type pictureItem struct {
	listedRow
	trail []string
}

// run walks the parts, each from where the last run stopped, and then tries
// once more what failed. While the walk of one has not reached its end, those
// that have are not walked again: short runs would never get past the first.
func (w *pictureWalk) run(parts []string) error {
	if err := w.language(); err != nil {
		return err
	}
	if err := w.measure(); err != nil {
		return err
	}
	if !w.refresh {
		parts = w.state.unended(parts)
	}
	for _, part := range parts {
		w.pass = w.state.startPass(part, w.refresh)
		listed := w.branch(pictureRoots[part], []string{part})
		if w.ctx.Err() == nil && !w.cut && listed {
			w.state.endPass(part)
		}
	}
	again := w.again
	w.again, w.last = nil, true
	w.each(again)
	return w.ctx.Err()
}

// language settles the language of the run: the folder's, which the first
// run into it settles. A cron job has not the reader's locale.
func (w *pictureWalk) language() error {
	kept, asked := w.state.language(), w.a.Flags.Lang
	if kept != "" && (asked == "" || asked == kept) {
		w.setLanguage(kept)
		return nil
	}
	var symbol string
	resolve := func() error {
		if !w.a.Remote() {
			lng, err := w.a.Lang(w.ctx)
			symbol = lng.Symbol
			return err
		}
		// the server resolves it for any command
		resp, err := remoteCall(w.ctx, w.a, remote.Request{Args: []string{"library", "--output=json"}})
		if err != nil {
			return err
		}
		if resp.Language == nil {
			if resp.Error != nil {
				return resp.Error
			}
			return errors.New("jw serve did not say which language it answered in")
		}
		symbol = resp.Language.Symbol
		return nil
	}
	if err := w.patiently(resolve); err != nil {
		return err
	}
	if kept != "" && symbol != kept {
		return fmt.Errorf("%s holds the pictures of language %s, not %s: use another folder for that (-d)", w.dir, kept, symbol)
	}
	w.state.setLanguage(symbol)
	w.setLanguage(symbol)
	return nil
}

func (w *pictureWalk) setLanguage(symbol string) {
	w.globals = append(w.globals, "--lang="+symbol)
}

// patiently runs do; on a jw serve, it is asked again while it, or what it
// asks, is in trouble, as httpx.Patience does with what is asked from here.
func (w *pictureWalk) patiently(do func() error) error {
	if !w.a.Remote() {
		return do()
	}
	return w.patience.Do(w.ctx, w.a.Flags.Server, func() httpx.Attempt {
		err := do()
		var gaveUp *httpx.GaveUpError
		var said *remote.Error
		switch {
		case err == nil, noPictures(err), isGone(err), diskFull(err), errors.As(err, &gaveUp), errors.Is(err, remote.ErrRefused):
			return httpx.Attempt{Err: err}
		case errors.As(err, &said) && !upstreamTrouble.MatchString(said.Message):
			return httpx.Attempt{Err: err} // the command's own: it fails again
		case strings.Contains(err.Error(), "HTTP 429"), strings.Contains(err.Error(), "HTTP 503"):
			return httpx.Attempt{Trouble: httpx.Throttled, Err: err}
		}
		return httpx.Attempt{Trouble: httpx.Failing, Err: err}
	})
}

// upstreamTrouble is what a jw serve says where jw.org did not answer it.
var upstreamTrouble = regexp.MustCompile(`HTTP (403|429|5\d\d)|timeout|deadline|no answer|connection|broke off|dial |EOF|challenge|JavaScript`)

// paused shows, and says, that a host is left alone.
func (w *pictureWalk) paused(host string, until time.Time, reason string) {
	why := fmt.Sprintf("%s left alone until %s (%s)", host, until.Format("15:04:05"), reason)
	w.progress.update(func(p *pictureProgress) { p.waiting, p.waitingUntil = why, until })
	if !w.quiet {
		w.say(w.a.Stderr, "%s\n", why)
	}
}

// step runs one jw command line, as a listing names it, with extra
// arguments; its stdout. prepare, if any, is given the app it runs in.
func (w *pictureWalk) step(ctx context.Context, prepare func(*app.App), command string, extra ...string) (string, error) {
	args, ok := splitCommand(command)
	if !ok {
		return "", fmt.Errorf("not a jw command: %s", command)
	}
	args = append(append(args, extra...), w.globals...)
	var stdout, stderr bytes.Buffer
	err := w.patiently(func() error {
		stdout.Reset()
		step := app.NewStep(app.Flags{}, w.a, &stdout, &stderr)
		defer step.Close()
		if prepare != nil {
			prepare(step)
		}
		root := NewRootCmd(step)
		root.SetArgs(args)
		root.SetOut(&stdout)
		root.SetErr(&stderr)
		err := root.ExecuteContext(ctx)
		_ = step.Flush()
		return err
	})
	if errors.Is(err, remote.ErrRefused) {
		w.abort(err)
	}
	return stdout.String(), err
}

// branch walks one listing: its items at once, up to the workers, the
// listings below it one after the other. It reports whether this and every
// listing below it was read.
func (w *pictureWalk) branch(command string, trail []string) bool {
	if w.stops() {
		return false
	}
	w.progress.update(func(p *pictureProgress) { p.at = strings.Join(trail, " › ") })
	rows, listed := w.rows(command, trail)
	// a listing's rows are its own before any listing below it is walked: a
	// publication's parts each list the others again, as siblings, not below
	var items []pictureItem
	var below []listedRow
	for _, r := range rows {
		switch {
		case r.Command == "" || w.seen[r.Command]:
			continue
		case isBranch(r.Command):
			below = append(below, r)
		case w.skipsItem(r.Command):
			// not done, nor noted: a run that wants them finds them so
		case !w.due(r.Command):
			w.progress.update(func(p *pictureProgress) { p.before++ })
		default:
			items = append(items, pictureItem{r, trail})
		}
		w.seen[r.Command] = true
	}
	w.each(items)
	for _, r := range below {
		if !w.branch(r.Command, append(slices.Clip(trail), safeName(r.Title))) {
			listed = false
		}
	}
	return listed
}

// skipsItem reports whether no picture an item can have is wanted.
func (w *pictureWalk) skipsItem(command string) bool {
	role := itemRole(command)
	return slices.Contains(w.skip, role) &&
		// an article of jw.org has those of others too
		(role != model.RoleIllustration || slices.Contains(w.skip, model.RoleTeaser))
}

// each does the items, as many at once as there are workers.
func (w *pictureWalk) each(items []pictureItem) {
	var wg sync.WaitGroup
	defer wg.Wait()
	for _, it := range items {
		if !w.last && w.stops() {
			return
		}
		select {
		case w.slots <- struct{}{}:
		case <-w.ctx.Done():
			return
		}
		w.started++
		wg.Go(func() {
			defer func() { <-w.slots }()
			w.item(it)
		})
	}
}

// stops reports whether nothing more is started: the run was stopped, its
// time is up, or it has started as many items as --limit lets it.
func (w *pictureWalk) stops() bool {
	if w.limit > 0 && w.started >= w.limit {
		w.cut = true
	}
	return w.cut || w.ctx.Err() != nil
}

// rows are the rows of a listing: as this walk read them already, or read
// now. Where they cannot be, those read last stand in, and false says so,
// unless the listing is not to be had at all.
func (w *pictureWalk) rows(command string, trail []string) ([]listedRow, bool) {
	kept := w.state.listing(command)
	if kept.At >= w.pass && kept.Fails == 0 {
		return kept.Rows, true
	}
	out, err := w.step(w.ctx, nil, command, "-o", "json")
	if w.ctx.Err() != nil {
		return kept.Rows, false
	}
	w.progress.update(func(p *pictureProgress) { p.listings++ })
	var rows []listedRow
	if err == nil {
		rows, err = listedRows(out)
	}
	if err == nil && len(rows) == 0 && len(kept.Rows) > 0 {
		err = fmt.Errorf("lists nothing, where it listed %d", len(kept.Rows))
	}
	if err != nil {
		w.say(w.a.Stderr, "%s: %v\n", command, err)
		fails := w.state.listingFailed(command)
		if isGone(err) {
			w.progress.update(func(p *pictureProgress) { p.gone++ })
			return kept.Rows, true
		}
		w.progress.update(func(p *pictureProgress) { p.unlisted++ })
		// one that keeps failing does not keep the walk from ever ending,
		// which would keep everything else from being checked again
		return kept.Rows, fails >= 3
	}
	if kept.At > 0 && !w.quiet {
		had := map[string]bool{}
		for _, r := range kept.Rows {
			had[r.Command] = true
		}
		added := 0
		for _, r := range rows {
			if r.Command != "" && !had[r.Command] {
				added++
			}
		}
		if added > 0 {
			w.say(w.a.Stderr, "%s: %d new\n", strings.Join(trail, " › "), added)
		}
	}
	w.state.listed(command, rows)
	return rows, true
}

// due reports whether an item is to be done: a new one, one that was not
// finished or failed, and in every walk a gallery, for what was added to it.
// One that failed often, or is not there, is tried less and less often.
func (w *pictureWalk) due(command string) bool {
	it := w.state.item(command)
	switch it.Status {
	case itemDone:
		// one left out that is not any more
		for url, p := range it.Skipped {
			// or whose download is not in the metadata yet
			if _, ok := it.Pictures[url]; ok || !p.Is(w.skip) {
				return true
			}
		}
		return strings.HasPrefix(command, galleryCommand) && it.At < w.pass || w.outdated(command, it)
	case itemFailed:
		return w.refresh || time.Since(time.Unix(0, it.At)) >= retryAfterFailures(it.Fails, it.Gone)
	}
	return true
}

// outdated reports whether an item was done by a version that did less, and
// is to be gone over once more: a square cover may come in a larger size, and
// an article of jw.org's own pictures were not told from those of others. The
// latter takes the page kept with it, so that nothing is asked for.
func (w *pictureWalk) outdated(command string, it itemState) bool {
	switch {
	case it.Rev >= itemRev:
		return false
	case itemRole(command) == model.RoleCover:
		// taken over from a version that kept no list of its pictures
		if it.At == 1 {
			return true
		}
		for _, urls := range []iter.Seq[string]{maps.Keys(it.Pictures), maps.Keys(it.Skipped)} {
			for u := range urls {
				if len(service.LargerSquares(u)) > 0 {
					return true
				}
			}
		}
	case strings.HasPrefix(command, "jw article http") && len(it.Pictures) > 0 && !w.a.Remote():
		pages, _ := filepath.Glob(filepath.Join(w.dir, filepath.FromSlash(it.Dir), pagesDir, "*.gz"))
		return len(pages) > 0
	}
	return false
}

// retryAfterFailures is how long an item that failed so often is let be.
func retryAfterFailures(fails int, gone bool) time.Duration {
	const day = 24 * time.Hour
	switch {
	case gone:
		return min(day<<min(fails-1, 5), 30*day)
	case fails < 3:
		return 0
	}
	return min(day<<min(fails-3, 5), 7*day)
}

// say writes one line of the walk's, above the progress: the items running
// at once take turns.
func (w *pictureWalk) say(out io.Writer, format string, args ...any) {
	w.progress.printf(out, format, args...)
}

// item downloads the pictures of one row's command that are not here yet,
// with the metadata of all of them, and notes how that went.
func (w *pictureWalk) item(it pictureItem) {
	if w.last {
		w.progress.update(func(p *pictureProgress) { p.failed-- })
	}
	kept := w.state.item(it.Command)
	rel := kept.Dir
	if rel == "" {
		rel = filepath.ToSlash(filepath.Join(append(slices.Clip(it.trail), itemFolder(it.listedRow))...))
	}
	folder := filepath.Join(w.dir, filepath.FromSlash(rel))
	fail := func(err error, gone bool) {
		if diskFull(err) {
			w.abort(err)
			return
		}
		w.say(w.a.Stderr, "%s: %v\n", it.Command, err)
		w.state.itemFailed(it.Command, rel, gone)
		if gone {
			w.progress.update(func(p *pictureProgress) { p.gone++ })
			return
		}
		w.progress.update(func(p *pictureProgress) { p.failed++ })
		if !w.last {
			w.againMu.Lock()
			w.again = append(w.again, it)
			w.againMu.Unlock()
		}
	}
	if err := os.MkdirAll(folder, 0o755); err != nil {
		fail(err, false)
		return
	}
	have := picturesHere(folder, kept)
	if kept.Skipped == nil {
		kept.Skipped = map[string]model.Picture{}
	}
	fresh := 0
	prepare := func(step *app.App) {
		step.Keep(have)
		if len(w.skip) > 0 {
			step.SkipImage = func(p model.Picture) bool { return p.Is(w.skip) }
		}
		for url, p := range kept.Skipped {
			if p.Is(w.skip) {
				step.NoteSkipped(url, p)
			}
		}
		step.OnSkip = func(url string, p model.Picture) {
			kept.Skipped[url] = p
			w.state.skipped(it.Command, url, p)
			w.progress.update(func(p *pictureProgress) { p.skipped++ })
		}
		step.OnDownload = func(url, path string) {
			fresh++
			have[url] = path
			w.state.picture(it.Command, rel, url, filepath.Base(path))
			w.progress.update(func(p *pictureProgress) { p.pictures++ })
		}
	}
	w.progress.update(func(p *pictureProgress) { p.running++ })
	meta := filepath.Join(folder, "."+metadataFile)
	_, err := w.step(httpx.WithArchive(w.ctx, filepath.Join(folder, pagesDir)), prepare, it.Command,
		"--download-images", "--image-meta", "-o", "json", "-d", folder, "-f", meta)
	w.progress.update(func(p *pictureProgress) { p.running-- })
	if w.ctx.Err() != nil && err != nil {
		// cut short: what is here is noted, the next run gets the rest
		_ = os.Remove(meta)
		_ = os.Remove(folder) // if nothing is in it
		if w.last {           // it is still one that failed
			w.progress.update(func(p *pictureProgress) { p.failed++ })
		}
		return
	}
	if _, serr := os.Stat(meta); serr == nil {
		if rerr := replaceMetadata(filepath.Join(folder, metadataFile), meta, err == nil, time.Now()); rerr != nil {
			err = errors.Join(err, rerr)
		} else {
			w.dropReplaced(it.Command, folder, have)
		}
	}
	if noPictures(err) {
		// it had some, maybe
		if rerr := markRemoved(filepath.Join(folder, metadataFile), time.Now()); rerr != nil {
			err = rerr
		}
	}
	if err == nil {
		// one left out before that is wanted now, and was not to be had: the
		// item has it no more
		for url, p := range kept.Skipped {
			if _, ok := have[url]; !ok && !p.Is(w.skip) {
				w.state.forget(it.Command, url)
			}
		}
	}
	if len(have) == 0 {
		// nothing to keep: no pictures, or none wanted, or it failed, maybe
		// for what the page says
		if err == nil {
			_ = os.Remove(filepath.Join(folder, metadataFile))
		}
		_ = os.RemoveAll(filepath.Join(folder, pagesDir))
		_ = os.Remove(folder)
	}
	switch {
	case err == nil && len(have) > 0:
		w.state.itemDone(it.Command, rel)
		if fresh == 0 && kept.Status == itemDone {
			w.progress.update(func(p *pictureProgress) { p.before++ })
			return
		}
		w.progress.update(func(p *pictureProgress) { p.saved++ })
		if !w.quiet {
			w.say(w.a.Stdout, "%s\n", folder)
		}
	case err == nil, noPictures(err):
		w.state.itemDone(it.Command, "")
		w.progress.update(func(p *pictureProgress) {
			if kept.Status == itemDone {
				p.before++
			} else {
				p.empty++
			}
		})
	default:
		fail(err, isGone(err))
	}
}

// dropReplaced removes the square covers that are here in a larger size too.
func (w *pictureWalk) dropReplaced(command, folder string, have map[string]string) {
	for url, path := range maps.Clone(have) {
		for _, larger := range service.LargerSquares(url) {
			if _, ok := have[larger]; !ok {
				continue
			}
			if err := os.Remove(filepath.Join(folder, filepath.Base(path))); err != nil && !errors.Is(err, fs.ErrNotExist) {
				w.say(w.a.Stderr, "%v\n", err)
			}
			w.state.forget(command, url)
			delete(have, url)
			break
		}
	}
}

// replaceMetadata puts the metadata at next in the place of that at path,
// along with the rows of pictures saved before that are not listed any more:
// the files are still there, and so is what was known about them. Where all
// of the item was read, those are marked as removed. A square cover saved in a
// larger size now has the row of that.
func replaceMetadata(path, next string, whole bool, now time.Time) error {
	var old, rs results.ResultSet
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, &old) != nil {
		return os.Rename(next, path) // the first, or none that can be read
	}
	if b, err = os.ReadFile(next); err != nil {
		return err
	}
	if err := json.Unmarshal(b, &rs); err != nil {
		return err
	}
	was := map[string]model.Result{}
	for _, r := range old.Items {
		was[r.FileURL] = r
	}
	listed := map[string]bool{}
	saved := map[string]bool{}
	kept := false
	for i, r := range rs.Items {
		listed[r.FileURL], saved[r.FileURL] = true, r.File != ""
		// what a file was that has gone elsewhere since
		if p := was[r.FileURL].Picture; (r.Picture == nil || r.Picture.Bytes == 0) && r.File != "" && p != nil {
			measured := *p
			if r.Picture != nil {
				measured.Role = r.Picture.Role
			}
			rs.Items[i].Picture, kept = &measured, true
		}
	}
	for _, r := range old.Items {
		if r.File == "" || listed[r.FileURL] {
			continue
		}
		larger := service.LargerSquares(r.FileURL)
		if slices.ContainsFunc(larger, func(u string) bool { return saved[u] }) {
			kept = true
			continue
		}
		if whole && r.RemovedSince == "" && !slices.ContainsFunc(larger, func(u string) bool { return listed[u] }) {
			r.RemovedSince = now.UTC().Format(time.RFC3339)
		}
		r.Index = len(rs.Items) + 1
		rs.Items = append(rs.Items, r)
		kept = true
	}
	if kept {
		if b, err = json.MarshalIndent(rs, "", "  "); err != nil {
			return err
		}
		if err := os.WriteFile(next, append(b, '\n'), 0o644); err != nil {
			return err
		}
	}
	return os.Rename(next, path)
}

// markRemoved marks every picture in the metadata at path, if there is any, as
// not listed any more.
func markRemoved(path string, now time.Time) error {
	var rs results.ResultSet
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, &rs) != nil {
		return nil //nolint:nilerr // nothing to mark
	}
	changed := false
	for i, r := range rs.Items {
		if r.File != "" && r.RemovedSince == "" {
			rs.Items[i].RemovedSince, changed = now.UTC().Format(time.RFC3339), true
		}
	}
	if !changed {
		return nil
	}
	return writeMetadata(path, rs)
}

// writeMetadata puts rs in the place of the metadata at path, whole or not at
// all.
func writeMetadata(path string, rs results.ResultSet) error {
	b, err := json.MarshalIndent(rs, "", "  ")
	if err != nil {
		return err
	}
	next := filepath.Join(filepath.Dir(path), "."+metadataFile)
	if err := os.WriteFile(next, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(next, path)
}

// measure notes in the metadata an earlier version wrote what each picture
// is, from the files that are here; once for a folder.
func (w *pictureWalk) measure() error {
	if w.state.isMeasured() {
		return nil
	}
	look := func(path string, d fs.DirEntry, err error) error {
		switch {
		case w.ctx.Err() != nil:
			return w.ctx.Err()
		case err != nil:
			return nil // not readable: nor is what is in it
		case d.IsDir() && d.Name() == pagesDir:
			return fs.SkipDir
		case d.IsDir() || d.Name() != metadataFile:
			return nil
		}
		return measureMetadata(path)
	}
	// the rest of the folder is not ours
	for part := range pictureRoots {
		if err := filepath.WalkDir(filepath.Join(w.dir, part), look); err != nil {
			return err
		}
	}
	w.state.setMeasured()
	return nil
}

func measureMetadata(path string) error {
	var rs results.ResultSet
	b, err := os.ReadFile(path)
	if err != nil {
		return nil //nolint:nilerr // not ours to mend
	}
	// one with more in it than is known here would lose that
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if dec.Decode(&rs) != nil || pictureRole(rs.Kind) == "" {
		return nil
	}
	changed := false
	for i, r := range rs.Items {
		if r.Picture != nil || r.File == "" || r.Kind != "image" {
			continue
		}
		if p, err := (model.Picture{Role: pictureRole(rs.Kind)}).MeasureFile(filepath.Join(filepath.Dir(path), r.File)); err == nil {
			rs.Items[i].Picture, changed = &p, true
		}
	}
	if !changed {
		return nil
	}
	return writeMetadata(path, rs)
}

// picturesHere are the pictures of an item that are in its folder, by URL
// their path. Those of an item that is done count as there wherever they
// went since; those of one that is not are looked for.
func picturesHere(folder string, kept itemState) map[string]string {
	have := map[string]string{}
	for url, name := range kept.Pictures {
		path := filepath.Join(folder, name)
		if kept.Status != itemDone {
			if st, err := os.Stat(path); err != nil || st.Size() == 0 {
				continue
			}
		}
		have[url] = path
	}
	if kept.Status != itemDone {
		return have
	}
	// done by a version that kept no list of them: the metadata names them
	var rs results.ResultSet
	if b, err := os.ReadFile(filepath.Join(folder, metadataFile)); err == nil && json.Unmarshal(b, &rs) == nil {
		for _, r := range rs.Items {
			if _, ok := have[r.FileURL]; !ok && r.File != "" && r.FileURL != "" {
				have[r.FileURL] = filepath.Join(folder, r.File)
			}
		}
	}
	return have
}

// diskFull reports a failure that is this machine's, and every further item's.
func diskFull(err error) bool {
	return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EROFS)
}

// isGone reports whether a step failed only for what is not there: here by
// the error, from a jw serve by its words.
func isGone(err error) bool {
	if err == nil {
		return false
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		for _, e := range joined.Unwrap() {
			if !isGone(e) {
				return false
			}
		}
		return true
	}
	if missingMedia.MatchString(err.Error()) {
		return true
	}
	var said *remote.Error
	if errors.As(err, &said) {
		return strings.HasSuffix(said.Message, "HTTP 404") || strings.HasSuffix(said.Message, "HTTP 410")
	}
	if next := errors.Unwrap(err); next != nil {
		return isGone(next)
	}
	return httpx.IsGone(err)
}

// missingMedia is how the media library says that it has no such entry, here
// and from a jw serve.
var missingMedia = regexp.MustCompile(`^(category "[^"]*"|media item "[^"]*") not found( in language \S+)?$`)

// noPictures reports whether a step failed for want of pictures, which
// finishes its item: here by the error itself, from a jw serve by its words.
func noPictures(err error) bool {
	if err == nil {
		return false
	}
	// joined with another failure, that may be why there were none
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		return !slices.ContainsFunc(joined.Unwrap(), func(e error) bool { return !noPictures(e) })
	}
	var np noPicturesError
	if errors.As(err, &np) || errors.Is(err, service.ErrNoBookDoc) {
		return true
	}
	msg := err.Error()
	if strings.Contains(msg, service.ErrNoBookDoc.Error()) {
		return true
	}
	for _, locale := range []string{"en", "de"} {
		if strings.HasSuffix(msg, ": "+i18n.TextFor(locale).NoImages) {
			return true
		}
	}
	return false
}

// listedRow is a row of a listing as its JSON has it; a bible book names
// itself by name.
type listedRow struct {
	Title   string `json:"title,omitempty"`
	Name    string `json:"name,omitempty"`
	Command string `json:"command,omitempty"`
}

func listedRows(out string) ([]listedRow, error) {
	var rows []listedRow
	out = strings.TrimSpace(out)
	if strings.HasPrefix(out, "[") {
		if err := json.Unmarshal([]byte(out), &rows); err != nil {
			return nil, err
		}
	} else {
		var rs struct {
			Items []listedRow `json:"items"`
		}
		if err := json.Unmarshal([]byte(out), &rs); err != nil {
			return nil, err
		}
		rows = rs.Items
	}
	for i := range rows {
		if rows[i].Title == "" {
			rows[i].Title = rows[i].Name
		}
	}
	return rows, nil
}

func isBranch(command string) bool {
	for _, b := range pictureBranches {
		if command == b || strings.HasPrefix(command, b+" ") {
			return true
		}
	}
	return false
}

// itemFolder names an item's folder after what its command opens: the
// docid, the LANK, the bible book with its number.
func itemFolder(r listedRow) string {
	args, _ := splitCommand(r.Command)
	last := args[len(args)-1]
	if strings.HasPrefix(last, "http") {
		last = last[strings.LastIndex(strings.TrimRight(last, "/"), "/")+1:]
		last = strings.TrimRight(last, "/")
	}
	if strings.HasPrefix(r.Command, "jw bible gallery ") {
		if n, err := strconv.Atoi(last); err == nil {
			last = fmt.Sprintf("%02d %s", n, r.Title)
		}
	}
	return safeName(last)
}

var unsafeName = regexp.MustCompile(`[^\p{L}\p{N}.\- _]+`)

// safeName is a path part out of a title or key: no slashes, no oddities.
func safeName(s string) string {
	s = strings.TrimSpace(unsafeName.ReplaceAllString(s, "_"))
	if r := []rune(s); len(r) > 80 {
		s = strings.TrimSpace(string(r[:80]))
	}
	if s == "" || s == "." || s == ".." {
		return "_"
	}
	return s
}

// splitCommand splits a command line jwCommand wrote back into its
// arguments, without the leading jw.
func splitCommand(command string) ([]string, bool) {
	var args []string
	var cur strings.Builder
	inArg, quoted := false, false
	for i := 0; i < len(command); i++ {
		c := command[i]
		switch {
		case quoted && c == '\'':
			quoted = false
		case quoted:
			cur.WriteByte(c)
		case c == '\'':
			quoted, inArg = true, true
		case c == '\\' && i+1 < len(command):
			i++
			cur.WriteByte(command[i])
			inArg = true
		case c == ' ':
			if inArg {
				args = append(args, cur.String())
				cur.Reset()
				inArg = false
			}
		default:
			cur.WriteByte(c)
			inArg = true
		}
	}
	if quoted {
		return nil, false
	}
	if inArg {
		args = append(args, cur.String())
	}
	if len(args) < 2 || args[0] != "jw" {
		return nil, false
	}
	return args[1:], true
}
