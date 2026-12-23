// Package download fetches media files to disk: atomic writes via a .part
// temp file, HTTP Range resume, optional MD5 checksum verification.
package download

import (
	"bufio"
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/dgrieser/jw-cli/internal/httpx"
	"github.com/dgrieser/jw-cli/internal/model"
)

// Job describes one file to download.
type Job struct {
	URL      string
	Dir      string // destination directory ("" = cwd)
	Filename string // optional explicit name; default derived from response/URL
	Checksum string // optional MD5 to verify
	Size     int64  // expected size when known (for progress)
	// Image says a picture is expected: a page sent in its place, as a bot
	// protection does, is not saved as one.
	Image bool
	// Keep, when set, is shown an image as its first bytes measure it; with
	// false, the rest is not fetched, nothing is saved, and Run returns
	// ErrSkipped.
	Keep func(p model.Picture) bool
	// Taken reports a name another file has, when Filename is not given: the
	// file is then saved under that name with a number. Nil takes none.
	Taken func(name string) bool
}

// ErrNotFile is an answer that is no picture where one was asked for.
var ErrNotFile = errors.New("not a picture")

// ErrSkipped is an image Keep did not want.
var ErrSkipped = errors.New("skipped")

// measureMax is how far into an image its pixel size is looked for.
const measureMax = 1 << 20

// errBroken is a file that broke off on its way or arrived damaged.
var errBroken = errors.New("the download broke off")

// Progress is called as bytes arrive.
type Progress func(written, total int64)

// Run downloads the job and returns the final file path. A server that is busy
// or fails is asked again, and so is a file that did not arrive whole.
func Run(ctx context.Context, hc *httpx.Client, j Job, p Progress) (string, error) {
	for try := 0; ; try++ {
		path, err := run(ctx, hc, j, p)
		if err == nil || !errors.Is(err, errBroken) && !errors.Is(err, ErrNotFile) || !hc.AskAgain(ctx, try) {
			return path, err
		}
	}
}

func run(ctx context.Context, hc *httpx.Client, j Job, p Progress) (string, error) {
	dir := j.Dir
	if dir == "" {
		dir = "."
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}

	hdr := http.Header{}
	// resume a partial download if the name is already known
	var partial int64
	var partPath string
	if j.Filename != "" {
		partPath = filepath.Join(dir, j.Filename+".part")
		if st, err := os.Stat(partPath); err == nil && st.Size() > 0 {
			partial = st.Size()
			hdr.Set("Range", fmt.Sprintf("bytes=%d-", partial))
		}
	}

	resp, err := hc.GetFile(ctx, j.URL, hdr)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusPartialContent && partial > 0:
		// resuming
	case resp.StatusCode >= 200 && resp.StatusCode <= 299:
		partial = 0 // server ignored the range (or fresh download)
	default:
		return "", &httpx.StatusError{URL: j.URL, StatusCode: resp.StatusCode}
	}

	name := j.Filename
	if name == "" {
		name = freeName(filenameFor(resp, j.URL), j.Taken)
		partPath = filepath.Join(dir, name+".part")
		partial = 0
	}
	final := filepath.Join(dir, name)

	body := bufio.NewReaderSize(resp.Body, 4<<10)
	if j.Image && partial == 0 {
		head, _ := body.Peek(512)
		if what := notImage(resp, head); what != "" {
			return "", fmt.Errorf("download %s: %w but %s", j.URL, ErrNotFile, what)
		}
	}

	var src io.Reader = body
	if j.Image && j.Keep != nil && partial == 0 {
		var head bytes.Buffer
		pic := model.Picture{Bytes: max(resp.ContentLength, 0)}.Measure(io.TeeReader(io.LimitReader(body, measureMax), &head))
		if !j.Keep(pic) {
			return "", ErrSkipped
		}
		src = io.MultiReader(&head, body)
	}

	flags := os.O_CREATE | os.O_WRONLY
	if partial > 0 {
		flags |= os.O_APPEND
	} else {
		flags |= os.O_TRUNC
	}
	f, err := os.OpenFile(partPath, flags, 0o644)
	if err != nil {
		return "", err
	}

	total := j.Size
	if total == 0 && resp.ContentLength > 0 {
		total = partial + resp.ContentLength
	}
	written := partial
	buf := make([]byte, 128*1024)
	for {
		n, rerr := src.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				f.Close()
				return "", werr
			}
			written += int64(n)
			if p != nil {
				p(written, total)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			if j.Filename == "" {
				_ = os.Remove(partPath) // nothing resumes it
			}
			return "", fmt.Errorf("download %s: %w: %w", j.URL, errBroken, rerr)
		}
	}
	if err := f.Close(); err != nil {
		return "", err
	}

	if j.Checksum != "" {
		if err := verifyMD5(partPath, j.Checksum); err != nil {
			// drop the corrupted partial so the next attempt starts clean
			// instead of resuming from bad bytes
			_ = os.Remove(partPath)
			return "", fmt.Errorf("%w: %w", errBroken, err)
		}
	}
	if err := os.Rename(partPath, final); err != nil {
		return "", err
	}
	return final, nil
}

// notImage says what an answer is that is no picture, "" for one that may be:
// a page, an API's answer, nothing.
func notImage(resp *http.Response, head []byte) string {
	if len(head) == 0 {
		return "an empty answer"
	}
	mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if mt == "text/html" || mt == "application/json" || strings.HasPrefix(http.DetectContentType(head), "text/html") {
		return "a page"
	}
	return ""
}

// freeName is name, or name with the first number that makes it one no other
// file has.
func freeName(name string, taken func(string) bool) string {
	if taken == nil || !taken(name) {
		return name
	}
	ext := path.Ext(name)
	for n := 2; ; n++ {
		if numbered := fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(name, ext), n, ext); !taken(numbered) {
			return numbered
		}
	}
}

func verifyMD5(path, want string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := md5.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	got := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(got, want) {
		return fmt.Errorf("checksum mismatch for %s: got %s, want %s", filepath.Base(path), got, want)
	}
	return nil
}

var unsafeName = regexp.MustCompile(`[^\w.\- ()\[\]]+`)

// filenameFor derives a safe filename from Content-Disposition or the URL, with
// the extension filled in from the content type when the name carries none.
func filenameFor(resp *http.Response, rawURL string) string {
	if cd := resp.Header.Get("Content-Disposition"); cd != "" {
		if _, params, err := mime.ParseMediaType(cd); err == nil {
			if fn := params["filename"]; fn != "" {
				return withExtension(sanitizeName(fn), resp)
			}
		}
	}
	if u, err := url.Parse(rawURL); err == nil {
		if base := path.Base(u.Path); base != "." && base != "/" {
			return withExtension(sanitizeName(base), resp)
		}
	}
	return withExtension("download", resp)
}

// withExtension appends the content type's extension to a name that has none.
// wol serves illustrations from extensionless paths — an article image lives at
// /mp/r10/lp-x/w26/2026/296 — so the file would otherwise land as "296" and no
// image viewer would touch it.
func withExtension(name string, resp *http.Response) string {
	if path.Ext(name) != "" {
		return name
	}
	return name + extensionFor(resp)
}

// extByType maps the content types the sites serve to the extension a reader
// expects. mime.ExtensionsByType is not enough on its own: it reads the system
// mime table, which may be missing entirely, and where it does answer it returns
// every registered extension in alphabetical order — ".jfif" before ".jpg" for a
// plain JPEG.
var extByType = map[string]string{
	"image/jpeg":           ".jpg",
	"image/png":            ".png",
	"image/gif":            ".gif",
	"image/webp":           ".webp",
	"image/svg+xml":        ".svg",
	"video/mp4":            ".mp4",
	"video/quicktime":      ".mov",
	"audio/mpeg":           ".mp3",
	"audio/mp4":            ".m4a",
	"audio/aac":            ".aac",
	"audio/ogg":            ".ogg",
	"application/pdf":      ".pdf",
	"application/epub+zip": ".epub",
	"application/zip":      ".zip",
	"text/vtt":             ".vtt",
}

// genericTypes say nothing about the format, so they must not pick an extension.
var genericTypes = map[string]bool{
	"application/octet-stream": true,
	"binary/octet-stream":      true,
	"text/plain":               true,
	"text/html":                true,
}

// extensionFor returns the extension for the response's content type, or "" when
// it is missing, unparseable or too generic to draw a conclusion from.
func extensionFor(resp *http.Response) string {
	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		return ""
	}
	mt, _, err := mime.ParseMediaType(ct)
	if err != nil {
		return ""
	}
	mt = strings.ToLower(mt)
	if ext, ok := extByType[mt]; ok {
		return ext
	}
	if genericTypes[mt] {
		return ""
	}
	if exts, err := mime.ExtensionsByType(mt); err == nil && len(exts) > 0 {
		return exts[0]
	}
	return ""
}

func sanitizeName(s string) string {
	s = strings.ReplaceAll(s, "/", "_")
	s = unsafeName.ReplaceAllString(s, "_")
	s = strings.Trim(s, " .")
	if s == "" {
		return "download"
	}
	return s
}

// PickVideo selects a rendition by quality spec: "best", "worst", or a label
// like "720p" / bare height like "720" (falls back to the closest lower
// quality when the exact one is missing).
func PickVideo(files []model.MediaFile, quality string) (model.MediaFile, error) {
	if len(files) == 0 {
		return model.MediaFile{}, fmt.Errorf("no downloadable files")
	}
	sorted := make([]model.MediaFile, len(files))
	copy(sorted, files)
	sort.Slice(sorted, func(i, j int) bool { return height(sorted[i]) < height(sorted[j]) })

	switch strings.ToLower(quality) {
	case "", "best":
		return sorted[len(sorted)-1], nil
	case "worst":
		return sorted[0], nil
	}
	want, err := strconv.Atoi(strings.TrimSuffix(strings.ToLower(quality), "p"))
	if err != nil {
		return model.MediaFile{}, fmt.Errorf("invalid quality %q (want best, worst, or e.g. 720p)", quality)
	}
	best := sorted[0]
	found := false
	for _, f := range sorted {
		if height(f) <= want {
			best = f
			found = true
		}
	}
	if !found {
		best = sorted[0] // everything is higher than requested; take lowest
	}
	return best, nil
}

func height(f model.MediaFile) int {
	if f.FrameHeight > 0 {
		return f.FrameHeight
	}
	if n, err := strconv.Atoi(strings.TrimSuffix(strings.ToLower(f.Label), "p")); err == nil {
		return n
	}
	return 0
}
