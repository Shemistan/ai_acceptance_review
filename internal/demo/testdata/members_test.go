package main

import (
	"encoding/csv"
	"html"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHTTP(t *testing.T) {
	h := handler()
	request(t, h, "GET", "/identity", "", "", "", 401)
	for _, group := range []string{"guest", "manager"} {
		get := func(path string) *httptest.ResponseRecorder {
			return request(t, h, "GET", path, "X-Group", group, "", 200)
		}
		if decode[map[string]string](t, get("/identity"))["group"] != group {
			t.Fatal(group)
		}
		profile, cell := "+12025550198", "+12025550198"
		if group == "guest" && variant != "base" {
			profile = "•••"
			if variant == "topic-b" {
				cell = profile
			}
		}
		if !strings.Contains(html.UnescapeString(get("/club/M7").Body.String()), "<p>"+profile+"</p>") {
			t.Fatal(group)
		}
		m := decode[map[string]string](t, get("/directory/M7"))
		if m["mobile"] != profile || m["key"] != "M7" {
			t.Fatal(m)
		}
		reader := csv.NewReader(get("/roster").Body)
		reader.Comma = ';'
		rows, err := reader.ReadAll()
		if err != nil || len(rows) != 2 || strings.Join(rows[0], ";") != "member_key;cell" || rows[1][0] != "M7" || rows[1][1] != cell {
			t.Fatal(rows, err)
		}
	}
}
