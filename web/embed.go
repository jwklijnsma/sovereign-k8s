// Package web holds the console's browser files (embedded in the binary, so
// the console needs no CDN or network).
package web

import (
	"embed"
	"io/fs"
)

//go:embed static
var files embed.FS

// Static is the document root.
func Static() fs.FS {
	sub, err := fs.Sub(files, "static")
	if err != nil {
		panic(err)
	}
	return sub
}
