package cli

import (
	"errors"
	"fmt"
	"slices"
	"syscall"
	"testing"

	"github.com/dgrieser/jw-cli/internal/remote"
)

// Short runs get through every part before one is walked again.
func TestPictureStateUnended(t *testing.T) {
	s, err := openPictureState(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	parts := []string{"bible", "library", "media"}
	for i, part := range parts {
		if got := s.unended(parts); !slices.Equal(got, parts[i:]) {
			t.Errorf("%d ended: %v", i, got)
		}
		s.startPass(part, false)
		s.endPass(part)
	}
	if got := s.unended(parts); !slices.Equal(got, parts) {
		t.Errorf("all ended: %v", got)
	}
}

func TestLockFailed(t *testing.T) {
	for _, err := range []error{nil, syscall.ENOSYS, syscall.EOPNOTSUPP} {
		if got := lockFailed("f", err); got != nil {
			t.Errorf("%v: %v", err, got)
		}
	}
	if err := lockFailed("f", syscall.EIO); !errors.Is(err, syscall.EIO) {
		t.Errorf("EIO: %v", err)
	}
}

func TestStepErrors(t *testing.T) {
	none, other := noPicturesError{"Matthew: none"}, errors.New("HTTP 503")
	for _, c := range []struct {
		err        error
		none, gone bool
	}{
		{err: none, none: true},
		{err: errors.Join(none), none: true},
		{err: errors.Join(none, other)},
		{err: errors.New(`media item "pub-x_1_VIDEO" not found in language X`), gone: true},
		{err: fmt.Errorf("step: %w", errors.New(`category "Clips" not found`)), gone: true},
		{err: &remote.Error{Message: `category "Clips" not found`}, gone: true},
		{err: &remote.Error{Message: "GET x: HTTP 404"}, gone: true},
		{err: other},
	} {
		if got := noPictures(c.err); got != c.none {
			t.Errorf("noPictures(%v) = %v", c.err, got)
		}
		if got := isGone(c.err); got != c.gone {
			t.Errorf("isGone(%v) = %v", c.err, got)
		}
	}
}
