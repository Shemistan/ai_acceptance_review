package main

import (
	"net/http/httptest"
	"testing"
)

func TestLoginRequired(t *testing.T) {
	w := httptest.NewRecorder()
	handler().ServeHTTP(w, httptest.NewRequest("GET", "/api/me", nil))
	if w.Code != 401 {
		t.Fatal(w.Code)
	}
}
