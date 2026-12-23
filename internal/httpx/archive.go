package httpx

import (
	"compress/gzip"
	"context"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// A crawl keeps the pages it takes its files from next to them (jw pictures):
// an article, a picture's own page. They are taken not to change, so a page
// once in the archive is never asked for again, whatever the cache — which is
// bounded, and checks what it holds — has done with it. Listings do change,
// and are not archived: only a read marked Fixed is.

type archiveKey struct{}
type fixedKey struct{}

// WithArchive keeps the fixed pages read under ctx in dir, and reads them
// from there.
func WithArchive(ctx context.Context, dir string) context.Context {
	return context.WithValue(ctx, archiveKey{}, dir)
}

// Fixed marks a read of a page that does not change once it is published.
func Fixed(ctx context.Context) context.Context {
	return context.WithValue(ctx, fixedKey{}, true)
}

// Archiving reports whether ctx keeps the fixed pages it reads.
func Archiving(ctx context.Context) bool {
	dir, _ := ctx.Value(archiveKey{}).(string)
	return dir != ""
}

func archiveOf(ctx context.Context) string {
	if fixed, _ := ctx.Value(fixedKey{}).(bool); !fixed {
		return ""
	}
	dir, _ := ctx.Value(archiveKey{}).(string)
	return dir
}

var archiveUnsafe = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// archivePath is where the page at rawURL is kept in dir: under the last part
// of its address, told apart from others by a hash of all of it.
func archivePath(dir, rawURL string) string {
	rawURL, _, _ = strings.Cut(rawURL, "#")
	bare, _, _ := strings.Cut(rawURL, "?")
	name := strings.Trim(archiveUnsafe.ReplaceAllString(path.Base(bare), "_"), "._")
	if len(name) > 60 {
		name = name[:60]
	}
	return filepath.Join(dir, name+"-"+entryID(rawURL)[:12]+".gz")
}

func loadArchived(dir, rawURL string) ([]byte, bool) {
	f, err := os.Open(archivePath(dir, rawURL))
	if err != nil {
		return nil, false
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return nil, false
	}
	body, err := io.ReadAll(z) // checks the sum: a damaged page is read again
	return body, err == nil && len(body) > 0
}

func saveArchived(dir, rawURL string, body []byte) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".page-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) //nolint:errcheck // gone once renamed
	z := gzip.NewWriter(f)
	_, err = z.Write(body)
	if cerr := z.Close(); err == nil {
		err = cerr
	}
	if cerr := f.Chmod(0o644); err == nil && cerr != nil {
		err = nil // not every system has modes
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), archivePath(dir, rawURL))
}
