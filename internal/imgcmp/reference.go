package imgcmp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Renderer struct {
	Browser      string `json:"browser"`
	Version      string `json:"version"`
	Platform     string `json:"platform"`
	Architecture string `json:"architecture"`
	Fonts        string `json:"fonts"` // fingerprint of the pinned font set
	ImageDigest  string `json:"image_digest"`
	Locale       string `json:"locale"`
	Timezone     string `json:"timezone"`
	Theme        string `json:"theme"`
}

type Viewport struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

type Rendering struct {
	Renderer           Renderer `json:"renderer"`
	Viewport           Viewport `json:"viewport"`
	DPR                float64  `json:"dpr"`
	State              string   `json:"state"`
	Fixture            string   `json:"fixture"`
	Region             string   `json:"region"`
	RequirementVersion string   `json:"requirement_version"`
}

// Reference is one entry in an owner-approved v1 design manifest.
// The caller selects the trusted package root and verifies the approver.
type Reference struct {
	ReferenceID string `json:"reference_id"`
	Path        string `json:"path"`
	Digest      string `json:"digest"`
	Rendering
	ApprovedBy string    `json:"approved_by"`
	ApprovedAt time.Time `json:"approved_at"`
	Options    Options   `json:"tolerances"`
}

var ErrUnavailable = errors.New("reference unavailable")

// CompareReference never writes to the package. An unavailable file yields
// no comparison (not_observed). A stale or incompatible file yields invalid.
func CompareReference(ctx context.Context, root string, ref Reference, actual []byte, rendering Rendering) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if !filepath.IsLocal(ref.Path) || ref.ReferenceID == "" || ref.ApprovedBy == "" || ref.ApprovedAt.IsZero() {
		return invalid("invalid reference metadata"), nil
	}
	r := ref.Renderer
	if r.Browser == "" || r.Version == "" || r.Platform == "" || r.Fonts == "" ||
		ref.Viewport.Width <= 0 || ref.Viewport.Height <= 0 || !(ref.DPR > 0) || math.IsInf(ref.DPR, 0) ||
		r.Architecture == "" || r.ImageDigest == "" || r.Locale == "" || r.Timezone == "" || r.Theme == "" ||
		ref.State == "" || ref.Region == "" || ref.Fixture == "" || ref.RequirementVersion == "" ||
		ref.Rendering != rendering {
		return invalid("incompatible rendering or state"), nil
	}
	data, err := readReference(ctx, root, ref)
	if errors.Is(err, ErrUnavailable) || ctx.Err() != nil {
		return Result{}, err
	}
	if err != nil {
		return invalid(err.Error()), nil
	}
	return ComparePNG(data, actual, ref.Options), nil
}

// readReference validates the pinned file inside the selected package,
// both during admission and immediately before comparison.
func readReference(ctx context.Context, root string, ref Reference) ([]byte, error) {
	if !filepath.IsLocal(ref.Path) {
		return nil, errors.New("invalid reference path")
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer dir.Close()
	info, err := dir.Stat(ref.Path)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	if !info.Mode().IsRegular() || info.Size() > maxBytes {
		return nil, errors.New("invalid reference file")
	}
	file, err := dir.Open(ref.Path)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	if !strings.EqualFold(strings.TrimPrefix(ref.Digest, "sha256:"), hex.EncodeToString(sum[:])) {
		return nil, errors.New("reference SHA-256 mismatch")
	}
	return data, nil
}

// ValidateReference checks a local package without taking a screenshot.
func ValidateReference(ctx context.Context, root string, ref Reference) error {
	data, err := readReference(ctx, root, ref)
	if err != nil {
		return err
	}
	_, err = decode(data)
	return err
}
