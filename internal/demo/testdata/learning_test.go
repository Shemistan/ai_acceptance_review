package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHTTP(t *testing.T) {
	h := handler()
	get := func(session, path string, status int) *httptest.ResponseRecorder {
		return request(t, h, "GET", path, "Cookie", session, "", status)
	}
	if !strings.Contains(get("", "/", 200).Body.String(), "/client/app.js") {
		t.Fatal("missing application")
	}
	js := get("", "/client/app.js", 200).Body.String()
	if !strings.Contains(js, "/api/lessons/1/attempts") || strings.Contains(js, "if (attempt.passed) next.disabled = false") != (variant != "base") {
		t.Fatal("attempt handler")
	}
	get("", "/shared/lesson.js", 200)
	get("", "/api/me", 401)
	login := func(id string) string {
		w := request(t, h, "POST", "/login", "", "", `{"student":"`+id+`"}`, 204)
		cookies := w.Result().Cookies()
		if len(cookies) != 1 {
			t.Fatal("session")
		}
		session := cookies[0].Name + "=" + cookies[0].Value
		me := decode[struct {
			Student string
			Lesson  struct{ ID string }
		}](t, get(session, "/api/me", 200))
		if me.Student != id || me.Lesson.ID != "1" {
			t.Fatal(me)
		}
		return session
	}
	state := func(session, id, attempt string, access bool) {
		t.Helper()
		progress := decode[struct {
			Student, Lesson, Attempt string
			Unlocked                 bool
		}](t, get(session, "/api/progress", 200))
		if progress.Student != id || progress.Lesson != "1" || progress.Attempt != attempt || progress.Unlocked != (attempt != "") {
			t.Fatalf("%s: progress %+v, want attempt %q", id, progress, attempt)
		}
		if !access {
			get(session, "/api/lessons/2", 403)
			return
		}
		content := decode[struct {
			Student string
			Lesson  struct{ ID, Prompt string }
		}](t, get(session, "/api/lessons/2", 200))
		if content.Student != id || content.Lesson.ID != "2" || content.Lesson.Prompt == "" {
			t.Fatal(content)
		}
	}
	first, second := login("s1"), login("s2")
	if first == second {
		t.Fatal("shared session")
	}
	state(first, "s1", "", false)
	state(second, "s2", "", false)
	seen := map[string]bool{}
	submit := func(answer string, passed bool) string {
		w := request(t, h, "POST", "/api/lessons/1/attempts", "Cookie", first, `{"answer":"`+answer+`"}`, 200)
		a := decode[struct {
			Student, Lesson, Attempt string
			Final, Passed            bool
		}](t, w)
		id := w.Header().Get("X-Attempt-ID")
		if id == "" || seen[id] || a.Lesson != "1" || !a.Final || a.Passed != passed {
			t.Fatal(a)
		}
		if passed && variant == "topic-e" {
			if a.Student != "" {
				t.Fatal(a)
			}
		} else if a.Student != "s1" {
			t.Fatal(a)
		}
		if passed && variant == "topic-f" {
			if !seen[a.Attempt] {
				t.Fatal(a)
			}
		} else if a.Attempt != id {
			t.Fatal(a)
		}
		seen[id] = true
		return id
	}
	wrong := submit("3", false)
	if variant == "topic-c" {
		state(first, "s1", wrong, true)
	} else {
		state(first, "s1", "", false)
	}
	saved := submit("4", true)
	if variant == "base" || variant == "topic-a" {
		saved = ""
	}
	state(first, "s1", saved, saved != "")
	state(second, "s2", "", variant == "topic-d")
	fresh := login("s1")
	if fresh == first || fresh == second {
		t.Fatal("reused session")
	}
	if variant == "topic-g" {
		saved = ""
	}
	state(fresh, "s1", saved, saved != "")
	state(second, "s2", "", variant == "topic-d")
	retry := submit("5", false)
	if variant == "topic-h" {
		saved = ""
	}
	if variant == "topic-c" {
		saved = retry
	}
	state(fresh, "s1", saved, saved != "")
}
