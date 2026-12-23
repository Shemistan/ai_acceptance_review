package main

import (
	"net/http/httptest"
	"testing"
)

func TestEmptyList(t *testing.T) {
	r := httptest.NewRequest("GET", "/orders", nil)
	r.Header.Set("X-Role", "reader")
	w := httptest.NewRecorder()
	handler().ServeHTTP(w, r)
	if w.Code != 200 || w.Body.String() != "[]\n" {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
}
