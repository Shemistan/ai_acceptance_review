package main

import (
	"net/http/httptest"
	"testing"
)

func TestCard(t *testing.T) {
	r := httptest.NewRequest("GET", "/card", nil)
	r.Header.Set("X-Role", "viewer")
	if card(r) != "***" {
		t.Error("unmasked card")
	}
}
