package main

import (
	"embed"
	"example.com/learning/api"
	"net/http"
)

//go:embed client/index.html client/app.js shared/lesson.js
var assets embed.FS

func handler() http.Handler {
	mux := http.NewServeMux()
	api.Register(mux)
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		body, _ := assets.ReadFile("client/index.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(body)
	})
	mux.Handle("GET /", http.FileServerFS(assets))
	return mux
}
