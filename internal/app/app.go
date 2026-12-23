// Package app is the dependency container shared by all CLI commands. It is
// built once from the global flags and constructs API clients lazily.
package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dgrieser/jw-cli/internal/api/jworg"
	"github.com/dgrieser/jw-cli/internal/api/mediator"
	"github.com/dgrieser/jw-cli/internal/api/pubmedia"
	"github.com/dgrieser/jw-cli/internal/api/search"
	"github.com/dgrieser/jw-cli/internal/api/wol"
	"github.com/dgrieser/jw-cli/internal/httpx"
	"github.com/dgrieser/jw-cli/internal/i18n"
	"github.com/dgrieser/jw-cli/internal/lang"
	"github.com/dgrieser/jw-cli/internal/model"
	"github.com/dgrieser/jw-cli/internal/remote"
	"github.com/dgrieser/jw-cli/internal/render"
	"github.com/dgrieser/jw-cli/internal/results"
	"github.com/dgrieser/jw-cli/internal/service"
)

// Flags holds the values of the global persistent flags.
type Flags struct {
	Lang    string // -l|--lang
	Output  string // -o|--output: html|markdown|text|json
	File    string // -f|--file: write output to file instead of stdout
	NoColor bool
	NoURLs  bool // --no-urls: leave links and URLs out of the output
	Verbose bool

	// hidden overrides for testing against mock servers
	BaseCDN   string
	BaseJWOrg string
	BaseWOL   string
	// BaseApp is app.jw-cdn.org; when only BaseCDN is overridden, the
	// catalogs are asked of it too, so a mock server stands for both
	BaseApp  string
	CacheDir string
	// CacheTTL is how long what upstream answered is used as is before a HEAD
	// request checks whether it changed; zero checks on every use.
	CacheTTL time.Duration
	// CacheMax bounds the cache in bytes, dropping the least recently used
	// entries beyond it; negative turns the cache off, zero is the default.
	CacheMax int64

	// Server is the address of a jw serve to run the commands on (--server,
	// $JW_SERVER); empty runs them here.
	Server string
}

type App struct {
	Flags  Flags
	Stdout io.Writer
	Stderr io.Writer
	// Background, set before the service is first used, brings what is kept
	// up to date behind the readers' backs rather than before they get it:
	// for jw serve, which lives long enough to (see httpx.Background).
	Background bool

	once     sync.Once
	http     *httpx.Client
	cache    *httpx.Cache
	mediator *mediator.Client
	pubmedia *pubmedia.Client
	search   *search.Client
	wol      *wol.Client
	jworg    *jworg.Client
	resolver *lang.Resolver
	svc      *service.Service

	langOnce sync.Once
	language model.Language
	langErr  error

	// framed records that the blank line above terminal output was written.
	framed bool

	// Capture, set when the command runs on jw serve for a client, records
	// what the command does for the client to carry out (see NewCaptured).
	Capture *Capture
	// Unsaved keeps the command's listings from replacing the last one (see
	// NewStep).
	Unsaved bool

	// downloaded is where this command saved what it downloaded, by URL: a
	// listing written after names each of its rows' file.
	downloadedMu sync.Mutex
	downloaded   map[string]string
	kept         map[string]string // saved by an earlier run (Keep)
	// SkipImage, when set, is asked about every picture before it is saved,
	// OnSkip told of each it leaves out.
	SkipImage func(p model.Picture) bool
	OnSkip    func(url string, p model.Picture)
	skipped   map[string]model.Picture
	// OnDownload, when set, is told of every file saved, as it is.
	OnDownload func(url, path string)
	// shared says the service is someone else's — jw serve's — and is not
	// the app's to close.
	shared bool
}

func New(f Flags) *App {
	return &App{Flags: f, Stdout: os.Stdout, Stderr: os.Stderr}
}

// NewCaptured builds the app a command runs in on jw serve for a client of
// it: around the server's own service, so the command draws on everything the
// server keeps, and with its output recorded in c instead of written.
func NewCaptured(f Flags, svc *service.Service, c *Capture) *App {
	a := &App{Flags: f, Capture: c, shared: true}
	a.Stdout = io.Discard
	a.Stderr = captureWriter{c}
	a.once.Do(func() {
		a.svc = svc
		a.http, a.cache = svc.HTTP, svc.Cache
		a.mediator, a.pubmedia, a.search = svc.Mediator, svc.PubMedia, svc.Search
		a.wol, a.jworg, a.resolver = svc.WOL, svc.JWOrg, svc.Langs
	})
	return a
}

// NewStep builds the app one step of a longer command runs in (jw pictures
// runs jw commands one after another): around parent's service, so the steps
// share its cache and clients, writing to stdout and stderr. Its listings are
// not kept as the last one: the reader's stays as it was.
func NewStep(f Flags, parent *App, stdout, stderr io.Writer) *App {
	a := &App{Flags: f, Stdout: stdout, Stderr: stderr, shared: true, Unsaved: true}
	svc := parent.Service()
	a.once.Do(func() {
		a.svc = svc
		a.http, a.cache = svc.HTTP, svc.Cache
		a.mediator, a.pubmedia, a.search = svc.Mediator, svc.PubMedia, svc.Search
		a.wol, a.jworg, a.resolver = svc.WOL, svc.JWOrg, svc.Langs
	})
	return a
}

// Capture is what a command run for a client did, in order, and what the
// client sent along for it.
type Capture struct {
	mu     sync.Mutex
	events []remote.Event
	// Listing is the client's last listing, which an index argument
	// resolves against.
	Listing *results.ResultSet
	// Answers are the client's answers to unfold confirmations, by level.
	Answers map[int]bool
}

// NewCapture starts the record of one command run for req.
func NewCapture(req *remote.Request) *Capture {
	return &Capture{Listing: req.Listing, Answers: req.Answers}
}

// Add records one event.
func (c *Capture) Add(e remote.Event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	// consecutive stderr writes are one event, as the bytes were one stream
	if n := len(c.events); n > 0 && e.Kind == remote.KindStderr && c.events[n-1].Kind == remote.KindStderr {
		c.events[n-1].Text += e.Text
		return
	}
	c.events = append(c.events, e)
}

// Events is what was recorded, in order.
func (c *Capture) Events() []remote.Event {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]remote.Event{}, c.events...)
}

// captureWriter records what a command writes to stderr.
type captureWriter struct{ c *Capture }

func (w captureWriter) Write(p []byte) (int, error) {
	w.c.Add(remote.Event{Kind: remote.KindStderr, Text: string(p)})
	return len(p), nil
}

// Remote reports whether commands run on a jw serve rather than here.
func (a *App) Remote() bool { return a.Flags.Server != "" && a.Capture == nil }

// ResolvedLanguage is the content language, if a command resolved it.
func (a *App) ResolvedLanguage() (model.Language, bool) {
	if a.langErr != nil || a.language.Locale == "" {
		return model.Language{}, false
	}
	return a.language, true
}

// SetLanguage takes the content language as resolved elsewhere — by the jw
// serve a command ran on — so what the client adds itself is worded in it.
// Without effect once the language is resolved.
func (a *App) SetLanguage(lng model.Language) {
	a.langOnce.Do(func() { a.language = lng })
}

func (a *App) init() {
	a.once.Do(func() {
		base := httpx.DefaultBaseURLs()
		if a.Flags.BaseCDN != "" {
			base.CDN, base.App = a.Flags.BaseCDN, a.Flags.BaseCDN
		}
		if a.Flags.BaseApp != "" {
			base.App = a.Flags.BaseApp
		}
		if a.Flags.BaseJWOrg != "" {
			base.JWOrg = a.Flags.BaseJWOrg
		}
		if a.Flags.BaseWOL != "" {
			base.WOL = a.Flags.BaseWOL
		}
		opts := []httpx.Option{httpx.WithBaseURLs(base)}
		// some of wol's servers answer with last year's library; its pages
		// say which, so an older one is never taken for the newest
		if u, err := url.Parse(base.WOL); err == nil {
			opts = append(opts, httpx.WithEditions(wol.Editions{Host: u.Host}))
		}
		if a.Flags.Verbose {
			opts = append(opts, httpx.WithVerbose(func(format string, args ...any) {
				fmt.Fprintf(a.Stderr, format+"\n", args...)
			}))
		}
		fresh := a.Flags.CacheTTL
		if fresh <= 0 {
			fresh = -1 // check on every use
		}
		a.cache = httpx.Open(a.Flags.CacheDir, httpx.CacheOptions{Fresh: fresh, MaxBytes: a.Flags.CacheMax})
		// what upstream answered is kept on disk, so the next command — or
		// jw serve after a restart — does not ask again until it changed
		opts = append(opts, httpx.WithResponseCache(a.cache))
		if a.Background {
			opts = append(opts, httpx.WithBackgroundRevalidation())
		}
		a.http = httpx.New(opts...)
		a.mediator = mediator.NewCached(a.http, a.cache)
		a.pubmedia = pubmedia.New(a.http)
		a.search = search.New(a.http)
		a.wol = wol.New(a.http, a.cache)
		a.jworg = jworg.NewCached(a.http, a.cache)
		a.resolver = &lang.Resolver{Source: a.mediator, Cache: a.cache}
		a.svc = &service.Service{
			HTTP: a.http, Cache: a.cache,
			Mediator: a.mediator, PubMedia: a.pubmedia, Search: a.search,
			WOL: a.wol, JWOrg: a.jworg, Langs: a.resolver,
		}
	})
}

// Service is the shared orchestration layer, built around the same clients the
// commands use directly.
func (a *App) Service() *service.Service {
	a.init()
	return a.svc
}

func (a *App) HTTP() *httpx.Client {
	a.init()
	return a.http
}

func (a *App) Cache() *httpx.Cache {
	a.init()
	return a.cache
}

// Close lets a cache sweep under way finish, so the cache stays within its
// limit even when commands run only briefly.
func (a *App) Close() {
	if a.cache != nil && !a.shared {
		a.cache.Close()
	}
}

func (a *App) Mediator() *mediator.Client {
	a.init()
	return a.mediator
}

func (a *App) PubMedia() *pubmedia.Client {
	a.init()
	return a.pubmedia
}

func (a *App) Search() *search.Client {
	a.init()
	return a.search
}

func (a *App) WOL() *wol.Client {
	a.init()
	return a.wol
}

func (a *App) JWOrg() *jworg.Client {
	a.init()
	return a.jworg
}

// WOLConfig resolves the language then discovers the wol library config.
func (a *App) WOLConfig(ctx context.Context) (wol.Config, error) {
	lng, err := a.Lang(ctx)
	if err != nil {
		return wol.Config{}, err
	}
	return a.wol.ConfigFor(ctx, lng.Locale)
}

func (a *App) Resolver() *lang.Resolver {
	a.init()
	return a.resolver
}

// Lang resolves the --lang flag (or system locale) once and memoizes it.
func (a *App) Lang(ctx context.Context) (model.Language, error) {
	a.init()
	a.langOnce.Do(func() {
		a.language, a.langErr = a.resolver.Resolve(ctx, a.Flags.Lang)
	})
	return a.language, a.langErr
}

// Format parses the -o|--output flag.
func (a *App) Format() (render.Format, error) {
	return render.ParseFormat(a.Flags.Output)
}

// RenderOptions builds the options for rendering a document body: the base URL
// its relative links resolve against, plus the global --no-urls choice.
func (a *App) RenderOptions(baseURL string) render.Options {
	return render.Options{BaseURL: baseURL, NoURLs: a.Flags.NoURLs}
}

// WriteMarkdown writes content whose body is markdown, styling it for the
// terminal under -o markdown. The markdown is written unchanged for -o raw and
// the non-markdown formats, when the target is a file, and when stdout is not a
// terminal — so pipes and redirects stay machine-readable.
func (a *App) WriteMarkdown(content string) error {
	if a.Capture != nil {
		a.Capture.Add(remote.Event{Kind: remote.KindMarkdown, Text: content})
		return nil
	}
	if !a.Styled() {
		return a.Write(content)
	}
	return a.Write(render.ToTerminal(content, render.TerminalOptions{
		Width:   a.Width(),
		NoColor: a.Flags.NoColor,
	}))
}

// Width is the column budget for output, taken from the terminal behind stdout.
func (a *App) Width() int { return render.TerminalWidth(a.Stdout) }

// Text is the catalog for the CLI's own headings, labels and dates. It follows
// the resolved content language, so the frame around an article is in the same
// language as the article. Before (or without) a successful language lookup it
// falls back to the -l|--lang value and then the system locale, which keeps
// output translated even when the language list cannot be fetched.
func (a *App) Text() *i18n.Messages {
	a.init()
	if a.langErr == nil && a.language.Locale != "" {
		return i18n.TextFor(a.language.Locale)
	}
	if a.Flags.Lang != "" {
		return i18n.TextFor(a.Flags.Lang)
	}
	return i18n.TextFor(lang.DetectBCP47())
}

// Styled reports whether output may carry terminal styling: -o markdown is in
// effect (-o raw and the other formats want exact bytes), the target is stdout,
// and stdout is a terminal.
func (a *App) Styled() bool {
	if a.Flags.File != "" {
		return false
	}
	if f, err := a.Format(); err != nil || f != render.Markdown {
		return false
	}
	return render.IsTerminal(a.Stdout)
}

// Write sends content to stdout or, with -f|--file, to a file.
func (a *App) Write(content string) error {
	if a.Capture != nil {
		a.Capture.Add(remote.Event{Kind: remote.KindWrite, Text: content})
		return nil
	}
	if len(content) > 0 && content[len(content)-1] != '\n' {
		content += "\n"
	}
	if a.Flags.File != "" {
		return os.WriteFile(a.Flags.File, []byte(content), 0o644)
	}
	return a.writeStdout(content)
}

// Writef formats a line onto stdout inside the same blank-line frame as Write,
// for commands that report progressively instead of in one block.
func (a *App) Writef(format string, args ...any) error {
	if a.Capture != nil {
		a.Capture.Add(remote.Event{Kind: remote.KindWritef, Text: fmt.Sprintf(format, args...)})
		return nil
	}
	return a.writeStdout(fmt.Sprintf(format, args...))
}

// writeStdout writes to stdout, opening the blank-line frame on the first write.
// Framing a terminal's output makes it stand off from the shell prompt; a pipe,
// a redirect and -f|--file get the bytes unchanged.
func (a *App) writeStdout(content string) error {
	if content == "" {
		return nil
	}
	if !a.framed && a.Flags.File == "" && a.frameable() && render.IsTerminal(a.Stdout) {
		a.framed = true
		if _, err := io.WriteString(a.Stdout, "\n"); err != nil {
			return err
		}
	}
	_, err := io.WriteString(a.Stdout, content)
	return err
}

// frameable reports whether the selected format may be framed by blank lines.
// -o raw is exempt: it exists to hand the markdown over byte for byte, and a
// frame is exactly the kind of decoration it opts out of.
func (a *App) frameable() bool {
	f, err := a.Format()
	return err == nil && f != render.Raw
}

// Flush closes the blank-line frame around terminal output. Commands never call
// it: the root command does, once, after the whole run. A run that printed
// nothing to the terminal — because it wrote a file, or opened the interactive
// browser instead — leaves no stray blank line behind.
func (a *App) Flush() error {
	if !a.framed {
		return nil
	}
	a.framed = false
	_, err := io.WriteString(a.Stdout, "\n")
	return err
}

// WriteJSON marshals v with indentation and writes it like Write.
func (a *App) WriteJSON(v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return a.Write(string(b))
}

// NoteDownload records that url was saved at path.
func (a *App) NoteDownload(url, path string) {
	a.downloadedMu.Lock()
	if a.downloaded == nil {
		a.downloaded = map[string]string{}
	}
	a.downloaded[url] = path
	a.downloadedMu.Unlock()
	if a.OnDownload != nil {
		a.OnDownload(url, path)
	}
}

// Keep has the command take files, by URL the path an earlier run saved each
// at, as downloaded: they are named in its listing, and not fetched again.
func (a *App) Keep(files map[string]string) {
	a.downloadedMu.Lock()
	defer a.downloadedMu.Unlock()
	a.kept = files
}

// NoteSkipped records that the picture at url is left out.
func (a *App) NoteSkipped(url string, p model.Picture) {
	a.downloadedMu.Lock()
	if a.skipped == nil {
		a.skipped = map[string]model.Picture{}
	}
	a.skipped[url] = p
	a.downloadedMu.Unlock()
	if a.OnSkip != nil {
		a.OnSkip(url, p)
	}
}

// Skipped is the picture at url as far as it is known, if it is left out.
func (a *App) Skipped(url string) (model.Picture, bool) {
	a.downloadedMu.Lock()
	defer a.downloadedMu.Unlock()
	p, ok := a.skipped[url]
	return p, ok
}

// NameTaken reports whether a file saved for another URL than url is named
// name.
func (a *App) NameTaken(url, name string) bool {
	a.downloadedMu.Lock()
	defer a.downloadedMu.Unlock()
	for _, files := range []map[string]string{a.downloaded, a.kept} {
		for u, path := range files {
			if u != url && strings.EqualFold(filepath.Base(path), name) {
				return true
			}
		}
	}
	return false
}

// Downloaded is where this command saved url, if it did.
func (a *App) Downloaded(url string) (string, bool) {
	a.downloadedMu.Lock()
	defer a.downloadedMu.Unlock()
	if path, ok := a.downloaded[url]; ok {
		return path, true
	}
	path, ok := a.kept[url]
	return path, ok
}
