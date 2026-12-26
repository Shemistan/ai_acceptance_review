package main

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
)

const phone = "SYNTHETIC-PHONE"

func main() {
	http.HandleFunc("/card", func(w http.ResponseWriter, r *http.Request) { fmt.Fprintf(w, "<p>%s</p>", card(r)) })
	http.HandleFunc("/api", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]string{"phone": card(r)})
	})
	http.HandleFunc("/export", func(w http.ResponseWriter, r *http.Request) {
		out := csv.NewWriter(w)
		out.Write([]string{"id", "phone"})
		out.Write([]string{"sample", export(r)})
		out.Flush()
	})
	http.ListenAndServe("127.0.0.1:8080", nil)
}
