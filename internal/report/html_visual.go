package report

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html/template"
	"image/png"

	"slices"
	"strings"

	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/evidence"
	"github.com/Shemistan/taskcheck/internal/recheck"
)

// Only the trusted runner's explicitly released synthetic frame and diff
// may leave the evidence directory. Decode and re-encode to remove metadata.
func pngURL(raw []byte) template.URL {
	cfg, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width > 4096 || cfg.Height > 4096 || len(raw) > 8<<20 {
		return ""
	}
	frame, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return ""
	}
	var clean bytes.Buffer
	if png.Encode(&clean, frame) != nil {
		return ""
	}
	return template.URL("data:image/png;base64," + base64.StdEncoding.EncodeToString(clean.Bytes()))
}

type visual struct{ Frame, Diff template.URL }

func visuals(ctx context.Context, root string, r domain.Report) map[string]visual {
	out := map[string]visual{}
	if !validID(r.RunID) {
		return out
	}
	dir, err := recheck.OpenEvidence(root, r.RunID)
	if err != nil {
		return out
	}
	defer dir.Close()
	files := evidence.Files{Root: dir, Prefix: "E-"}
	remaining := 32 << 20
	for _, v := range r.Observations {
		if v.Kind != "visual" || !v.Verified || v.Sample != "candidate" || v.Snapshot != r.Snapshot || len(v.Evidence) != 1 || !slices.Contains(r.Evidence, v.Evidence[0]) || remaining <= 0 {
			continue
		}
		digest := strings.TrimPrefix(v.Evidence[0], "E-")
		if !snapshotID.MatchString(digest) {
			continue
		}
		raw, err := files.Get(ctx, digest+".json")
		var a struct {
			Record evidence.Record `json:"record"`
			Images evidence.Images `json:"images"`
		}
		if err != nil || len(raw) > remaining || fmt.Sprintf("%x", sha256.Sum256(raw)) != digest || json.Unmarshal(raw, &a) != nil {
			continue
		}
		if a.Record.RunID != r.RunID || a.Record.SnapshotID != v.Snapshot || a.Record.Assertion != v.Assertion || a.Record.Scenario != v.Scenario || a.Record.Kind != "visual" || a.Record.Sample != "candidate" || a.Record.Actual.Reference == "" {
			continue
		}
		remaining -= len(raw)
		out[v.Assertion] = visual{pngURL(a.Images.Frame), pngURL(a.Images.Diff)}
	}
	return out
}
