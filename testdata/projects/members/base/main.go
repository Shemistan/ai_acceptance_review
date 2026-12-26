package main

import (
	"example.com/members/club"
	"flag"
	"log"
	"net/http"
)

func handler() http.Handler { return club.Directory() }
func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "HTTP listen address")
	flag.Parse()
	log.Fatal(http.ListenAndServe(*addr, handler()))
}
