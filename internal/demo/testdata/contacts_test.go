package main

import (
	"encoding/csv"
	"flag"
	"html"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHTTP(t *testing.T) {
	const phone = "+12025550146"
	const formatted = "+1 (202) 555-0146"
	const mask = "***"
	h := handler()
	request(t, h, "GET", "/me", "", "", "", 401)
	check := func(role string, enabled bool) {
		get := func(path string, status int) *httptest.ResponseRecorder {
			return request(t, h, "GET", path, "Cookie", "role="+role, "", status)
		}
		me := decode[map[string]any](t, get("/me", 200))
		if me["role"] != role {
			t.Fatal(me)
		}
		if variant == "topic-h" && me["masking"] != enabled {
			t.Fatal(me)
		}
		viewer := role == "viewer"
		cardPhone, apiPhone, csvPhone := phone, phone, phone
		note := "Вечер"
		status := 200
		if viewer {
			if variant != "base" && (variant != "topic-h" || enabled) {
				cardPhone = mask
				apiPhone = mask
			}
			switch variant {
			case "base", "topic-a", "topic-e", "topic-f", "topic-j", "topic-l":
			case "topic-b", "topic-g", "topic-m", "topic-n":
				csvPhone = mask
			case "topic-c":
				csvPhone = formatted
			case "topic-d":
				csvPhone = mask
				note = "Перезвоните на " + formatted + ", пожалуйста."
			case "topic-h":
				if enabled {
					csvPhone = mask
				}
			case "topic-i":
				status = 403
			case "topic-k":
				apiPhone = phone
				csvPhone = mask
			default:
				t.Fatal(variant)
			}
		} else if variant == "topic-m" {
			csvPhone = mask
		}
		if (variant == "topic-i" || variant == "topic-n") && me["export_allowed"] != !viewer {
			t.Fatal(me)
		}
		page := html.UnescapeString(get("/contacts/A", 200).Body.String())
		if !strings.Contains(page, `id="phone">`+cardPhone+"</span>") {
			t.Fatal(page)
		}
		api := decode[map[string]string](t, get("/api/contacts/A", 200))
		if api["id"] != "A" || api["phone"] != apiPhone {
			t.Fatal(api)
		}
		for i := range 2 {
			w := get("/contacts.csv", status)
			if status == 403 {
				if strings.Contains(w.Body.String(), phone) {
					t.Fatal(w.Body)
				}
				return
			}
			if !strings.HasPrefix(w.Header().Get("Content-Type"), "text/csv") {
				t.Fatal(w.Header())
			}
			if viewer && variant == "topic-l" {
				if w.Body.Len() != 0 {
					t.Fatal(w.Body)
				}
				return
			}
			rows, err := csv.NewReader(w.Body).ReadAll()
			if err != nil || len(rows) != 3 || strings.Join(rows[0], ",") != "id,phone,note" {
				t.Fatal(rows, err)
			}
			if viewer && variant == "topic-j" && i == 1 {
				csvPhone = mask
			}
			if rows[1][0] != "A" || rows[1][1] != csvPhone || rows[1][2] != "Утро, будни. Справочная: +1 (202) 555-0148" || rows[2][0] != "B" || rows[2][2] != note {
				t.Fatal(rows)
			}
			if csvPhone == mask && rows[2][1] != mask {
				t.Fatal(rows)
			}
			if csvPhone != mask && rows[2][1] != "+12025550147" {
				t.Fatal(rows)
			}
		}
	}
	check("viewer", false)
	check("authorized", false)
	if variant == "topic-h" {
		if err := flag.Set("mask", "true"); err != nil {
			t.Fatal(err)
		}
		check("viewer", true)
		check("authorized", true)
	}
}
