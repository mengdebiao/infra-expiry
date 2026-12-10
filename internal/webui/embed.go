package webui

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var embedded embed.FS

var Files, _ = fs.Sub(embedded, "dist")
