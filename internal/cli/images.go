package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/spf13/cobra"

	"github.com/dgrieser/jw-cli/internal/app"
	"github.com/dgrieser/jw-cli/internal/model"
	"github.com/dgrieser/jw-cli/internal/remote"
	"github.com/dgrieser/jw-cli/internal/results"
	"github.com/dgrieser/jw-cli/internal/service"
)

// imageFlags are the flags every command that shows something with pictures
// binds alike — a document, the daily text, the meeting material, a passage
// of the bible, a verse's media, a book's gallery, a video: list the
// pictures, list them with everything known about them, download them.
type imageFlags struct {
	list     bool   // --images
	meta     bool   // --image-meta
	download bool   // --download-images
	dir      string // -d, --dir
}

// bind registers the flags on cmd. what names the pictures in the help
// ("the document", "the verses").
func (f *imageFlags) bind(cmd *cobra.Command, what string) {
	fl := cmd.Flags()
	fl.BoolVar(&f.list, "images", false, "list the pictures of "+what+" (jw show|download <n> takes one)")
	fl.BoolVar(&f.meta, "image-meta", false, "list the pictures of "+what+" with everything known about them: caption, description, alt text, credit, size, the verses they go with and the text they illustrate")
	fl.BoolVar(&f.download, "download-images", false, "download the pictures of "+what)
	fl.StringVarP(&f.dir, "dir", "d", "", "download directory (default current directory)")
}

// wanted reports whether a flag asks for the pictures rather than the
// command's usual output.
func (f *imageFlags) wanted() bool { return f.list || f.meta || f.download }

// write lists the pictures, or downloads them; downloaded with --image-meta,
// the listing with their metadata follows. kind and query name the listing
// for jw show|download, header heads it.
func (f *imageFlags) write(ctx context.Context, a *app.App, pictures []model.Result, kind, query, header string) error {
	if f.download {
		var files []model.Result
		for _, p := range pictures {
			if p.FileURL != "" {
				files = append(files, p)
			}
		}
		if len(files) == 0 {
			return noPicturesError{fmt.Sprintf("%s: %s", header, a.Text().NoImages)}
		}
		// one that fails keeps neither the others nor the listing back
		var failed []error
		for _, p := range files {
			d := remote.Download{URL: p.FileURL, Checksum: p.Checksum, Size: p.Filesize, Dir: f.dir, Image: p.Kind == "image", Role: pictureRole(kind)}
			if p.Picture != nil && p.Picture.Role != "" {
				d.Role = p.Picture.Role
			}
			err := downloadFile(ctx, a, d)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				failed = append(failed, err)
			}
		}
		if f.meta {
			rs := results.ResultSet{Kind: kind, Query: query, Items: pictures, Detail: true}
			if err := writeListing(a, rs, header); err != nil {
				failed = append(failed, err)
			}
		}
		return errors.Join(failed...)
	}
	rs := results.ResultSet{Kind: kind, Query: query, Items: pictures, Detail: f.meta}
	return writeListing(a, rs, header)
}

// writeMedia is write for the thumbnails and covers of a media item.
func (f *imageFlags) writeMedia(ctx context.Context, a *app.App, item model.MediaItem) error {
	pictures, err := a.Service().MediaPictures(ctx, item)
	// a listing makes do with the size the library names; a download is not
	// to settle for it because the site was busy, and leaves that one for
	// another time
	if err != nil && f.download {
		pictures = slices.DeleteFunc(pictures, func(p model.Result) bool { return len(service.LargerSquares(p.FileURL)) > 0 })
		if len(pictures) == 0 {
			return err
		}
		return errors.Join(err, f.write(ctx, a, pictures, "media-images", item.LANK, item.Title))
	}
	return f.write(ctx, a, pictures, "media-images", item.LANK, item.Title)
}

// noPicturesError is what --download-images answers for something without
// pictures to download.
type noPicturesError struct{ msg string }

func (e noPicturesError) Error() string { return e.msg }
