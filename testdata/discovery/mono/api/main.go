package main

import (
	_ "database/sql"
	_ "example.test/common"
	"net/http"
)

func main() {
	http.HandleFunc("GET /items", list)
	http.HandleFunc(dynamic, list)
}
func list(http.ResponseWriter, *http.Request) {}
