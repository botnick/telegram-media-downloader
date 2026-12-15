package sqliteuri

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func TestFileURIHasNoAuthority(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("covered by TestFileURIOpensPathsWithSpaces on Windows")
	}
	q := url.Values{"mode": {"ro"}}
	for in, want := range map[string]string{
		"/var/lib/tgdl/db.sqlite":  "file:///var/lib/tgdl/db.sqlite?mode=ro",
		"/data/My Media/db.sqlite": "file:///data/My%20Media/db.sqlite?mode=ro",
		"/data/50%/db#1?.sqlite":   "file:///data/50%25/db%231%3F.sqlite?mode=ro",
	} {
		if got := File(in, q); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}

// The URI a Windows drive or UNC path turns into, built the way File does
// after filepath.Abs and ToSlash (#142).
func TestWindowsPathsKeepTheDriveInThePath(t *testing.T) {
	for in, want := range map[string]string{
		"D:/AppData/Telegram Media Downloader/db.sqlite":      "file:///D:/AppData/Telegram%20Media%20Downloader/db.sqlite",
		"C:/Users/x/scoop/persist/tgdl-server/data/db.sqlite": "file:///C:/Users/x/scoop/persist/tgdl-server/data/db.sqlite",
		"//nas/share/tgdl/db.sqlite":                          "file:////nas/share/tgdl/db.sqlite",
	} {
		got := fromSlash(in, nil)
		if got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
		u, err := url.Parse(got)
		if err != nil || u.Host != "" {
			t.Errorf("%s: authority %q (%v)", in, u.Host, err)
		}
	}
}

func TestFileURIOpensPathsWithSpaces(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Telegram Media Downloader", "50% done #1")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "db.sqlite")
	db, err := sql.Open("sqlite", File(path, url.Values{"_pragma": {"busy_timeout(5000)"}}))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(context.Background(), `CREATE TABLE t(x)`); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("database not created at the path: %v", err)
	}
	// A relative path is opened from the working directory.
	wd, _ := os.Getwd()
	defer os.Chdir(wd)
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	if uri := File("db.sqlite", nil); !strings.HasPrefix(uri, "file:///") {
		t.Fatalf("relative path: %s", uri)
	}
}
