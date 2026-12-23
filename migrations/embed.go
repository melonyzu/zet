// Package migrations embeds the SQL schema in the controller binary.
package migrations

import "embed"

//go:embed *.sql
var Files embed.FS
