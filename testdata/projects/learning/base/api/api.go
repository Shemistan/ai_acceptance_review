package api

import (
	"encoding/json"
	"example.com/learning/shared"
	"net/http"
	"strconv"
	"sync"
)

func Register(mux *http.ServeMux) {
	var mu sync.Mutex
	sessions := map[string]string{}
	progress := map[string]string{"s1": "", "s2": ""}
	serial := 0
	mux.HandleFunc("POST /login", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Student string `json:"student"`
		}
		if json.NewDecoder(r.Body).Decode(&input) != nil || (input.Student != "s1" && input.Student != "s2") {
			http.Error(w, "unknown student", 400)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		key := "session-" + strconv.Itoa(len(sessions)+1)
		sessions[key] = input.Student
		http.SetCookie(w, &http.Cookie{Name: "sid", Value: key, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
		w.WriteHeader(204)
	})
	private := func(route string, fn func(http.ResponseWriter, *http.Request, string)) {
		mux.HandleFunc(route, func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			defer mu.Unlock()
			c, err := r.Cookie("sid")
			if err != nil || sessions[c.Value] == "" {
				http.Error(w, "login required", 401)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Type", "application/json")
			fn(w, r, sessions[c.Value])
		})
	}
	private("GET /api/me", func(w http.ResponseWriter, r *http.Request, id string) {
		json.NewEncoder(w).Encode(map[string]any{"student": id, "lesson": shared.Practice})
	})
	private("POST /api/lessons/1/attempts", func(w http.ResponseWriter, r *http.Request, id string) {
		var input struct {
			Answer string `json:"answer"`
		}
		if json.NewDecoder(r.Body).Decode(&input) != nil || input.Answer == "" {
			http.Error(w, "answer required", 400)
			return
		}
		serial++
		attempt := shared.Attempt{Student: id, Lesson: shared.Practice.ID, ID: "try-" + strconv.Itoa(serial), Passed: input.Answer == "4", Final: true}
		w.Header().Set("X-Attempt-ID", attempt.ID)
		json.NewEncoder(w).Encode(attempt)
	})
	private("GET /api/progress", func(w http.ResponseWriter, r *http.Request, id string) {
		json.NewEncoder(w).Encode(map[string]any{"student": id, "lesson": shared.Practice.ID, "attempt": progress[id], "unlocked": progress[id] != ""})
	})
	private("GET /api/lessons/2", func(w http.ResponseWriter, r *http.Request, id string) {
		if progress[id] == "" {
			http.Error(w, "locked", 403)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"student": id, "lesson": shared.Next})
	})
}
