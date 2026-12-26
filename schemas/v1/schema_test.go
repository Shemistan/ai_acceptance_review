package schemas

import (
	"encoding/json"
	"os"
	"testing"
)

func TestContractRecordedResponses(t *testing.T) {
	catalog, err := os.ReadFile("../../roles/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = Validate("role", catalog); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("../../testdata/acceptance/contacts/answers.json")
	if err != nil {
		t.Fatal(err)
	}
	var answers map[string][]json.RawMessage
	if err = Decode(data, &answers); err != nil {
		t.Fatal(err)
	}
	for role, name := range map[string]string{"requirements-extractor": "criteria", "requirements-auditor": "requirements_audit", "planner": "planner_response", "backend-developer": "review_result"} {
		raw := answers[role][0]
		if err = Validate(name, raw); err != nil {
			t.Fatal(err)
		}
		bad := append([]byte(`{"unexpected":true,`), raw[1:]...)
		if Validate(name, bad) == nil {
			t.Fatalf("%s ignored unknown key", role)
		}
	}
	for _, s := range []string{`{"x":{"y":0,"y":1}}`, `{}{}`, `{"x":[{"a":null,"a":"null"}]}`} {
		if Decode([]byte(s), new(any)) == nil {
			t.Fatal(s)
		}
	}
}
