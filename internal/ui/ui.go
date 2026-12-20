package ui

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var distFS embed.FS

var subDistFS = mustSub(distFS, "dist")

func mustSub(fsys fs.FS, dir string) fs.FS {
	sub, err := fs.Sub(fsys, dir)
	if err != nil {
		panic(err)
	}
	return sub
}

// DistFS returns the embedded Vite-built SPA filesystem rooted at dist/.
func DistFS() fs.FS {
	return subDistFS
}
