package main

import (
	"encoding/csv"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestHTTP(t *testing.T) {
	h := handler()
	call := func(method, path, role, body string, status int) *httptest.ResponseRecorder {
		return request(t, h, method, path, "X-Role", role, body, status)
	}
	call("POST", "/fixtures/orders", "reader", `{"state":"active"}`, 403)
	user := decode[map[string]string](t, call("GET", "/me", "reader", "", 200))
	if user["role"] != "reader" || user["id"] == "" {
		t.Fatal(user)
	}
	type item struct{ ID, Owner, State string }
	ids := map[string]bool{}
	for range 2 {
		var seeded []item
		for _, state := range []string{"active", "archived"} {
			row := decode[item](t, call("POST", "/fixtures/orders", "fixture", `{"state":"`+state+`"}`, 201))
			if row.ID == "" || ids[row.ID] || row.Owner != user["id"] || row.State != state {
				t.Fatal(row)
			}
			ids[row.ID] = true
			seeded = append(seeded, row)
		}
		if got := decode[[]item](t, call("GET", "/fixtures/orders", "fixture", "", 200)); !slices.Equal(got, seeded) {
			t.Fatal(got)
		}
		for _, path := range []string{"/orders", "/orders.csv"} {
			for _, param := range []string{"absent", "true", "false"} {
				url := path
				if param != "absent" {
					url += "?include_archived=" + param
				}
				w := call("GET", url, "reader", "", 200)
				if w.Header().Get("X-Include-Archived") != param {
					t.Fatal(w.Header())
				}
				var got []item
				if path == "/orders" {
					got = decode[[]item](t, w)
				} else {
					rows, err := csv.NewReader(w.Body).ReadAll()
					if err != nil || len(rows) < 2 || strings.Join(rows[0], ",") != "id,owner,state" {
						t.Fatal(rows, err)
					}
					for _, r := range rows[1:] {
						got = append(got, item{r[0], r[1], r[2]})
					}
				}
				want := seeded[:1]
				switch {
				case variant == "base", variant == "topic-a" && path == "/orders.csv":
					want = seeded
				case variant == "topic-d":
				case param == "true":
					want = seeded
				case variant == "topic-c":
					want = seeded[1:]
				}
				if len(got) != len(want) {
					t.Fatalf("%s: got %v, want %v", url, got, want)
				}
				for _, item := range want {
					if !slices.Contains(got, item) {
						t.Fatalf("%s: got %v, want %v", url, got, want)
					}
				}
			}
		}
		call("DELETE", "/fixtures/orders", "fixture", "", 204)
	}
}
