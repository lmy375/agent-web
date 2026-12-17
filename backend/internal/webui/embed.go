// Package webui carries the built frontend inside the backend binary, so a
// checkout fetched with `go run github.com/...@latest` serves the UI without a
// separate pnpm build.
package webui

import (
	"embed"
	"io/fs"
)

// dist is written in place by `pnpm build` in frontend/ and committed, so any
// commit on the default branch always compiles and serves a UI.
//
//go:embed all:dist
var embedded embed.FS

// Dist returns the built frontend rooted at the site root, index.html at ".".
func Dist() fs.FS {
	sub, err := fs.Sub(embedded, "dist")
	if err != nil {
		panic(err)
	}
	return sub
}
