package openapi

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestT81_SnapshotRefs(t *testing.T) {
	files := map[string][]byte{}
	for _, name := range []string{"api.yaml", "types.yaml", "api.json"} {
		data, err := os.ReadFile("../../testdata/discovery/contracts/" + name)
		if err != nil {
			t.Fatal(err)
		}
		files[name] = data
	}
	got, err := Parse("api", "api.yaml", files)
	if err != nil || len(got.Operations) != 2 {
		t.Fatal(got, err)
	}
	a, b := got.Operations[0], got.Operations[1]
	if a.ID != LocalID("api", "GET", "/items/{id}") || b.ID != "add" || a.Parameters[0].Format != "uuid" || !a.Parameters[0].Required || a.Responses[0].Type != "object" || a.Security[0]["reader"][0] != "list" || len(b.Security) != 0 || !b.BodyRequired || b.Body[0].Media != "application/json" {
		t.Fatal(got)
	}
	gaps := strings.Join(got.Gaps, " ")
	if !strings.Contains(gaps, "cyclic") || !strings.Contains(gaps, "external") {
		t.Fatal(gaps)
	}
	files["api.yaml"] = []byte(strings.ReplaceAll(string(files["api.yaml"]), "https://invalid.example\"", "http://127.0.0.1:1234\""))
	again, err := Parse("api", "api.yaml", files)
	if err != nil || !reflect.DeepEqual(got, again) {
		t.Fatal(again, err)
	}
	dup, err := Parse("api", "api.json", files)
	if err != nil || len(dup.Operations) != 3 || dup.Operations[0].Original != "duplicate" || dup.Operations[0].ID == dup.Operations[1].ID || len(dup.Gaps) != 4 {
		t.Fatal(dup, err)
	}
	other, err := Parse("other", "api.json", files)
	if err != nil || dup.Operations[0].ID == other.Operations[0].ID {
		t.Fatal(other, err)
	}
}

func TestT81_InvalidContracts(t *testing.T) {
	for _, data := range []string{"openapi: 2.0\npaths: {}", "openapi: 3.1.0\npaths: {}\npaths: {}", "openapi: 3.0.1\npaths: &x [*x]"} {
		if _, err := Parse("s", "a", map[string][]byte{"a": []byte(data)}); err == nil {
			t.Fatal(data)
		}
	}
}
