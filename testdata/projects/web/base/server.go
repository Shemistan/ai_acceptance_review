package main

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed public
var assets embed.FS

func handler() http.Handler {
	root, err := fs.Sub(assets, "public")
	if err != nil {
		panic(err)
	}
	return http.FileServerFS(root)
}
