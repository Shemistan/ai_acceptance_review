package main

import (
	"strings"
	"testing"
)

// HTTP checks cover the assets actually served. Layout and pixels require the
// separate browser runner and owner-approved references.
func TestHTTP(t *testing.T) {
	h := handler()
	get := func(path, mime string) string {
		w := request(t, h, "GET", path, "", "", "", 200)
		if !strings.Contains(w.Header().Get("Content-Type"), mime) {
			t.Fatal(path, w.Header())
		}
		return w.Body.String()
	}
	page := get("/", "text/html")
	for _, s := range []string{"Фильтры", "Применить", "Только доступные", `type="module"`, `src="/app.js"`, `href="/style.css"`} {
		if !strings.Contains(page, s) {
			t.Fatal(s)
		}
	}
	courses := get("/courses.js", "javascript")
	if !strings.Contains(courses, `id: "map", name: "Картография", available: true`) || !strings.Contains(courses, `id: "sky", name: "Астрономия", available: false`) {
		t.Fatal(courses)
	}
	css := get("/style.css", "text/css")
	wide := variant == "base" || variant == "topic-a"
	if !strings.Contains(css, "overflow: hidden") || strings.Contains(css, "width: 400px") != wide || strings.Contains(css, "width: min(400px, 100%)") == wide {
		t.Fatal(css)
	}
	js := get("/app.js", "javascript")
	for fragment, present := range map[string]bool{
		"courses.filter(":                variant != "base",
		"=> !course.available":           variant == "topic-c",
		"=> course.available":            variant != "base" && variant != "topic-c",
		"if (!available.checked) return": variant == "topic-d",
		"panel.hidden = false":           variant == "topic-e",
		"courses.slice(0, 1)":            variant == "topic-f",
	} {
		if strings.Contains(js, fragment) != present {
			t.Fatalf("unexpected module for %s: %s", variant, fragment)
		}
	}
}
