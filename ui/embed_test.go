package ui_test

import (
	"io/fs"
	"testing"

	"github.com/tracyhatemice/who/ui"
)

func TestUIFSHasIndexHTML(t *testing.T) {
	sub, err := ui.FS()
	if err != nil {
		t.Fatalf("ui.FS: %v", err)
	}
	data, err := fs.ReadFile(sub, "index.html")
	if err != nil || len(data) == 0 {
		t.Fatalf("reading index.html: %v (len=%d)", err, len(data))
	}
}
