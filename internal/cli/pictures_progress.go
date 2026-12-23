package cli

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/term"

	"github.com/dgrieser/jw-cli/internal/render"
)

// pictureProgress is what jw pictures has done so far. On a terminal it is a
// status line kept at the bottom of stderr, redrawn as it changes and every
// second, with the walk's own lines scrolling above it; otherwise a line of
// it is written every minute, for a log.
type pictureProgress struct {
	mu      sync.Mutex
	err     io.Writer
	live    bool
	shown   bool // the status line is on the screen
	start   time.Time
	logged  time.Time
	stopped chan struct{}

	saved, empty, failed int // items this run
	gone                 int // items and listings that are not there
	unlisted             int // listings that failed
	pictures             int // files saved
	skipped              int // pictures left out (--skip)
	before               int // items finished by an earlier run
	listings             int // listings walked
	running              int // items downloading now
	at                   string
	waiting              string // the host left alone, until when
	waitingUntil         time.Time
}

func newPictureProgress(stderr io.Writer) *pictureProgress {
	p := &pictureProgress{err: stderr, live: render.IsTerminal(stderr), start: time.Now(), stopped: make(chan struct{})}
	p.logged = p.start
	go p.tick()
	return p
}

func (p *pictureProgress) tick() {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-p.stopped:
			return
		case <-t.C:
			p.mu.Lock()
			switch {
			case p.live:
				p.draw()
			case time.Since(p.logged) >= time.Minute:
				p.logged = time.Now()
				fmt.Fprintln(p.err, p.status())
			}
			p.mu.Unlock()
		}
	}
}

// update changes the counts under the lock, then shows them.
func (p *pictureProgress) update(change func(p *pictureProgress)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	change(p)
	if p.live {
		p.draw()
	}
}

// printf writes a line of the walk's above the status line.
func (p *pictureProgress) printf(out io.Writer, format string, args ...any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.clear()
	fmt.Fprintf(out, format, args...)
	if p.live {
		p.draw()
	}
}

// finish takes the status line away for good.
func (p *pictureProgress) finish() {
	close(p.stopped)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.clear()
	p.live = false
}

func (p *pictureProgress) clear() {
	if p.shown {
		fmt.Fprint(p.err, "\r\033[K")
		p.shown = false
	}
}

func (p *pictureProgress) draw() {
	line := p.status()
	if width := p.width(); width > 1 {
		line = truncateColumns(line, width-1)
	}
	fmt.Fprint(p.err, "\r\033[K"+line)
	p.shown = true
}

func (p *pictureProgress) width() int {
	f, ok := p.err.(*os.File)
	if !ok {
		return 0
	}
	cols, _, err := term.GetSize(int(f.Fd()))
	if err != nil {
		return 0
	}
	return cols
}

// status is the progress in one line: time, items finished and how, the
// pictures saved, the speed, where the walk is.
func (p *pictureProgress) status() string {
	elapsed := time.Since(p.start).Round(time.Second)
	done := p.saved + p.empty
	parts := []string{clock(elapsed)}
	if time.Now().Before(p.waitingUntil) {
		parts = append(parts, p.waiting)
	}
	parts = append(parts,
		fmt.Sprintf("%d items: %d with %d pictures, %d without", done, p.saved, p.pictures, p.empty))
	if n := p.failed + p.unlisted; n > 0 {
		parts = append(parts, fmt.Sprintf("%d failed", n))
	}
	if p.before > 0 {
		parts = append(parts, fmt.Sprintf("%d done before", p.before))
	}
	if secs := elapsed.Seconds(); secs >= 5 && done > 0 {
		parts = append(parts, fmt.Sprintf("%.1f/s", float64(done)/secs))
	}
	if p.running > 0 {
		parts = append(parts, fmt.Sprintf("%d running", p.running))
	}
	if p.at != "" {
		parts = append(parts, p.at)
	}
	return strings.Join(parts, " · ")
}

// summary is the last word of a run.
func (p *pictureProgress) summary() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := fmt.Sprintf("%d with %d pictures, %d without, %d failed", p.saved, p.pictures, p.empty, p.failed+p.unlisted)
	if p.skipped > 0 {
		s += fmt.Sprintf(", %d pictures skipped", p.skipped)
	}
	if p.gone > 0 {
		s += fmt.Sprintf(", %d not there", p.gone)
	}
	if p.before > 0 {
		s += fmt.Sprintf(", %d done before", p.before)
	}
	return s + fmt.Sprintf(", %d listings in %s", p.listings, clock(time.Since(p.start).Round(time.Second)))
}

// failures is how many items and listings failed in the end.
func (p *pictureProgress) failures() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.failed + p.unlisted
}

// clock is a duration as h:mm:ss, or m:ss below an hour.
func clock(d time.Duration) string {
	h, m, s := int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%d:%02d", m, s)
}

// truncateColumns cuts s to at most width columns, the cut marked with "…".
func truncateColumns(s string, width int) string {
	if render.StringWidth(s) <= width {
		return s
	}
	r := []rune(s)
	for len(r) > 0 && render.StringWidth(string(r))+1 > width {
		r = r[:len(r)-1]
	}
	return string(r) + "…"
}
