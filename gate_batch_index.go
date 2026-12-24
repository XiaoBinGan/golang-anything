package main

import (
	"fmt"

	"github.com/XiaoBinGan/golang-anything/internal/audit"
	"github.com/XiaoBinGan/golang-anything/internal/batchcheck"
)

// runGateBatchIndex checks custom batch indexes when the crate declares a batch
// and defines its <Fn>Index. A crate without a custom index returns no checks,
// so existing gate text, check counts and receipts stay unchanged.
func runGateBatchIndex(crateDir string, tolerance float64, asJSON bool) []audit.GateCheck {
	batches := batchcheck.RunOrReport(crateDir, tolerance)
	if len(batches) == 0 {
		return nil
	}
	if !asJSON {
		for _, batch := range batches {
			fmt.Println(batchcheck.DiffLine(batch))
		}
	}
	check := audit.GateCheck{
		Name:   "batch index",
		Passed: batchcheck.AllOK(batches),
		Detail: batchcheck.GateDetail(batches),
	}
	if !check.Passed {
		check.Fix = "make each custom batch index match the recorded cases, then gate again"
	}
	return []audit.GateCheck{check}
}
