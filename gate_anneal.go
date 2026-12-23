package main

import (
	"fmt"
	"strings"
)

// gateAnnealReview is the gate line for a required Anneal result. The Go gate does not run
// Anneal, so a "require" setting cannot be satisfied here and must fail rather than be ignored.
type gateAnnealReview struct {
	Passed bool
	Detail string
	Fix    string
}

func (r *gateAnnealReview) failureLine() string {
	if r == nil {
		return ""
	}
	line := r.Detail
	if r.Fix != "" {
		line += "; " + r.Fix
	}
	return strings.TrimSpace(line)
}

// checkGateAnneal is the settings-only slice of upstream anneal::check. Upstream runs Anneal on
// Rust unsafe code in report mode as a warning and in require mode as a gate check; Go ports have
// neither an unsafe scan nor an Anneal runner. This check therefore keeps the observable modes:
// "off" and an omitted setting say nothing, "report" records a warning note, and "require" fails
// with the reason the proof was not checked. loadGateSettings has already rejected other modes.
func checkGateAnneal(crateDir string) (note string, review *gateAnnealReview) {
	settings, err := loadGateSettings(crateDir)
	if err != nil {
		return "", &gateAnnealReview{
			Detail: err.Error(),
			Fix:    fmt.Sprintf("fix %s in the crate folder", gateSettingsFile),
		}
	}
	if settings == nil {
		return "", nil
	}
	switch settings.Anneal {
	case "", "off":
		return "", nil
	case "report":
		return fmt.Sprintf(
			"%s sets `anneal` to `report`, but golang-anything gate does not run Anneal, so no Anneal result was checked",
			gateSettingsFile,
		), nil
	case "require":
		return "", &gateAnnealReview{
			Detail: fmt.Sprintf(
				"%s requires Anneal, and golang-anything gate does not run Anneal",
				gateSettingsFile,
			),
			Fix: fmt.Sprintf(
				"run Anneal outside golang-anything gate, or remove `\"anneal\": \"require\"` from %s",
				gateSettingsFile,
			),
		}
	default:
		// loadGateSettings rejects this too; keep direct callers total if the validation changes.
		return "", &gateAnnealReview{
			Detail: fmt.Sprintf("%s: anneal must be off, report or require, not %q",
				gateSettingsFile, settings.Anneal),
			Fix: fmt.Sprintf("fix %s in the crate folder", gateSettingsFile),
		}
	}
}
