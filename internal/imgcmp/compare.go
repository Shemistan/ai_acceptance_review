// Package imgcmp compares approved PNGs without resampling either frame.
package imgcmp

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
)

const (
	Comparator = "png_pixelmatch_v1"
	Match      = "match"
	Mismatch   = "mismatch"
	Invalid    = "invalid"
)

type Options struct {
	Threshold     float64 `json:"threshold"`
	MaxDiffPixels int     `json:"maxDiffPixels"`
	// A ratio alone replaces the default zero-pixel limit. If a positive
	// pixel limit is also set, both limits must hold.
	MaxDiffRatio       *float64 `json:"maxDiffRatio,omitempty"`
	IgnoreAntialiasing bool     `json:"ignoreAntialiasing,omitempty"`
}

type Result struct {
	Status     string  `json:"status"`
	Reason     string  `json:"reason,omitempty"`
	DiffPixels int     `json:"diff_pixels"`
	DiffRatio  float64 `json:"diff_ratio"`
	DiffPNG    []byte  `json:"-"`
}

func invalid(reason string) Result { return Result{Status: Invalid, Reason: reason} }

func unit(x float64) bool { return x >= 0 && x <= 1 }

const maxBytes = 64 << 20

func decode(data []byte) (*image.RGBA, error) {
	if len(data) > maxBytes {
		return nil, errors.New("PNG exceeds byte limit")
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Height <= 0 || cfg.Width > (16<<20)/cfg.Height {
		return nil, errors.New("invalid or oversized PNG")
	}
	src, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	// Composite alpha onto white before measuring perceptual distance.
	dst := image.NewRGBA(src.Bounds())
	draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src)
	draw.Draw(dst, dst.Bounds(), src, image.Point{}, draw.Over)
	return dst, nil
}

// ComparePNG is the pixel operation. CompareReference also checks provenance
// and rendering conditions and should be used for acceptance observations.
func ComparePNG(reference, actual []byte, opts Options) Result {
	if !unit(opts.Threshold) || opts.MaxDiffPixels < 0 || (opts.MaxDiffRatio != nil && !unit(*opts.MaxDiffRatio)) {
		return invalid("invalid tolerances")
	}
	a, err := decode(reference)
	if err != nil {
		return invalid("reference: " + err.Error())
	}
	b, err := decode(actual)
	if err != nil {
		return invalid("actual: " + err.Error())
	}
	if a.Bounds() != b.Bounds() {
		return invalid("different dimensions")
	}

	diff := image.NewRGBA(a.Bounds())
	limit := 35215 * opts.Threshold * opts.Threshold
	result := Result{Status: Match}
	for y := 0; y < a.Rect.Dy(); y++ {
		for x := 0; x < a.Rect.Dx(); x++ {
			p, q := a.RGBAAt(x, y), b.RGBAAt(x, y)
			gray := uint8(255 - 0.1*(255-luma(p)))
			c := color.RGBA{gray, gray, gray, 255}
			if p != q && delta(p, q) > limit {
				if opts.IgnoreAntialiasing && (antialiased(a, b, x, y) || antialiased(b, a, x, y)) {
					c = color.RGBA{255, 255, 0, 255}
				} else {
					result.DiffPixels++
					c = color.RGBA{255, 0, 0, 255}
				}
			}
			diff.SetRGBA(x, y, c)
		}
	}
	result.DiffRatio = float64(result.DiffPixels) / float64(a.Rect.Dx()*a.Rect.Dy())
	if (opts.MaxDiffRatio == nil || opts.MaxDiffPixels > 0) && result.DiffPixels > opts.MaxDiffPixels ||
		opts.MaxDiffRatio != nil && result.DiffRatio > *opts.MaxDiffRatio {
		result.Status = Mismatch
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, diff); err != nil {
		return invalid(err.Error())
	}
	result.DiffPNG = buf.Bytes()
	return result
}

func luma(p color.RGBA) float64 {
	return 0.29889531*float64(p.R) + 0.58662247*float64(p.G) + 0.11448223*float64(p.B)
}

// Squared YIQ distance used by pixelmatch (maximum approximately 35215).
func delta(p, q color.RGBA) float64 {
	r, g, b := float64(p.R)-float64(q.R), float64(p.G)-float64(q.G), float64(p.B)-float64(q.B)
	y := luma(p) - luma(q)
	i := 0.59597799*r - 0.27417610*g - 0.32180189*b
	v := 0.21147017*r - 0.52261711*g + 0.31114694*b
	return 0.5053*y*y + 0.299*i*i + 0.1957*v*v
}

// A smoothed edge pixel has both brighter and darker neighbors, and
// at least one extreme belongs to a solid region in both images.
func antialiased(a, b *image.RGBA, x, y int) bool {
	area := image.Rect(x-1, y-1, x+2, y+2).Intersect(a.Rect)
	equal := 0
	if area.Dx() < 3 || area.Dy() < 3 {
		equal++
	}
	center := luma(a.RGBAAt(x, y))
	lo, hi := center, center
	var dark, light image.Point
	for j := area.Min.Y; j < area.Max.Y; j++ {
		for i := area.Min.X; i < area.Max.X; i++ {
			if i == x && j == y {
				continue
			}
			value := luma(a.RGBAAt(i, j))
			switch {
			case math.Abs(value-center) < 1e-10:
				equal++
				if equal > 2 {
					return false
				}
			case value < lo:
				lo, dark = value, image.Pt(i, j)
			case value > hi:
				hi, light = value, image.Pt(i, j)
			}
		}
	}
	return lo < center && hi > center && (solid(a, dark) && solid(b, dark) || solid(a, light) && solid(b, light))
}

func solid(img *image.RGBA, p image.Point) bool {
	area := image.Rect(p.X-1, p.Y-1, p.X+2, p.Y+2).Intersect(img.Rect)
	n := 0
	if area.Dx() < 3 || area.Dy() < 3 {
		n++
	}
	for y := area.Min.Y; y < area.Max.Y; y++ {
		for x := area.Min.X; x < area.Max.X; x++ {
			if img.RGBAAt(x, y) == img.RGBAAt(p.X, p.Y) {
				n++
			}
		}
	}
	return n >= 4 // center and at least three siblings
}
