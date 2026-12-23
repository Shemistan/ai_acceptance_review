package club

import (
	"encoding/csv"
	"encoding/json"
	"html/template"
	"net/http"
)

type member struct {
	Key    string `json:"key"`
	Mobile string `json:"mobile"`
}

var profile = template.Must(template.New("profile").Parse(`<!doctype html><html lang="ru"><meta charset="utf-8"><title>Клуб</title><h1>{{.Key}}</h1><p>{{.Mobile}}</p></html>`))

func Directory() http.Handler {
	mux := http.NewServeMux()
	m := member{"M7", "+12025550198"}
	mux.HandleFunc("GET /identity", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"group": r.Header.Get("X-Group")})
	})
	mux.HandleFunc("GET /club/M7", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		profile.Execute(w, m)
	})
	mux.HandleFunc("GET /directory/M7", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(m)
	})
	mux.HandleFunc("GET /roster", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/csv")
		out := csv.NewWriter(w)
		out.Comma = ';'
		out.WriteAll([][]string{{"member_key", "cell"}, {m.Key, m.Mobile}})
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		group := r.Header.Get("X-Group")
		if group != "guest" && group != "manager" {
			http.Error(w, "group required", 401)
			return
		}
		mux.ServeHTTP(w, r)
	})
}
