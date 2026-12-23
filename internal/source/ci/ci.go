// Package ci imports individual test outcomes from attested build artifacts.
// It does not grant a merge or accept a provider's aggregate verdict.
package ci

import (
	"context"
	"errors"
	"fmt"
	"regexp"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/source"
)

// Binding is selected before import. TestedRevision may explicitly name a
// trial merge. HeadSHA always names the author's commit.
type Binding struct {
	SourceID       string `json:"source_id"`
	BuildID        string `json:"build_id"`
	SnapshotID     string `json:"snapshot_id"`
	SubjectID      string `json:"subject_id"`
	BaseSHA        string `json:"base_sha"`
	HeadSHA        string `json:"head_sha"`
	TestedRevision string `json:"tested_revision"`
	SettingsDigest string `json:"settings_digest"`
}

type Test struct {
	Package     string `json:"package"` // classname in JUnit
	Name        string `json:"name"`
	AssertionID string `json:"assertion_id"`
}

type Build struct {
	Binding
	Format string `json:"format"`
	Digest string `json:"digest"`
	// Only approved comparisons with confirmed preconditions may be
	// attested here. A test name in the artifact alone is insufficient.
	Tests []Test `json:"tests"`
}

// Registry supplies authenticated metadata independently of the file. A
// workspace path, a sidecar from the same branch or XML attributes cannot
// provide provenance. Lookups are local, against already approved records.
type Registry interface {
	Lookup(context.Context, string, string) (Build, error)
}

type Artifact struct {
	SourceID string
	BuildID  string
	Data     []byte
}

type Report struct {
	Expected Binding `json:"expected"`
	Actual   Binding `json:"actual"`
	Test     Test    `json:"test"`
	Digest   string  `json:"digest"`
	Result   string  `json:"result"`
	Reason   string  `json:"reason_code,omitempty"`
}

var oid = regexp.MustCompile("^[0-9a-f]{40}([0-9a-f]{24})?$")

func (b Binding) valid() bool {
	return b.SourceID != "" && b.BuildID != "" && b.SnapshotID != "" && b.SubjectID != "" &&
		b.SettingsDigest != "" && oid.MatchString(b.BaseSHA) && oid.MatchString(b.HeadSHA) &&
		oid.MatchString(b.TestedRevision) && len(b.BaseSHA) == len(b.HeadSHA) && len(b.BaseSHA) == len(b.TestedRevision)
}

// Import returns the actual revisions even on a binding error. Only an exact
// match is parsed. A missing or skipped test supplies no evidence.
func Import(ctx context.Context, registry Registry, want Binding, test Test, file Artifact) (Report, error) {
	r := Report{Expected: want, Test: test, Result: "invalid", Reason: "policy_denied"}
	if err := ctx.Err(); err != nil {
		return r, err
	}
	if !want.valid() || test.Package == "" || test.Name == "" || test.AssertionID == "" ||
		file.SourceID != want.SourceID || file.BuildID != want.BuildID {
		return r, errors.New("ci: invalid selection or untrusted source/build")
	}
	if registry == nil {
		return r, errors.New("ci: no trusted registry")
	}
	build, err := registry.Lookup(ctx, want.SourceID, want.BuildID)
	if ctx.Err() != nil {
		return r, ctx.Err()
	}
	if err != nil {
		r.Result, r.Reason = "not_observed", "environment_error"
		return r, fmt.Errorf("ci:%s: build unavailable", want.BuildID)
	}
	r.Actual = build.Binding
	if build.Binding != want {
		return r, fmt.Errorf("ci:%s: build binding mismatch", want.BuildID)
	}
	if len(file.Data) == 0 || len(file.Data) > config.MaxBytes || source.Hash(string(file.Data)) != build.Digest {
		return r, errors.New("ci: missing, oversized or substituted artifact")
	}
	r.Digest = build.Digest
	matches := 0
	for _, t := range build.Tests {
		if t == test {
			matches++
		}
	}
	if matches != 1 {
		return r, errors.New("ci: invalid test to assertion binding")
	}
	var result string
	switch build.Format {
	case "go-test-json":
		result, err = goTest(file.Data, test)
	case "junit":
		result, err = junit(file.Data, test)
	default:
		r.Reason = "unsupported"
		return r, errors.New("ci: unsupported artifact format")
	}
	if err != nil {
		r.Reason = "contract_drift"
		return r, err
	}
	r.Result, r.Reason = result, ""
	switch result {
	case "not_observed":
		r.Reason = "missing_operation"
	case "violated":
		r.Reason = "product_mismatch"
	}
	return r, nil
}
