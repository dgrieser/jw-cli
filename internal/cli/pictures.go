package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/dgrieser/jw-cli/internal/app"
	"github.com/dgrieser/jw-cli/internal/i18n"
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

// doneFile notes, one command a line, what jw pictures has finished.
const doneFile = ".done"

func newPicturesCmd(a *app.App) *cobra.Command {
	var (
		dir     string
		limit   int
		workers int
		refresh bool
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

Stop it at any time (Ctrl-C): the next run into the same folder carries on.
What is finished is noted in .done there: each item, and each listing whose
items are all finished, so the next run neither downloads nor lists them
again. An item stopped halfway is done again, its pictures downloaded
anew. --refresh lists finished listings again, for what was added since;
finished items are still skipped.

In each metadata.json, every picture names the file it was saved as
("file"), next to it in the folder.

On a terminal, a status line at the bottom shows the progress: time, items
with and without pictures, pictures saved, items done before, speed, and
where the walk is. Off a terminal, the same line is written every minute.

Examples:
  jw pictures -l de -d bilder               everything, in German
  jw pictures media -n 20                   the first 20 videos' pictures
  jw pictures library --refresh             what the library added since`,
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
			if workers < 1 {
				workers = 1
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
			done, err := openDone(filepath.Join(dir, doneFile))
			if err != nil {
				return err
			}
			defer done.close()
			w := &pictureWalk{
				a: a, ctx: ctx, dir: dir, done: done, limit: limit, refresh: refresh,
				globals: stepFlags(cmd), slots: make(chan struct{}, workers), seen: map[string]bool{},
				progress: newPictureProgress(a.Stderr),
			}
			for _, part := range args {
				w.branch(pictureRoots[part], []string{part})
			}
			w.progress.finish()
			fmt.Fprintln(a.Stderr, w.progress.summary())
			if ctx.Err() != nil {
				return &exitCodeError{code: 130, err: errors.New("stopped; run it again to carry on")}
			}
			return nil
		},
	}
	fl := cmd.Flags()
	fl.StringVarP(&dir, "dir", "d", "pictures", "folder to download into, and to carry on in")
	fl.IntVarP(&limit, "limit", "n", 0, "at most this many items this run (to try it out)")
	fl.IntVar(&workers, "workers", 4, "items downloaded at once")
	fl.BoolVar(&refresh, "refresh", false, "list finished listings again, for what was added since")
	return cmd
}

// stepFlags are the global flags the command was given, for each step to
// run with: the language, the server, the cache, ...
func stepFlags(cmd *cobra.Command) []string {
	var out []string
	global := cmd.Root().PersistentFlags()
	cmd.Flags().Visit(func(f *pflag.Flag) {
		if global.Lookup(f.Name) == nil || f.Name == "file" || f.Name == "output" {
			return // the command's own, or each step's own
		}
		out = append(out, "--"+f.Name+"="+f.Value.String())
	})
	return out
}

type pictureWalk struct {
	a       *app.App
	ctx     context.Context
	dir     string
	done    *doneSet
	limit   int
	refresh bool
	globals []string
	slots   chan struct{}

	progress *pictureProgress
	seen     map[string]bool
	started  int
}

// step runs one jw command line, as a listing names it, with extra
// arguments; its stdout.
func (w *pictureWalk) step(command string, extra ...string) (string, error) {
	args, ok := splitCommand(command)
	if !ok {
		return "", fmt.Errorf("not a jw command: %s", command)
	}
	var stdout, stderr bytes.Buffer
	step := app.NewStep(app.Flags{}, w.a, &stdout, &stderr)
	defer step.Close()
	root := NewRootCmd(step)
	root.SetArgs(append(append(args, extra...), w.globals...))
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	err := root.ExecuteContext(w.ctx)
	_ = step.Flush()
	return stdout.String(), err
}

// branch walks one listing: its items at once, up to the workers, the
// listings below it one after the other. It reports whether everything
// below it is finished, which is then noted, so the next run skips it.
func (w *pictureWalk) branch(command string, trail []string) bool {
	if w.ctx.Err() != nil || w.full() {
		return false
	}
	if w.done.has(command) && !w.refresh {
		return true
	}
	w.progress.update(func(p *pictureProgress) { p.at = strings.Join(trail, " › ") })
	out, err := w.step(command, "-o", "json")
	w.progress.update(func(p *pictureProgress) { p.listings++ })
	if err != nil {
		if w.ctx.Err() == nil {
			w.say(w.a.Stderr, "%s: %v\n", command, err)
		}
		return false
	}
	rows, err := listedRows(out)
	if err != nil {
		w.say(w.a.Stderr, "%s: %v\n", command, err)
		return false
	}
	// a listing's rows are its own before any listing below it is walked: a
	// publication's parts each list the others again, as siblings, not below
	var own []listedRow
	for _, r := range rows {
		if r.Command != "" && !w.seen[r.Command] {
			w.seen[r.Command] = true
			own = append(own, r)
		}
	}
	complete := true
	var wg sync.WaitGroup
	var mu sync.Mutex
	for _, r := range own {
		if w.ctx.Err() != nil || w.full() {
			complete = false
			break
		}
		if isBranch(r.Command) {
			if !w.branch(r.Command, append(trail[:len(trail):len(trail)], safeName(r.Title))) {
				complete = false
			}
			continue
		}
		if w.done.has(r.Command) {
			w.progress.update(func(p *pictureProgress) { p.before++ })
			continue
		}
		w.started++
		w.slots <- struct{}{}
		wg.Add(1)
		go func(r listedRow) {
			defer func() { <-w.slots; wg.Done() }()
			if !w.item(r, trail) {
				mu.Lock()
				complete = false
				mu.Unlock()
			}
		}(r)
	}
	wg.Wait()
	if complete && len(rows) > 0 && w.ctx.Err() == nil {
		w.done.add(command)
	}
	return complete && w.ctx.Err() == nil
}

// say writes one line of the walk's, above the progress: the items running
// at once take turns.
func (w *pictureWalk) say(out io.Writer, format string, args ...any) {
	w.progress.printf(out, format, args...)
}

// full reports whether this run has started as many items as --limit lets
// it: the walk ends there.
func (w *pictureWalk) full() bool { return w.limit > 0 && w.started >= w.limit }

// item downloads the pictures of one row's command, with their metadata; it
// reports whether the item is finished, with pictures or none.
func (w *pictureWalk) item(r listedRow, trail []string) bool {
	folder := filepath.Join(append(append([]string{w.dir}, trail...), itemFolder(r))...)
	if err := os.MkdirAll(folder, 0o755); err != nil {
		w.say(w.a.Stderr, "%s: %v\n", r.Command, err)
		return false
	}
	w.progress.update(func(p *pictureProgress) { p.running++ })
	_, err := w.step(r.Command, "--download-images", "--image-meta", "-o", "json",
		"-d", folder, "-f", filepath.Join(folder, "metadata.json"))
	w.progress.update(func(p *pictureProgress) { p.running-- })
	entries, _ := os.ReadDir(folder)
	if len(entries) == 0 {
		_ = os.Remove(folder) // nothing to keep: no pictures, or it failed
	}
	switch {
	case w.ctx.Err() != nil:
		return false
	case err == nil:
		files := 0
		for _, e := range entries {
			if e.Name() != "metadata.json" && !strings.HasSuffix(e.Name(), ".part") {
				files++
			}
		}
		w.progress.update(func(p *pictureProgress) { p.saved++; p.pictures += files })
		w.say(w.a.Stdout, "%s\n", folder)
	case noPictures(err):
		w.progress.update(func(p *pictureProgress) { p.empty++ })
	default:
		w.progress.update(func(p *pictureProgress) { p.failed++ })
		w.say(w.a.Stderr, "%s: %v\n", r.Command, err)
		return false
	}
	w.done.add(r.Command)
	return true
}

// noPictures reports whether a step failed for want of pictures, which
// finishes its item: here by the error itself, from a jw serve by its words.
func noPictures(err error) bool {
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
	Title   string `json:"title"`
	Name    string `json:"name"`
	Command string `json:"command"`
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

// doneSet is what is finished, kept in a file for the next run, each
// command written as soon as it is finished.
type doneSet struct {
	mu   sync.Mutex
	cmds map[string]bool
	f    *os.File
}

func openDone(path string) (*doneSet, error) {
	d := &doneSet{cmds: map[string]bool{}}
	if b, err := os.ReadFile(path); err == nil {
		for line := range strings.SplitSeq(string(b), "\n") {
			if line != "" {
				d.cmds[line] = true
			}
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}
	d.f = f
	return d, nil
}

func (d *doneSet) has(cmd string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.cmds[cmd]
}

func (d *doneSet) add(cmd string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cmds[cmd] {
		return
	}
	d.cmds[cmd] = true
	_, _ = d.f.WriteString(cmd + "\n")
}

func (d *doneSet) close() { _ = d.f.Close() }
