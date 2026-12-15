package record

import (
	"encoding/json"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// recordedCoverage is what `record` measured about the original while recording: how many of the unit's
// non-blank source lines its V8 coverage spans mark as executed. gate prints it, so a green gate says how
// much of the original the cases actually reached.
type recordedCoverage struct {
	Covered  int     `json:"covered"`
	Total    int     `json:"total"`
	Percent  float64 `json:"percent"`
	Measured bool    `json:"measured"`
	Note     string  `json:"note,omitempty"`
}

type v8Range struct {
	StartOffset int64 `json:"startOffset"`
	EndOffset   int64 `json:"endOffset"`
	Count       int64 `json:"count"`
}

// writeNodeCoverage reads the V8 coverage files a node recorder run left in covDir, keeps the ranges of the
// unit file, marks each non-blank source line whose smallest covering range has count > 0, and writes
// coverage.json beside cases.jsonl.
func writeNodeCoverage(covDir, unitPath, crateDir string) {
	src, err := os.ReadFile(unitPath)
	if err != nil {
		return
	}
	unitAbs, _ := filepath.Abs(unitPath)
	unitReal, _ := filepath.EvalSymlinks(unitAbs)
	var spans []v8Range
	files, _ := filepath.Glob(filepath.Join(covDir, "*.json"))
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var doc struct {
			Result []struct {
				URL       string `json:"url"`
				Functions []struct {
					Ranges []v8Range `json:"ranges"`
				} `json:"functions"`
			} `json:"result"`
		}
		if json.Unmarshal(raw, &doc) != nil {
			continue
		}
		for _, r := range doc.Result {
			if !strings.HasPrefix(r.URL, "file://") {
				continue
			}
			parsed, err := url.Parse(r.URL)
			if err != nil {
				continue
			}
			p := parsed.Path
			real := p
			if rp, err := filepath.EvalSymlinks(p); err == nil {
				real = rp
			}
			if p != unitAbs && real != unitReal {
				continue
			}
			for _, fn := range r.Functions {
				spans = append(spans, fn.Ranges...)
			}
		}
	}
	total, covered := 0, 0
	if len(spans) > 0 {
		off := int64(0)
		for _, line := range strings.SplitAfter(string(src), "\n") {
			lineLen := int64(len(line))
			if strings.TrimSpace(line) != "" {
				first := int64(0)
				for _, r := range line {
					if r == ' ' || r == '\t' || r == '\r' || r == '\n' {
						first += int64(len(string(r)))
						continue
					}
					break
				}
				total++
				if lineCoveredAt(spans, off+first) {
					covered++
				}
			}
			off += lineLen
		}
	}
	cov := recordedCoverage{Covered: covered, Total: total, Measured: len(spans) > 0}
	if total > 0 {
		cov.Percent = math.Round(float64(covered)/float64(total)*1000) / 10
	}
	if len(spans) == 0 {
		cov.Note = "no V8 coverage entry for the unit"
	}
	raw, err := json.MarshalIndent(cov, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(crateDir, "coverage.json"), raw, 0o644)
}

// lineCoveredAt answers whether offset off is executed: the smallest range containing it decides, because
// V8 nests block ranges inside the function range and the innermost count is the block's execution count.
func lineCoveredAt(spans []v8Range, off int64) bool {
	bestWidth := int64(1 << 62)
	count := int64(0)
	found := false
	for _, sp := range spans {
		if sp.StartOffset <= off && off < sp.EndOffset {
			w := sp.EndOffset - sp.StartOffset
			if w < bestWidth {
				bestWidth = w
				count = sp.Count
				found = true
			}
		}
	}
	return found && count > 0
}
