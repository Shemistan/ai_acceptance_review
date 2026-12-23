package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCatalog(t *testing.T) {
	w := httptest.NewRecorder()
	handler().ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Каталог курсов") {
		t.Fatal(w.Body)
	}
}
