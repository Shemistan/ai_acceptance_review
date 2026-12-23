package checks

import (
	"bytes"
	"testing"

	"github.com/Shemistan/taskcheck/internal/checks/probe"
)

func TestT21_TrustedProbeBuild(t *testing.T) {
	p, err := BuildProbe(t.Context(), "arm64")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(p.binary, []byte("\x7fELF")) {
		t.Fatal("missing probe ELF")
	}
	a := probe.Seal(p.channel, []byte("login"), nil)
	b := probe.Seal(p.channel, []byte("login"), nil)
	response := probe.Seal(p.channel, []byte("private"), []byte(a))
	if _, err := probe.Open(p.channel, response, []byte(b)); err == nil {
		t.Fatal("accepted response to another request")
	}
}
