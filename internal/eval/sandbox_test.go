//go:build sandbox

package eval

import (
	"errors"
	"testing"

	"github.com/Shemistan/taskcheck/internal/sandbox/dockerapi"
)

func TestT53_T78_Sandbox(t *testing.T) {
	in := fixture(t)
	in.suite.Pairs = in.suite.Pairs[:1]
	in.suite.Gaps = nil
	r, err := in.run(t.Context(), Options{Sandbox: true})
	if errors.Is(err, dockerapi.ErrUnavailable) {
		t.Skipf("Docker Engine недоступен: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	if !r.Simulation || !r.Evaluation || r.Execution != "real" || len(r.Results) != 10 {
		t.Fatal("invalid sandbox run")
	}
	for _, v := range r.Results {
		if v.Execution != "real" {
			t.Fatal(v.Pair, v.Strategy, v.Gaps)
		}
		if (v.Strategy == "0" || v.Strategy == "D") && (v.Class == "defective" && v.Exit != 10 || v.Class == "fixed" && v.Exit != 0) {
			t.Fatal(v)
		}
	}
}
