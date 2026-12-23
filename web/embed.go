//go:build webui

// Package web embeds the built frontend static assets when compiled with -tags webui.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var raw embed.FS

// DistFS returns the embedded frontend dist filesystem.
func DistFS() fs.FS {
	sub, err := fs.Sub(raw, "dist")
	if err != nil {
		return nil
	}
	return sub
}
