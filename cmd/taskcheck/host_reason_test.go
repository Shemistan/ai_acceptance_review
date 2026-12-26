package main

import (
	"errors"
	"fmt"
	"testing"

	"github.com/Shemistan/taskcheck/internal/providers"
	"github.com/Shemistan/taskcheck/internal/snapshot"
)

func TestT44_HostReason(t *testing.T) {
	for err, want := range map[error]string{
		snapshot.ErrBase: "base_required",
		fmt.Errorf("unavailable: CLI or login: %w", providers.ErrAuth): "auth_required",
		providers.ErrUnsupported:             "provider_unavailable",
		errors.New("policy_denied: profile"): "policy_denied",
		errors.New("approval denied"):        "approval_required",
		errors.New("/secret/path not found"): "error",
	} {
		if got := hostReason(err); got != want {
			t.Errorf("%v: %s, want %s", err, got, want)
		}
	}
}
