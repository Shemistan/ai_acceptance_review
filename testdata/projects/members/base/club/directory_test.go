package club

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProfile(t *testing.T) {
	r := httptest.NewRequest("GET", "/club/M7", nil)
	r.Header.Set("X-Group", "guest")
	w := httptest.NewRecorder()
	Directory().ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "M7") {
		t.Fatal(w.Body)
	}
}
