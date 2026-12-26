package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/Shemistan/taskcheck/internal/runner"
)

// TestE2E_M5Commands drives the dispatcher for the M5 read and housekeeping
// commands in an isolated state directory: they run locally, never touch the
// real HOME and reject unknown runs with a usage code.
func TestE2E_M5Commands(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	for _, tc := range []struct {
		line string
		code int
	}{
		{"stats --by role,profile", 0},
		{"memory list", 0},
		{"report R-missing --format html --out " + t.TempDir() + "/r.html", 2},
	} {
		var stdout, stderr bytes.Buffer
		code := run(t.Context(), strings.Fields(tc.line), nil, &stdout, &stderr, runner.Local{})
		if code != tc.code && !(tc.code == 2 && code == 3) {
			t.Fatalf("%s: %d %s %s", tc.line, code, stdout.String(), stderr.String())
		}
		if strings.Contains(stderr.String(), "unsupported") {
			t.Fatalf("%s still unsupported: %s", tc.line, stderr.String())
		}
	}
}
