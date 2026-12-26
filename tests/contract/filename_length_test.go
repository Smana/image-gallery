package contract

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"image-gallery/internal/config"
	"image-gallery/internal/domain/image"
	"image-gallery/internal/platform/storage"
	"image-gallery/internal/platform/storage/storetest"
)

// pngBytes is a byte sequence with a valid PNG signature, enough for the upload's magic-number check.
var pngBytes = append([]byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}, bytes.Repeat([]byte{0}, 16)...)

// accentedName returns a filename of exactly n characters, all but its ".png" extension accented.
func accentedName(n int) string {
	return strings.Repeat("\u00e9", n-len(".png")) + ".png"
}

func asciiName(n int) string {
	return strings.Repeat("a", n-len(".png")) + ".png"
}

// TestFilenameLengthCountsCharacters pins the filename limit to 255 characters, whatever the alphabet,
// in both the domain validation and the upload validation.
func TestFilenameLengthCountsCharacters(t *testing.T) {
	const limit = 255

	cases := []struct {
		name     string
		filename string
		accepted bool
	}{
		{"255 accented characters", accentedName(limit), true},
		{"255 ASCII characters", asciiName(limit), true},
		{"256 accented characters", accentedName(limit + 1), false},
		{"256 ASCII characters", asciiName(limit + 1), false},
	}

	t.Run("image", func(t *testing.T) {
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				img := &image.Image{
					Filename:         tc.filename,
					OriginalFilename: tc.filename,
					ContentType:      "image/png",
					FileSize:         int64(len(pngBytes)),
				}
				err := img.Validate()
				if tc.accepted && err != nil {
					t.Errorf("Image.Validate refuses a filename of %d characters: %v", len([]rune(tc.filename)), err)
				}
				if !tc.accepted && !errors.Is(err, image.ErrInvalidFilename) {
					t.Errorf("Image.Validate on a filename of %d characters: got %v, want ErrInvalidFilename", len([]rune(tc.filename)), err)
				}

				req := &image.CreateImageRequest{
					OriginalFilename: tc.filename,
					ContentType:      "image/png",
					FileSize:         int64(len(pngBytes)),
				}
				err = req.Validate()
				if tc.accepted && err != nil {
					t.Errorf("CreateImageRequest.Validate refuses a filename of %d characters: %v", len([]rune(tc.filename)), err)
				}
				if !tc.accepted && !errors.Is(err, image.ErrInvalidFilename) {
					t.Errorf("CreateImageRequest.Validate on a filename of %d characters: got %v, want ErrInvalidFilename", len([]rune(tc.filename)), err)
				}
			})
		}
	})

	t.Run("upload", func(t *testing.T) {
		svc, err := storage.NewService(&config.StorageConfig{BucketName: "test-bucket"}, storetest.NewMemStore())
		if err != nil {
			t.Fatalf("storage service: %v", err)
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				path, err := svc.Store(context.Background(), tc.filename, "image/png", bytes.NewReader(pngBytes), int64(len(pngBytes)))
				if tc.accepted {
					if err != nil {
						t.Fatalf("an upload with a filename of %d characters is refused: %v", len([]rune(tc.filename)), err)
					}
					if path == "" {
						t.Error("an accepted upload returned an empty storage path")
					}
					return
				}
				if err == nil {
					t.Fatalf("an upload with a filename of %d characters was accepted at %q", len([]rune(tc.filename)), path)
				}
				if !strings.Contains(err.Error(), "security validation failed") || !strings.Contains(err.Error(), "too long") {
					t.Errorf("an upload with a filename of %d characters: got %q, want a security refusal for its length", len([]rune(tc.filename)), err)
				}
			})
		}
	})
}
