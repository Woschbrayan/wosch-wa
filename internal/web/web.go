// Package web embute o painel (HTML/CSS/JS estáticos, sem build).
package web

import (
	"embed"
	"io/fs"
)

//go:embed static
var static embed.FS

func FS() fs.FS {
	sub, _ := fs.Sub(static, "static")
	return sub
}
