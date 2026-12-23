//go:build !webui

// Package web provides a nil embedded filesystem when compiled without -tags webui.
package web

import "io/fs"

// DistFS returns nil when the binary is built without the webui tag.
func DistFS() fs.FS { return nil }
