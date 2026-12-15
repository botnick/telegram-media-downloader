// Package sqliteuri builds the file: URIs that modernc.org/sqlite opens.
package sqliteuri

import (
	"net/url"
	"path/filepath"
	"strings"
)

// File returns a file: URI for a database path with the given query
// (#142). The path is made absolute and always starts with "/", so a
// Windows drive path becomes file:///D:/… — as file://D:/… SQLite reads
// "D:" as a host and refuses it ("invalid uri authority"). A UNC path
// \\server\share\… becomes file:////server/share/…, which SQLite hands
// to Windows unchanged.
func File(path string, query url.Values) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	return fromSlash(filepath.ToSlash(path), query)
}

func fromSlash(p string, query url.Values) string {
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	u := url.URL{Scheme: "file", Path: p, RawQuery: query.Encode()}
	return u.String()
}
