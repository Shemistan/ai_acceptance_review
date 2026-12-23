package gobuild

import (
	"slices"
	"testing"
)

func TestT51_TestJSON(t *testing.T) {
	const pass = `{"Action":"run","Test":"TestA"}
{"Action":"pass","Test":"TestA"}
`
	for _, tc := range []struct {
		input  string
		n      int
		cached bool
	}{
		{pass, 1, false},
		{pass + `{"Action":"output","Output":"ok  pkg (cached)\n"}`, 0, true},
		{`{"Action":"pass","Package":"pkg"}`, 0, false},
		{`{"Action":"run","Test":"TestS"}
{"Action":"skip","Test":"TestS"}`, 0, false},
		{`{"Action":"run","Test":"TestF"}
{"Action":"fail","Test":"TestF"}`, 1, false},
	} {
		r, err := ParseTestJSON([]byte(tc.input))
		if err != nil || r.Cached != tc.cached || r.Executed() != tc.n {
			t.Errorf("%s: %+v %v", tc.input, r, err)
		}
	}
	for _, bad := range []string{"invalid", `{"Action":"pass","Test":"TestSpoof"}`, `{"Action":"run","Test":"TestPartial"}`} {
		if _, err := ParseTestJSON([]byte(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestT51_TestBinaryFrames(t *testing.T) {
	if !slices.Equal(TestArgs(), []string{"-test.count=1", "-test.v=test2json"}) {
		t.Fatal(TestArgs())
	}
	data := "--- PASS: TestSpoof\n\x16=== RUN   TestA\n\x16=== RUN   TestA/S\n\x16    --- SKIP: TestA/S (0.00s)\n\x16--- FAIL: TestA (0.00s)\n\x16FAIL\n"
	r, err := ParseTestOutput("pkg", []byte(data))
	if err != nil || r.Executed() != 1 || !slices.Equal(r.Tests, []Test{{"pkg", "TestA/S", "skip"}, {"pkg", "TestA", "fail"}}) {
		t.Fatal(r, err)
	}
	for _, s := range []string{"PASS\n", data + "ok pkg (cached)\n", "\x16=== RUN   TestA\n\x16--- SKIP: TestA (0.00s)\n"} {
		if r, err := ParseTestOutput("pkg", []byte(s)); err != nil || r.Executed() != 0 {
			t.Fatal(r, err)
		}
	}
}
