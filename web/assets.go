//go:build webui

// Package web exposes the compiled frontend to the HTTP controller.
package web

import (
	"embed"
	"io/fs"
)

//go:embed dist
var compiled embed.FS

func Assets() fs.FS {
	root, err := fs.Sub(compiled, "dist")
	if err != nil {
		panic(err)
	}
	return root
}
