package cli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dgrieser/jw-cli/internal/model"
)

// What jw pictures remembers of a folder, for good: a journal in it, one JSON
// object a line, each written as soon as it is so. A run that is killed loses
// at most the line it was writing, which the next one skips. Lines that later
// ones replaced are dropped when the journal is opened, once they are most
// of it.
const (
	stateFile = ".jw-pictures.jsonl"
	lockFile  = ".jw-pictures.lock"
	// doneFile is what versions before the journal noted, one command a line
	doneFile = ".done"

	stateVersion = 1
	// itemRev is what being done means: 1 since square covers come in their
	// largest size and the pictures of other articles are told apart. See
	// pictureWalk.outdated.
	itemRev = 1
	// syncEvery bounds what a power cut can take
	syncEvery = 10 * time.Second
	// compactFrom is how many lines a journal has before it is worth it
	compactFrom = 1000
)

// lockFailed is what a lock that could not be taken comes to: nothing on a
// file system that knows no locks, which goes without; anything else would
// let two runs write the journal at once.
func lockFailed(path string, err error) error {
	if err == nil || errors.Is(err, errors.ErrUnsupported) {
		return nil
	}
	return fmt.Errorf("cannot lock %s: %w", path, err)
}

// errLocked is a folder another run is at work in.
var errLocked = errors.New("locked")

type itemStatus string

const (
	itemDone   itemStatus = "done"
	itemFailed itemStatus = "failed"
)

// stateLine is one line of the journal; Kind says which of the rest it has.
type stateLine struct {
	Kind string `json:"k"`
	// Version and Lang head the journal ("folder").
	Version int    `json:"v,omitempty"`
	Lang    string `json:"lang,omitempty"`
	// Part is the tree a walk of which was started or ended ("walk").
	Part  string `json:"part,omitempty"`
	Ended bool   `json:"ended,omitempty"`
	// Command is the listing ("list") or the item ("item", "picture", "skip").
	Command string      `json:"c,omitempty"`
	At      int64       `json:"at,omitempty"` // unix nanoseconds
	Rows    []listedRow `json:"rows,omitempty"`
	// Same is a listing with the rows it had.
	Same   bool       `json:"same,omitempty"`
	Fails  int        `json:"fails,omitempty"`
	Gone   bool       `json:"gone,omitempty"`
	Status itemStatus `json:"s,omitempty"`
	Dir    string     `json:"d,omitempty"` // the item's folder, with slashes
	URL    string     `json:"u,omitempty"` // a picture's, and its file's name
	File   string     `json:"f,omitempty"`
	// Picture is what is known of one left out ("skip").
	Picture *model.Picture `json:"p,omitempty"`
	// Measured heads a folder whose metadata says what each file is.
	Measured bool `json:"measured,omitempty"`
	// Rev is the itemRev an item was done with.
	Rev int `json:"r,omitempty"`
}

type walkState struct {
	Started int64
	Ended   bool
}

type listState struct {
	At    int64 // when the rows were read, 0 for never
	Rows  []listedRow
	Fails int // how often in a row it failed since
}

type itemState struct {
	Status   itemStatus
	At       int64
	Dir      string
	Fails    int
	Gone     bool
	Rev      int
	Pictures map[string]string        // by URL, the file's name
	Skipped  map[string]model.Picture // by URL, those left out
}

type pictureState struct {
	mu     sync.Mutex
	f      *os.File
	synced time.Time
	failed bool
	// onError is told, once, that the journal cannot be written
	onError func(error)

	lang     string
	measured bool
	walks    map[string]walkState
	lists    map[string]listState
	items    map[string]itemState
}

func openPictureState(dir string) (*pictureState, error) {
	s := &pictureState{walks: map[string]walkState{}, lists: map[string]listState{}, items: map[string]itemState{}}
	path := filepath.Join(dir, stateFile)
	lines, torn, err := s.load(path)
	if errors.Is(err, fs.ErrNotExist) {
		err = s.importDone(filepath.Join(dir, doneFile))
		lines, torn = -1, false
	}
	if err != nil {
		return nil, err
	}
	// a new journal is written whole, as is one that is mostly outdated
	if live := s.live(); lines < 0 || lines > compactFrom && lines > 2*live {
		if err := s.rewrite(path); err != nil {
			return nil, err
		}
		torn = false
	}
	if s.f, err = os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644); err != nil {
		return nil, err
	}
	if torn {
		if _, err := s.f.WriteString("\n"); err != nil {
			return nil, errors.Join(err, s.f.Close())
		}
	}
	s.synced = time.Now()
	return s, nil
}

// load reads the journal: how many lines it has, and whether the last was cut
// short.
func (s *pictureState) load(path string) (lines int, torn bool, err error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, false, err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 1<<20)
	for {
		b, err := r.ReadBytes('\n')
		if len(b) > 0 {
			lines++
			var l stateLine
			// one that cannot be read was cut short: what it said is done
			// or listed again
			if json.Unmarshal(bytes.TrimSpace(b), &l) == nil {
				if l.Version > stateVersion {
					return 0, false, fmt.Errorf("%s is from a newer jw: update this one", path)
				}
				s.apply(l)
			}
		}
		if err == io.EOF {
			return lines, len(b) > 0, nil
		}
		if err != nil {
			return 0, false, err
		}
	}
}

// importDone takes over the items a version without a journal finished. Its
// listings are read again: it did not note what they listed.
func (s *pictureState) importDone(path string) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	for line := range strings.SplitSeq(string(b), "\n") {
		if line = strings.TrimSpace(line); line != "" && !isBranch(line) {
			s.items[line] = itemState{Status: itemDone, At: 1}
		}
	}
	return err
}

// apply takes one line over into what is known.
func (s *pictureState) apply(l stateLine) {
	switch l.Kind {
	case "folder":
		s.lang, s.measured = l.Lang, l.Measured
	case "walk":
		s.walks[l.Part] = walkState{Started: l.At, Ended: l.Ended}
	case "list":
		st := s.lists[l.Command]
		if st.Fails = l.Fails; l.Fails == 0 || l.At > 0 {
			st.At = l.At
			if !l.Same {
				st.Rows = l.Rows
			}
		}
		s.lists[l.Command] = st
	case "item":
		it := s.items[l.Command]
		it.Status, it.At, it.Fails, it.Gone, it.Rev = l.Status, l.At, l.Fails, l.Gone, l.Rev
		if l.Dir != "" {
			it.Dir = l.Dir
		}
		if l.Status == itemDone {
			maps.DeleteFunc(it.Skipped, func(url string, _ model.Picture) bool { return it.Pictures[url] != "" })
		}
		s.items[l.Command] = it
	case "picture":
		it := s.items[l.Command]
		if l.File == "" { // not one of the item's any more
			delete(it.Pictures, l.URL)
			delete(it.Skipped, l.URL)
			return
		}
		if it.Pictures == nil {
			it.Pictures = map[string]string{}
		}
		// left out before, it stays noted so until the item is done: a run
		// cut short in between has not written the metadata
		it.Pictures[l.URL], it.Dir = l.File, l.Dir
		s.items[l.Command] = it
	case "skip":
		if l.Picture == nil {
			return
		}
		it := s.items[l.Command]
		if it.Skipped == nil {
			it.Skipped = map[string]model.Picture{}
		}
		it.Skipped[l.URL] = *l.Picture
		s.items[l.Command] = it
	}
}

// live is how many lines what is known takes.
func (s *pictureState) live() int {
	n := 1 + len(s.walks) + len(s.lists) + len(s.items)
	for _, it := range s.items {
		n += len(it.Pictures) + len(it.Skipped)
	}
	return n
}

// rewrite writes what is known as a new journal, in place of the old one once
// it is whole.
func (s *pictureState) rewrite(path string) (err error) {
	f, err := os.CreateTemp(filepath.Dir(path), stateFile+"-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			f.Close()
			_ = os.Remove(f.Name())
		}
	}()
	w := bufio.NewWriterSize(f, 1<<20)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	put := func(l stateLine) {
		if err == nil {
			err = enc.Encode(l)
		}
	}
	put(stateLine{Kind: "folder", Version: stateVersion, Lang: s.lang, Measured: s.measured})
	for _, part := range slices.Sorted(maps.Keys(s.walks)) {
		put(stateLine{Kind: "walk", Part: part, At: s.walks[part].Started, Ended: s.walks[part].Ended})
	}
	for _, c := range slices.Sorted(maps.Keys(s.lists)) {
		l := s.lists[c]
		put(stateLine{Kind: "list", Command: c, At: l.At, Rows: l.Rows, Fails: l.Fails})
	}
	for _, c := range slices.Sorted(maps.Keys(s.items)) {
		it := s.items[c]
		for _, u := range slices.Sorted(maps.Keys(it.Pictures)) {
			put(stateLine{Kind: "picture", Command: c, Dir: it.Dir, URL: u, File: it.Pictures[u]})
		}
		for _, u := range slices.Sorted(maps.Keys(it.Skipped)) {
			p := it.Skipped[u]
			put(stateLine{Kind: "skip", Command: c, URL: u, Picture: &p})
		}
		if it.Status != "" {
			put(stateLine{Kind: "item", Command: c, Status: it.Status, At: it.At, Dir: it.Dir, Fails: it.Fails, Gone: it.Gone, Rev: it.Rev})
		}
	}
	if err != nil {
		return err
	}
	if err = w.Flush(); err != nil {
		return err
	}
	_ = f.Chmod(0o644) // not every system has modes
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// note writes a line and takes it over; the caller holds mu.
func (s *pictureState) note(l stateLine) {
	s.apply(l)
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	err := enc.Encode(l)
	if err == nil {
		_, err = s.f.Write(buf.Bytes())
	}
	if err == nil && time.Since(s.synced) > syncEvery {
		s.synced = time.Now()
		err = s.f.Sync()
	}
	if err != nil && !s.failed {
		s.failed = true
		if s.onError != nil {
			s.onError(err)
		}
	}
}

func (s *pictureState) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.f.Sync()
	_ = s.f.Close()
}

func (s *pictureState) language() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lang
}

func (s *pictureState) setLanguage(symbol string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lang != symbol {
		s.note(stateLine{Kind: "folder", Version: stateVersion, Lang: symbol, Measured: s.measured})
	}
}

func (s *pictureState) isMeasured() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.measured
}

func (s *pictureState) setMeasured() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.note(stateLine{Kind: "folder", Version: stateVersion, Lang: s.lang, Measured: true})
}

// unended are the parts whose walk has not reached its end, or all of them
// where every one has.
func (s *pictureState) unended(parts []string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, part := range parts {
		if !s.walks[part].Ended {
			out = append(out, part)
		}
	}
	if len(out) == 0 {
		return parts
	}
	return out
}

// startPass is when the walk of a part under way was started: the one an
// earlier run did not end, or a new one.
func (s *pictureState) startPass(part string, anew bool) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if w := s.walks[part]; w.Started > 0 && !w.Ended && !anew {
		return w.Started
	}
	s.note(stateLine{Kind: "walk", Part: part, At: time.Now().UnixNano()})
	return s.walks[part].Started
}

func (s *pictureState) endPass(part string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.note(stateLine{Kind: "walk", Part: part, At: s.walks[part].Started, Ended: true})
}

func (s *pictureState) listing(command string) listState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lists[command]
}

func (s *pictureState) listed(command string, rows []listedRow) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := stateLine{Kind: "list", Command: command, At: time.Now().UnixNano()}
	if old := s.lists[command]; old.At > 0 && slices.Equal(old.Rows, rows) {
		l.Same = true
	} else {
		l.Rows = rows
	}
	s.note(l)
}

// listingFailed notes that a listing could not be read; how often in a row.
func (s *pictureState) listingFailed(command string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	fails := s.lists[command].Fails + 1
	s.note(stateLine{Kind: "list", Command: command, Fails: fails})
	return fails
}

// item is what is known of an item, with a list of its pictures of its own.
func (s *pictureState) item(command string) itemState {
	s.mu.Lock()
	defer s.mu.Unlock()
	it := s.items[command]
	it.Pictures, it.Skipped = maps.Clone(it.Pictures), maps.Clone(it.Skipped)
	return it
}

func (s *pictureState) picture(command, dir, url, file string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.note(stateLine{Kind: "picture", Command: command, Dir: dir, URL: url, File: file})
}

// forget notes that a picture is not one of the item's any more.
func (s *pictureState) forget(command, url string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.note(stateLine{Kind: "picture", Command: command, URL: url})
}

func (s *pictureState) skipped(command, url string, p model.Picture) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.note(stateLine{Kind: "skip", Command: command, URL: url, Picture: &p})
}

func (s *pictureState) itemDone(command, dir string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.note(stateLine{Kind: "item", Command: command, Status: itemDone, Dir: dir, At: time.Now().UnixNano(), Rev: itemRev})
}

func (s *pictureState) itemFailed(command, dir string, gone bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.note(stateLine{Kind: "item", Command: command, Status: itemFailed, Dir: dir, At: time.Now().UnixNano(),
		Fails: s.items[command].Fails + 1, Gone: gone})
}
