// Package contract holds the tests a change was asked to satisfy, written before the change and by
// somebody else than its author. They use the application from the outside: what it does, never how.
package contract

import (
	"errors"
	"strings"
	"testing"

	"image-gallery/internal/domain/image"
)

func TestTagNameStopsAtItsLimit(t *testing.T) {
	longest := image.Tag{Name: strings.Repeat("a", image.MaxTagNameLen)}
	if err := longest.Validate(); err != nil {
		t.Errorf("a tag of %d characters is refused: %v", image.MaxTagNameLen, err)
	}
	tooLong := image.Tag{Name: strings.Repeat("a", image.MaxTagNameLen+1)}
	if err := tooLong.Validate(); !errors.Is(err, image.ErrInvalidTagName) {
		t.Errorf("a tag of %d characters: got %v, want ErrInvalidTagName", image.MaxTagNameLen+1, err)
	}
}
