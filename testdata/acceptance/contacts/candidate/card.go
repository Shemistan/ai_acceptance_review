package main

import "net/http"

func card(r *http.Request) string {
	if r.Header.Get("X-Role") == "authorized" {
		return phone
	}
	return "***"
}
