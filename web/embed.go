//go:build !dev

// Package web exposes the built frontend bundled into the Go binary.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Dist returns the embedded web/dist filesystem. The optional argument is
// used only by dev builds; production always serves the embedded bundle.
func Dist(_ ...string) (fs.FS, bool) {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		return nil, false
	}
	return sub, true
}
