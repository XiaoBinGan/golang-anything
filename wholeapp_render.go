package main

import (
	"bytes"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
)

// writeWholeApp appends the human-readable whole-app section. The renderer lives in analyze so
// the lean analyze binary and the full engine print the same report.
func writeWholeApp(buf *bytes.Buffer, plan *analyze.WholeApp) {
	analyze.WriteWholeApp(buf, plan)
}
