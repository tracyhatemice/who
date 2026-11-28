// Package ui provides the embedded frontend filesystem for the admin dashboard.
package ui

import (
	"embed"
	"io/fs"
	"testing/fstest"
)

//go:embed all:dist
var distFS embed.FS

//go:embed placeholder.html
var placeholderHTML []byte

// FS returns the embedded dist sub-filesystem when dist/index.html exists,
// or an in-memory fallback filesystem serving placeholder.html as index.html.
func FS() (fs.FS, error) {
	if _, err := fs.Stat(distFS, "dist/index.html"); err == nil {
		return fs.Sub(distFS, "dist")
	}
	return fstest.MapFS{
		"index.html": {Data: placeholderHTML},
	}, nil
}
