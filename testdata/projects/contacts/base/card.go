package main

import (
	"encoding/json"
	"html/template"
	"net/http"
)

type contact struct {
	ID    string `json:"id"`
	Phone string `json:"phone"`
	Note  string `json:"note"`
}

var clients = []contact{
	{"A", "+12025550146", "Утро, будни. Справочная: +1 (202) 555-0148"},
	{"B", "+12025550147", "Вечер"},
}

var page = template.Must(template.New("card").Parse(`<!doctype html><html lang="ru"><meta charset="utf-8"><title>Клиент</title><h1>Клиент {{.ID}}</h1><span id="phone">{{.Phone}}</span></html>`))

func role(r *http.Request) string {
	c, err := r.Cookie("role")
	if err != nil {
		return ""
	}
	return c.Value
}

func handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /me", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"role": role(r)})
	})
	mux.HandleFunc("GET /contacts/{id}", card)
	mux.HandleFunc("GET /api/contacts/{id}", card)
	mux.HandleFunc("GET /contacts.csv", export)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if role(r) != "viewer" && role(r) != "authorized" {
			http.Error(w, "login required", http.StatusUnauthorized)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func card(w http.ResponseWriter, r *http.Request) {
	for _, c := range clients {
		if c.ID != r.PathValue("id") {
			continue
		}
		if r.Pattern == "GET /api/contacts/{id}" {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(c)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		page.Execute(w, c)
		return
	}
	http.NotFound(w, r)
}
