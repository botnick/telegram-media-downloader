package webassets

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

func TestEmbeddedSPAHasEntryPoint(t *testing.T) {
	if _, err := fs.ReadFile(FS, "public/index.html"); err != nil {
		t.Fatalf("embedded index.html: %v", err)
	}
}

// The dashboard must work without internet access: pages, styles and scripts
// load nothing from other sites, except a font the user picks.
func TestNothingLoadsFromOtherSites(t *testing.T) {
	load := regexp.MustCompile(`(?:<(?:script|img|iframe)[^>]*\ssrc=|<link[^>]*(?:stylesheet|preconnect|preload)[^>]*href=|<link[^>]*href=["']https?:[^>]*stylesheet|url\()["']?(?:https?:)?//[^"')]+|https?://(?:cdn\.|cdnjs\.|unpkg\.|fonts\.)[^"'\s]+`)
	err := fs.WalkDir(FS, "public", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.Contains(name, "/vendor/") || !strings.HasSuffix(name, ".html") && !strings.HasSuffix(name, ".js") && !strings.HasSuffix(name, ".css") {
			return err
		}
		data, err := fs.ReadFile(FS, name)
		for _, found := range load.FindAllString(string(data), -1) {
			if !strings.HasPrefix(found, "https://fonts.googleapis.com/css2?family=") {
				t.Errorf("%s loads %s", name, found)
			}
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}
