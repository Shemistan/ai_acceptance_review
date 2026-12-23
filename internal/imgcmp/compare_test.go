package imgcmp

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func frame(t *testing.T, width int, pixel color.Color) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, width, 2))
	img.Set(1, 1, pixel)
	return encode(t, img)
}

func encode(t *testing.T, img image.Image) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestT70_Pixelmatch(t *testing.T) {
	base := frame(t, 2, color.White)
	defect := frame(t, 2, color.Black)
	ratio, small := 0.25, 0.249
	for _, tc := range []struct {
		name    string
		actual  []byte
		options Options
		status  string
		count   int
	}{
		{"identical", base, Options{}, Match, 0},
		{"minor", frame(t, 2, color.Gray{Y: 254}), Options{Threshold: 0.1}, Match, 0},
		{"transparent", frame(t, 2, color.Transparent), Options{}, Match, 0},
		{"different", defect, Options{Threshold: 0.1}, Mismatch, 1},
		{"pixel-boundary", defect, Options{MaxDiffPixels: 1}, Match, 1},
		{"ratio-boundary", defect, Options{MaxDiffRatio: &ratio}, Match, 1},
		{"ratio-exceeded", defect, Options{MaxDiffRatio: &small}, Mismatch, 1},
		{"invalid-threshold", base, Options{Threshold: math.NaN()}, Invalid, 0},
		{"invalid-pixels", base, Options{MaxDiffPixels: -1}, Invalid, 0},
		{"bad-png", []byte("bad"), Options{}, Invalid, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ComparePNG(base, tc.actual, tc.options)
			if got.Status != tc.status || got.DiffPixels != tc.count || got.DiffRatio != float64(tc.count)/4 {
				t.Fatalf("%s: %d %s", got.Status, got.DiffPixels, got.Reason)
			}
			if tc.status == Invalid {
				if len(got.DiffPNG) != 0 {
					t.Fatal("invalid comparison produced a map")
				}
				return
			}
			diff, err := png.Decode(bytes.NewReader(got.DiffPNG))
			if err != nil || diff.Bounds() != image.Rect(0, 0, 2, 2) {
				t.Fatalf("diff PNG: %v", err)
			}
			if tc.count == 1 && color.RGBAModel.Convert(diff.At(1, 1)) != (color.RGBA{255, 0, 0, 255}) {
				t.Fatal("missing red pixel")
			}
		})
	}
}

func TestT70_Antialiasing(t *testing.T) {
	img := image.NewGray(image.Rect(0, 0, 7, 5))
	for y := 0; y < 5; y++ {
		for x := 3; x < 7; x++ {
			img.SetGray(x, y, color.Gray{Y: 255})
		}
	}
	base := encode(t, img)
	img.SetGray(3, 2, color.Gray{Y: 128})
	actual := encode(t, img)
	if ComparePNG(base, actual, Options{}).DiffPixels != 1 || ComparePNG(base, actual, Options{IgnoreAntialiasing: true}).DiffPixels != 0 {
		t.Fatal("edge smoothing not distinguished")
	}
}

func reference(t *testing.T) (string, Reference, []byte) {
	t.Helper()
	data := frame(t, 2, color.Black)
	root := t.TempDir()
	ref := Reference{
		ReferenceID: "panel", Path: "panel.png", Digest: fmt.Sprintf("sha256:%x", sha256.Sum256(data)),
		Rendering: Rendering{Renderer: Renderer{Browser: "Chromium", Version: "1", Platform: "linux", Architecture: "arm64", Fonts: "pinned", ImageDigest: "image", Locale: "ru-RU", Timezone: "UTC", Theme: "light"},
			Viewport: Viewport{390, 844}, DPR: 1, State: "open", Region: "panel", Fixture: "courses", RequirementVersion: "v1"},
		ApprovedBy: "owner", ApprovedAt: time.Unix(1, 0).UTC(), Options: Options{Threshold: 0.1},
	}
	return root, ref, data
}

func TestT23_MissingReference(t *testing.T) {
	root, ref, data := reference(t)
	got, err := CompareReference(t.Context(), root, ref, data, ref.Rendering)
	if !errors.Is(err, ErrUnavailable) || got.Status != "" {
		t.Fatalf("missing reference: %s %v", got.Status, err)
	}
	if _, err := os.Stat(filepath.Join(root, ref.Path)); !os.IsNotExist(err) {
		t.Fatal("reference created")
	}
}

func TestT71_IncompatibleReference(t *testing.T) {
	root, ref, data := reference(t)
	path := filepath.Join(root, ref.Path)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	manifest, err := json.Marshal(ref)
	if err != nil {
		t.Fatal(err)
	}
	var parsed Reference
	if err := json.Unmarshal(manifest, &parsed); err != nil {
		t.Fatal(err)
	}
	check := func(r Reference, actual []byte, env Rendering, want string) {
		t.Helper()
		got, err := CompareReference(t.Context(), root, r, actual, env)
		if err != nil || got.Status != want {
			t.Fatalf("want %s, got %s %s %v", want, got.Status, got.Reason, err)
		}
	}
	check(parsed, data, ref.Rendering, Match)
	check(ref, frame(t, 3, color.Black), ref.Rendering, Invalid)
	for _, change := range []func(*Rendering){
		func(r *Rendering) { r.Renderer.Version = "2" },
		func(r *Rendering) { r.Renderer.Platform = "darwin" },
		func(r *Rendering) { r.Renderer.Fonts = "other" },
		func(r *Rendering) { r.Viewport.Width++ },
		func(r *Rendering) { r.DPR = 2 },
		func(r *Rendering) { r.State = "closed" },
	} {
		env := ref.Rendering
		change(&env)
		check(ref, data, env, Invalid)
	}
	outside := ref
	outside.Path = "../panel.png"
	check(outside, data, ref.Rendering, Invalid)
	other := t.TempDir()
	if err := os.Symlink(path, filepath.Join(other, ref.Path)); err != nil {
		t.Fatal(err)
	}
	if got, err := CompareReference(t.Context(), other, ref, data, ref.Rendering); err == nil || got.Status != "" {
		t.Fatal("symlink escaped package")
	}
	updated := frame(t, 2, color.White)
	if err := os.WriteFile(path, updated, 0600); err != nil {
		t.Fatal(err)
	}
	check(ref, updated, ref.Rendering, Invalid)
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, updated) {
		t.Fatal("reference changed by comparison")
	}
}
