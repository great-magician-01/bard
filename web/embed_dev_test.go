//go:build dev

package web

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestDistUsesConfiguredDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("configured"), 0o600); err != nil {
		t.Fatal(err)
	}
	dist, ok := Dist(dir)
	if !ok {
		t.Fatal("configured frontend directory was not opened")
	}
	data, err := fs.ReadFile(dist, "index.html")
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "configured" {
		t.Fatalf("unexpected index contents: %q", data)
	}
}
