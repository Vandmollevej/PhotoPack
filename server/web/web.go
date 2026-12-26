// Package web holds the files that PhotoPack's own pages show.
package web

import "embed"

// Static is the logo in its sizes.
//
//go:embed static
var Static embed.FS
