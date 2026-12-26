//go:build browser && sandbox

package checks

import (
	"os"
	"testing"

	"github.com/Shemistan/taskcheck/internal/browser"
)

func TestT70_T71_LiveBrowser(t *testing.T) {
	const repeat = "TASKCHECK_ALLOW_HOST_BROWSER=1 go test -tags 'browser sandbox' -timeout 10m -count=1 -v ./internal/checks -run LiveBrowser"
	if os.Getenv("TASKCHECK_ALLOW_HOST_BROWSER") != "1" {
		t.Skipf("host browser disabled; retry: %s", repeat)
	}
	if _, err := browser.FindChrome(""); err != nil {
		t.Skipf("%v; retry: %s", err, repeat)
	}
	runner := liveRunner(t, repeat)
	for _, tc := range []struct {
		variant  string
		width    int
		geometry string
	}{
		{"topic-a", 390, "violated"}, {"topic-a", 1440, "satisfied"}, {"topic-b", 390, "satisfied"},
	} {
		r := runner
		c := webCatalog(tc.width)
		if tc.width == 1440 {
			c.recipe.Web.Config.Viewport.Height = 900
		}
		c.recipe.Web.HostForTest = true
		p := c.compile(t, &r)
		obs, _ := r.Run(t.Context(), p, snapshot(t, p, tc.variant))
		if len(obs) > 0 && obs[0].ReasonCode == "isolation_unavailable" {
			t.Skipf("cannot open host browser or loopback bridge; retry: %s", repeat)
		}
		results(t, obs, "satisfied", "satisfied", tc.geometry, "not_observed", "satisfied")
		if obs[3].ReasonCode != "missing_reference" || obs[2].Environment.Isolation != "host_browser" || !obs[2].Environment.IsolationDegraded || obs[2].Verified {
			t.Fatal(obs)
		}
	}
}
