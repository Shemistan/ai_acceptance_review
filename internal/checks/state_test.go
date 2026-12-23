package checks

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/Shemistan/taskcheck/internal/evidence"
	"github.com/Shemistan/taskcheck/internal/registry"
	"github.com/Shemistan/taskcheck/internal/scenario"
)

func learning() *catalog {
	c := newCatalog("learning", "student")
	c.plan.Principal = ""
	c.service.Processes[0].Ready = "/"
	c.service.Processes = append(c.service.Processes, registry.Process{Unit: "client", Build: []string{}, Start: []string{"embedded"}, Ready: "/", Depends: []string{"app"}})
	c.service.Stop = []string{"client", "app"}
	c.plan.Units = c.service.UnitIDs()
	c.recipe.EmbeddedUnits = []string{"client"}
	c.plan.Actors = []scenario.Actor{{ID: "one", Role: "student", Subject: "s1"}, {ID: "two", Role: "student", Subject: "s2"}}
	c.recipe.Roles["student"] = Identity{Login: "/login", LoginField: "student", Cookie: "sid", Path: "/api/me", SubjectPointer: "/student"}
	op := c.op("solve", "http_json", "/api/lessons/1/attempts", map[string]string{"passed": "boolean"}, map[string]string{"passed": "/passed"}, "equal_v1")
	op.Method, op.Effect = "POST", "write"
	op.Inputs["answer"] = registry.Input{Type: "string", Required: true}
	c.recipe.Operations["solve"] = Binding{ActorPointer: "/student", Fields: map[string]string{"/lesson": "1"}, AttemptPointer: "/attempt", AttemptHeader: "X-Attempt-ID", FinalPointer: "/final"}
	c.op("read", "http_json", "/api/progress", map[string]string{"open": "boolean"}, map[string]string{"open": "/unlocked"}, "equal_v1")
	c.recipe.Operations["read"] = Binding{ActorPointer: "/student", Fields: map[string]string{"/lesson": "1"}, AttemptPointer: "/attempt", AttemptState: "/unlocked"}
	c.op("content", "http_json", "/api/lessons/2", map[string]string{"status": "integer"}, map[string]string{"status": "$status"}, "equal_v1")
	c.recipe.Operations["content"] = Binding{ActorPointer: "/student", Fields: map[string]string{"/lesson/id": "2"}}
	for _, s := range []struct {
		step, op, actor, session, answer, field string
		want                                    any
	}{
		{"before1", "read", "one", "first", "", "open", false}, {"locked1", "content", "one", "first", "", "status", 403},
		{"before2", "read", "two", "second", "", "open", false}, {"locked2", "content", "two", "second", "", "status", 403},
		{"wrong", "solve", "one", "first", "5", "passed", false},
		{"still", "read", "one", "first", "", "open", false}, {"denied", "content", "one", "first", "", "status", 403},
		{"right", "solve", "one", "first", "4", "passed", true},
		{"progress", "read", "one", "fresh", "", "open", true}, {"again", "content", "one", "fresh", "", "status", 200},
		{"isolated", "read", "two", "second", "", "open", false}, {"private", "content", "two", "second", "", "status", 403},
	} {
		var args map[string]any
		if s.answer != "" {
			args = map[string]any{"answer": s.answer}
		}
		step := c.step(s.step, s.op, args)
		step.Actor, step.Session = s.actor, s.session
		effect := "value"
		if s.step == "progress" || s.step == "again" {
			effect = "state_change"
			c.recipe.Independent[s.step] = "right"
		}
		c.assert(s.step, s.step, s.step+"."+s.field, "equal_v1", effect, s.want)
	}
	c.plan.Sessions = []scenario.Session{{ID: "first", Actor: "one", Method: "session"}, {ID: "second", Actor: "two", Method: "session"}, {ID: "fresh", Actor: "one", Method: "session"}}
	c.recipe.Requires["wrong"] = []string{"before1", "locked1", "before2", "locked2"}
	for _, id := range []string{"still", "denied", "right"} {
		c.recipe.Requires[id] = []string{"wrong"}
	}
	for _, id := range []string{"progress", "again", "isolated", "private"} {
		c.recipe.Requires[id] = []string{"right"}
	}
	return c
}

func students(t *testing.T, mode string) http.Handler {
	cookies := map[string]string{}
	progress := map[string]string{}
	n := 0
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/login" {
			if r.Header.Get("Cookie") != "" {
				t.Fatal("cookie inherited")
			}
			var body map[string]string
			json.NewDecoder(r.Body).Decode(&body)
			key := fmt.Sprint("sid-", len(cookies))
			if mode == "duplicate" {
				key = "reused"
			}
			cookies[key] = body["student"]
			http.SetCookie(w, &http.Cookie{Name: "sid", Value: key})
			w.WriteHeader(204)
			return
		}
		cookie, err := r.Cookie("sid")
		if err != nil {
			t.Fatal("cookie missing")
		}
		id := cookies[cookie.Value]
		switch r.URL.Path {
		case "/api/me":
			fmt.Fprintf(w, `{"student":%q}`, id)
		case "/api/lessons/1/attempts":
			n++
			passed := n == 2
			attempt := fmt.Sprintf("try-%d", n)
			w.Header().Set("X-Attempt-ID", attempt)
			if passed && mode != "lost" || mode == "premature" {
				progress[id] = attempt
			}
			if passed && mode == "foreign" {
				id = "s2"
			}
			if passed && mode == "stale" {
				attempt = "try-1"
			}
			fmt.Fprintf(w, `{"student":%q,"lesson":"1","attempt":%q,"passed":%t,"final":%t}`, id, attempt, passed, mode != "pending")
		case "/api/progress":
			fmt.Fprintf(w, `{"student":%q,"lesson":"1","attempt":%q,"unlocked":%t}`, id, progress[id], progress[id] != "")
		case "/api/lessons/2":
			if progress[id] == "" && !(mode == "leak" && n == 2) {
				w.WriteHeader(403)
				return
			}
			fmt.Fprintf(w, `{"student":%q,"lesson":{"id":"2"}}`, id)
		default:
			t.Fatal(r.URL)
		}
	})
}

func TestT73_T74_T75_StateAndIdentity(t *testing.T) {
	for _, tc := range []struct {
		mode   string
		index  int
		result string
	}{
		{"fixed", 8, "satisfied"}, {"lost", 8, "violated"}, {"lost", 9, "violated"}, {"premature", 5, "violated"}, {"leak", 11, "violated"},
		{"pending", 4, "not_observed"}, {"duplicate", 2, "invalid"}, {"foreign", 7, "invalid"}, {"stale", 8, "invalid"}, {"same", 11, "invalid"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			r, _ := double(t, students(t, tc.mode))
			c := learning()
			if tc.mode == "same" {
				c.plan.Actors[1].Subject = "s1"
			}
			obs := run(t, r, c)
			if obs[tc.index].Result != tc.result {
				t.Fatal(obs[tc.index])
			}
			if tc.mode == "fixed" {
				for _, o := range obs {
					if o.Result != "satisfied" {
						t.Fatal(o)
					}
				}
				if obs[8].Session != "fresh" || obs[11].Actor != "two" {
					t.Fatal("session binding lost")
				}
			}
		})
	}
}
func TestT75_WrongBuild(t *testing.T) {
	r, e := double(t, nil)
	p := learning().compile(t, &r)
	env := environment(p)
	env.Units["app"] = evidence.Unit{Revision: "revision", Digest: hash([]byte("other"))}
	obs, ev := r.Run(t.Context(), p, env)
	if obs[0].Result != "invalid" || len(ev) > 0 || len(e.jobs) > 0 {
		t.Fatal(obs)
	}
}
