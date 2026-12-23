package main

import (
	"encoding/csv"
	"net/http"
)

func export(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	out := csv.NewWriter(w)
	out.Write([]string{"id", "phone", "note"})
	for _, c := range clients {
		out.Write([]string{c.ID, c.Phone, c.Note})
	}
	out.Flush()
}
