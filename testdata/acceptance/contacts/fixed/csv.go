package main

import "net/http"

func export(r *http.Request) string { return card(r) }
