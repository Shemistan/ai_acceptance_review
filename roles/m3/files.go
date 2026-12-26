// Package m3 embeds the additional specialist templates for the full catalog.
package m3

import "embed"

//go:embed *.md
var Files embed.FS
