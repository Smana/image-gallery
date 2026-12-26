package contract

import (
	"bytes"
	"context"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"image-gallery/internal/config"
	"image-gallery/internal/platform/storage"
	"image-gallery/internal/platform/storage/storetest"
)

// keyName returns the name a storage key keeps: the sanitized base name, before its timestamp and extension.
func keyName(t *testing.T, key, ext string) string {
	t.Helper()
	last := key[strings.LastIndex(key, "/")+1:]
	trimmed := strings.TrimSuffix(last, ext)
	m := regexp.MustCompile(`^(.*)_([0-9]+)$`).FindStringSubmatch(trimmed)
	if m == nil {
		t.Fatalf("key %q is not <dir>/<dir>/<name>_<timestamp>%s", key, ext)
	}
	return m[1]
}

// TestStorageKeyCutsTheNameAtCharacters pins the name kept in a storage key to at most 100 characters,
// never cut in the middle of one, so the key is always valid UTF-8.
func TestStorageKeyCutsTheNameAtCharacters(t *testing.T) {
	svc, err := storage.NewService(&config.StorageConfig{BucketName: "test-bucket"}, storetest.NewMemStore())
	if err != nil {
		t.Fatalf("storage service: %v", err)
	}

	cases := []struct {
		name     string
		filename string
		kept     string
	}{
		// 64 characters, 121 bytes: a cut at 100 bytes would split the 50th é.
		{"accented under the limit", "a" + strings.Repeat("\u00e9", 60) + ".png", "a" + strings.Repeat("\u00e9", 60)},
		{"accented exactly at the limit", accentedName(104), strings.Repeat("\u00e9", 100)},
		{"accented over the limit", accentedName(150), strings.Repeat("\u00e9", 100)},
		{"ASCII exactly at the limit", asciiName(104), strings.Repeat("a", 100)},
		{"ASCII over the limit", asciiName(150), strings.Repeat("a", 100)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			key, err := svc.Store(context.Background(), tc.filename, "image/png", bytes.NewReader(pngBytes), int64(len(pngBytes)))
			if err != nil {
				t.Fatalf("Store(%q): %v", tc.filename, err)
			}
			if !utf8.ValidString(key) {
				t.Errorf("Store(%q) returned a key that is not valid UTF-8: %q", tc.filename, key)
			}
			kept := keyName(t, key, ".png")
			if kept != tc.kept {
				t.Errorf("Store(%q) kept %q (%d characters) in key %q, want %q (%d characters)",
					tc.filename, kept, utf8.RuneCountInString(kept), key, tc.kept, utf8.RuneCountInString(tc.kept))
			}
			if utf8.RuneCountInString(kept) > 100 {
				t.Errorf("Store(%q) kept %d characters in key %q, want at most 100", tc.filename, utf8.RuneCountInString(kept), key)
			}
		})
	}
}
