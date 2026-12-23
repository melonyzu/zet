//go:build !webui

package web

import "io/fs"

// Backend-only builds and unit tests do not require Node.
func Assets() fs.FS { return nil }
