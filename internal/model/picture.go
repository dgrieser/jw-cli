package model

import (
	"errors"
	"image"
	_ "image/gif" // the formats the sites serve
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"slices"

	_ "golang.org/x/image/webp"
)

// Picture is what a picture file is, measured from the file rather than taken
// from what a page says of it (ImageMeta).
type Picture struct {
	// Role is what the picture is for: RoleIllustration, RoleTeaser,
	// RoleGallery or RoleCover.
	Role string `json:"role,omitempty"`
	// Size and Shape sort the pixel size; empty where it cannot be read (an
	// SVG has none).
	Size   string `json:"size,omitempty"`
	Shape  string `json:"shape,omitempty"`
	Width  int    `json:"width,omitempty"`
	Height int    `json:"height,omitempty"`
	Bytes  int64  `json:"bytes,omitempty"`
}

// The roles, sizes and shapes of pictures. No two are the same word, so one
// says which of the three it is.
const (
	RoleIllustration = "illustration" // in an article
	RoleTeaser       = "teaser"       // of another article, on jw.org
	RoleGallery      = "gallery"      // of the study bible
	RoleCover        = "cover"        // of a video or a recording

	SizeThumbnail = "thumbnail" // the longer side below 300 pixels
	SizeSmall     = "small"     // below 800
	SizeMedium    = "medium"    // below 1600
	SizeLarge     = "large"

	ShapeSquare    = "square"    // the sides within a twentieth of each other
	ShapePanorama  = "panorama"  // more than 2.2 times as wide as high
	ShapeLandscape = "landscape" // wider than high
	ShapePortrait  = "portrait"  // higher than wide
)

var (
	PictureRoles  = []string{RoleIllustration, RoleTeaser, RoleGallery, RoleCover}
	PictureSizes  = []string{SizeThumbnail, SizeSmall, SizeMedium, SizeLarge}
	PictureShapes = []string{ShapeSquare, ShapeLandscape, ShapePortrait, ShapePanorama}
)

// Is reports whether one of the words is the picture's role, size or shape.
func (p Picture) Is(words []string) bool {
	return slices.ContainsFunc(words, func(w string) bool {
		return w != "" && (w == p.Role || w == p.Size || w == p.Shape)
	})
}

// Sized is p with a pixel size, sorted by it.
func (p Picture) Sized(width, height int) Picture {
	p.Width, p.Height, p.Size, p.Shape = width, height, "", ""
	if width <= 0 || height <= 0 {
		return p
	}
	switch longer := max(width, height); {
	case longer < 300:
		p.Size = SizeThumbnail
	case longer < 800:
		p.Size = SizeSmall
	case longer < 1600:
		p.Size = SizeMedium
	default:
		p.Size = SizeLarge
	}
	w, h := float64(width), float64(height)
	switch {
	case max(w, h) <= 1.05*min(w, h):
		p.Shape = ShapeSquare
	case w > 2.2*h:
		p.Shape = ShapePanorama
	case w > h:
		p.Shape = ShapeLandscape
	default:
		p.Shape = ShapePortrait
	}
	return p
}

// Measure is p sized by the head of the picture r reads, as it is where that
// cannot be read.
func (p Picture) Measure(r io.Reader) Picture {
	cfg, _, err := image.DecodeConfig(r)
	if err != nil {
		return p
	}
	return p.Sized(cfg.Width, cfg.Height)
}

// MeasureFile is p measured from the file at path.
func (p Picture) MeasureFile(path string) (Picture, error) {
	f, err := os.Open(path)
	if err != nil {
		return p, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return p, err
	}
	if st.IsDir() {
		return p, errors.New("a folder")
	}
	p = p.Measure(f)
	p.Bytes = st.Size()
	return p, nil
}
