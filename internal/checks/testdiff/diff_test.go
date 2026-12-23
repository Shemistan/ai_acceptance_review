package testdiff

import (
	"slices"
	"testing"
)

func TestT85_GoAndTypeScript(t *testing.T) {
	for _, tc := range []struct{ path, before, after, kind string }{
		{"x_test.go", "func TestA(t *testing.T){if x!=want { t.Fatal(x) }}", "", "removed"},
		{"x_test.go", "func TestA(t *testing.T){check(t)}", "func TestA(t *testing.T){ t.Skip(); check(t) }", "skipped"},
		{"x_test.go", "func TestA(t *testing.T){if x!=want { t.Fatal(x) }}", "func TestA(t *testing.T){if x!=x {t.Fatal(x)}}", "tautology"},
		{"x_test.go", "func TestA(t *testing.T){check(t)}", "func TestB(t *testing.T){ check(t) }", "renamed"},
		{"x_test.go", "func TestA(t *testing.T){check(t)}", "func TestA(t *testing.T){}", "empty"},
		{"x_test.go", "func TestA(t *testing.T){check(t)}", "func TestA(t *testing.T){if false {check(t)}}", "disabled"},
		{"a.js", `test('A',()=>expect(x).toBe(y))`, `// test('A',()=>expect(x).toBe(y))`, "removed"},
		{"a.ts", `it('a',()=>check())`, `it.skip('a',()=>check())`, "skipped"},
		{"a.ts", `it('a',()=>expect(x).toBe(y))`, `it('a',()=>expect(x).toBe(x))`, "tautology"},
		{"a.js", `it("a",()=>check())`, `it("a",()=>{expect(true).toBe(true)})`, "tautology"},
		{"a.ts", `test.each([1,2])('old', (x:number)=>check(x))`, `test.each([1,2])('new',(x:number) => check(x))`, "renamed"},
		{"a.ts", `test.each([1,2])('a', check)`, `test.each([1])('a',check)`, "risk"},
	} {
		t.Run(tc.kind+tc.path, func(t *testing.T) {
			files := func(s string) map[string][]byte {
				if tc.path == "x_test.go" {
					s = "package example\n" + s
				}
				return map[string][]byte{tc.path: []byte(s)}
			}
			changes := Compare(files(tc.before), files(tc.after))
			if !slices.ContainsFunc(changes, func(c Change) bool {
				return c.Kind == tc.kind && c.Before != nil && (c.After != nil || tc.kind == "removed")
			}) {
				t.Fatal(changes)
			}
		})
	}
}
