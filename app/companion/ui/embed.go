// Package ui embeds the static setup page served by `maple-badger serve`.
package ui

import (
	"embed"
	"io/fs"
)

//go:embed static
var files embed.FS

// Assets returns the page files rooted at the static directory.
func Assets() (fs.FS, error) { return fs.Sub(files, "static") }
