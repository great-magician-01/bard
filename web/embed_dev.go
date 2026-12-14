//go:build dev

// Package web exposes the built frontend for the dev build tag, where the
// bundle is read from web/dist on disk (or served by the Vite dev server).
package web

import (
	"io/fs"
	"os"
)

// Dist returns web/dist from disk when it exists.
func Dist() (fs.FS, bool) {
	if info, err := os.Stat("web/dist"); err == nil && info.IsDir() {
		return os.DirFS("web/dist"), true
	}
	return nil, false
}
