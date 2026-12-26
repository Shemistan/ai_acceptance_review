package codex

import (
	"testing"

	"github.com/Shemistan/taskcheck/internal/runner"
)

func TestLoginStatus(t *testing.T) {
	warning := "WARNING: proceeding, even though we could not create PATH aliases: Operation not permitted (os error 1)\n"
	for _, tc := range []struct {
		stdout, stderr string
		in, out        bool
	}{
		{"Logged in using ChatGPT\n", "", true, false},
		{"Logged in using ChatGPT\n", warning, true, false},
		{"", warning + "Not logged in\n", false, true},
		{"Logged in using an API key - sk-***\n", "", false, false},
		{"Logged in using ChatGPT\nLogged in using an API key\n", "", false, false},
		{"", "Error: Operation not permitted\n", false, false},
	} {
		out := runner.Output{Stdout: []byte(tc.stdout), Stderr: []byte(tc.stderr)}
		if (Adapter{}).LoggedIn(out) != tc.in || (Adapter{}).LoggedOut(out) != tc.out {
			t.Errorf("%q %q", tc.stdout, tc.stderr)
		}
	}
}
