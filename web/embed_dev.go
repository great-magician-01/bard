//go:build dev

// Package web exposes the built frontend for the dev build tag, where the
// bundle is read from web/dist on disk (or served by the Vite dev server).
package web

import (
	"io/fs"
	"os"
	"strings"
)

// Dist returns the configured frontend directory from disk when it exists.
func Dist(webDist ...string) (fs.FS, bool) {
	dir := "web/dist"
	if len(webDist) > 0 && strings.TrimSpace(webDist[0]) != "" {
		dir = webDist[0]
	}
	if info, err := os.Stat(dir); err == nil && info.IsDir() {
		return os.DirFS(dir), true
	}
	return nil, false
}
