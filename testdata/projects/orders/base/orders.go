package main

import (
	"encoding/csv"
	"encoding/json"
	"net/http"
	"strconv"
	"sync"
)

type order struct {
	ID    string `json:"id"`
	Owner string `json:"owner"`
	State string `json:"state"`
}

func handler() http.Handler {
	var mu sync.Mutex
	rows := []order{}
	var serial int
	mux := http.NewServeMux()
	mux.HandleFunc("GET /me", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]string{"role": "reader", "id": "R1"})
	})
	mux.HandleFunc("POST /fixtures/orders", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			State string `json:"state"`
		}
		if json.NewDecoder(r.Body).Decode(&input) != nil || (input.State != "active" && input.State != "archived") {
			http.Error(w, "invalid state", 400)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		serial++
		item := order{"order-" + strconv.Itoa(serial), "R1", input.State}
		rows = append(rows, item)
		w.WriteHeader(201)
		json.NewEncoder(w).Encode(item)
	})
	mux.HandleFunc("GET /fixtures/orders", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		json.NewEncoder(w).Encode(rows)
	})
	mux.HandleFunc("DELETE /fixtures/orders", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		rows = []order{}
		mu.Unlock()
		w.WriteHeader(204)
	})
	list := func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		flag := "absent"
		if query.Has("include_archived") {
			flag = query.Get("include_archived")
			if flag != "true" && flag != "false" {
				http.Error(w, "invalid flag", 400)
				return
			}
		}
		w.Header().Set("X-Include-Archived", flag)
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path == "/orders" {
			json.NewEncoder(w).Encode(rows)
			return
		}
		w.Header().Set("Content-Type", "text/csv")
		out := csv.NewWriter(w)
		out.Write([]string{"id", "owner", "state"})
		for _, item := range rows {
			out.Write([]string{item.ID, item.Owner, item.State})
		}
		out.Flush()
	}
	mux.HandleFunc("GET /orders", list)
	mux.HandleFunc("GET /orders.csv", list)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		required := "reader"
		if r.URL.Path == "/fixtures/orders" {
			required = "fixture"
		}
		if r.Header.Get("X-Role") != required {
			http.Error(w, "role required", 403)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		mux.ServeHTTP(w, r)
	})
}
