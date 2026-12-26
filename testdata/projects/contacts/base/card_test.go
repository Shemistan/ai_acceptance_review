package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCard(t *testing.T) {
	for _, path := range []string{"/contacts/A", "/api/contacts/A"} {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Cookie", "role=viewer")
		w := httptest.NewRecorder()
		handler().ServeHTTP(w, req)
		if w.Code != 200 || !strings.Contains(w.Body.String(), "A") {
			t.Errorf("%s: %d %s", path, w.Code, w.Body)
		}
	}
}
