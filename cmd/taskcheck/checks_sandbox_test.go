//go:build sandbox

package main

import (
	"errors"
	"os"
	"testing"

	"github.com/Shemistan/taskcheck/internal/browser"
	"github.com/Shemistan/taskcheck/internal/checks"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/sandbox/dockerapi"
)

func requireOCI(t *testing.T, target string) {
	t.Helper()
	if _, err := dockerapi.New(t.Context(), ""); errors.Is(err, dockerapi.ErrUnavailable) {
		t.Skipf("Docker Engine недоступен (%v). Повторите make %s", err, target)
	} else if err != nil {
		t.Fatal(err)
	}
}
func TestT21_T34_T35_T37_T50_T67_T78_SandboxBackendContacts(t *testing.T) {
	requireOCI(t, "test-backend")
	contactsCases(t, true)
}
func TestT45_SandboxBackendMembers(t *testing.T) {
	requireOCI(t, "test-backend")
	membersCases(t, true)
}
func TestT57_T69_T78_SandboxBackendOrders(t *testing.T) {
	requireOCI(t, "test-backend")
	ordersCases(t, true)
}
func TestT49_SandboxBackendRecheck(t *testing.T) {
	requireOCI(t, "test-backend")
	recheckCases(t, true)
}
func TestT73_T74_T75_SandboxFullstackLearning(t *testing.T) {
	requireOCI(t, "test-fullstack")
	learningCases(t, true)
}
func TestT70_T71_T72_SandboxWeb(t *testing.T) {
	requireOCI(t, "test-web")
	d := setupReview(t, "web", "", true)
	gap := d.review(t, "b", 20)
	if observation(t, gap, "narrow-panel").Verified || gap.Execution == "real" {
		t.Fatal("unavailable browser counted")
	}
	if os.Getenv("TASKCHECK_ALLOW_HOST_BROWSER") != "1" {
		t.Skip("Нет браузера OCI. Для диагностики повторите TASKCHECK_ALLOW_HOST_BROWSER=1 make test-web")
	}
	if _, err := browser.FindChrome(""); err != nil {
		t.Skipf("%v. Повторите TASKCHECK_ALLOW_HOST_BROWSER=1 make test-web", err)
	}
	d.exec.Web = func(w *checks.Web, _ domain.Scenario) { w.HostForTest = true }
	for _, variant := range []string{"a", "b", "c"} {
		r := d.review(t, variant, 20)
		narrow := observation(t, r, "narrow-bounds")
		if narrow.Reason == "isolation_unavailable" {
			t.Skip("Chrome или loopback недоступен. Повторите TASKCHECK_ALLOW_HOST_BROWSER=1 make test-web")
		}
		if narrow.Verified || !narrow.Environment.IsolationDegraded || narrow.Environment.Isolation != "host_browser" || (narrow.Result == "violated") != (variant == "a") || observation(t, r, "wide-bounds").Result != "satisfied" || (observation(t, r, "narrow-filtered").Result == "violated") != (variant == "c") || observation(t, r, "narrow-panel").Reason != "missing_reference" {
			t.Fatal("unexpected degraded browser measurements", r.Observations)
		}
	}
}
