// This file ports the gain aggregation half of upstream
// src/obligations/evidence/lens.rs: a probe line the registry explains is added in memory as a
// case, and every still-uncovered obligation that case would bind is recorded under the probe's
// name. Only lines that move at least one obligation appear in the result.
//
// The full Lens, environment evidence and source loading remain outside this bounded port. The
// generic aggregation takes the bound case references from its caller; evidenceHTTPRouteGains
// supplies them from the existing HTTP route index for the route family, and evidenceCLIGains
// from the CLI index for the command and flag families, with already-read cases and probes.

package obligations

import (
	"sort"
	"strings"
)

// evidenceRequestTargetPath is the request target without its query or fragment, as upstream
// splits a probe target before inserting it as a recorded request path.
func evidenceRequestTargetPath(target string) string {
	if cut := strings.IndexAny(target, "?#"); cut >= 0 {
		return target[:cut]
	}
	return target
}

// evidenceGains is the aggregation loop of upstream lens::Lens::gains. casesFor returns the
// case references that the registry's CLI/HTTP rules bind to an obligation; the references are
// prefixed "cli:" or "http:". The exports and error paths are not bound by CLI/HTTP cases and
// are skipped, as upstream's verdict does. A probe name is matched by its prefixed reference,
// while the result is keyed by the bare name.
func evidenceGains(ledger Ledger, uncovered map[string]bool, clis []FallbackCLIProbe, https []FallbackHTTPProbe, casesFor func(Obligation) []string) map[string][]string {
	names := make(map[string]bool, len(clis)+len(https))
	for _, probe := range clis {
		names["cli:"+probe.Name] = true
	}
	for _, probe := range https {
		names["http:"+probe.Name] = true
	}
	out := make(map[string][]string)
	if len(names) == 0 || casesFor == nil {
		return out
	}
	for _, o := range ledger.Obligations {
		if !uncovered[o.ID] || o.Family == FamilyExport || o.Family == FamilyErrorPath {
			continue
		}
		bound := append([]string(nil), casesFor(o)...)
		sort.Strings(bound)
		for i, reference := range bound {
			if i > 0 && reference == bound[i-1] {
				continue
			}
			if !names[reference] {
				continue
			}
			name := reference
			if cut := strings.IndexByte(name, ':'); cut >= 0 {
				name = name[cut+1:]
			}
			out[name] = append(out[name], o.ID)
		}
	}
	return out
}

// evidenceHTTPRouteGains adds the HTTP probes as successful requests to the already-read HTTP
// cases and returns the route obligations each probe would newly bind. A probe target is
// recorded with its query and fragment removed, exactly as upstream builds its in-memory
// request; the route rule then uses the same method, status, ambiguity and unread-site checks
// as it does for a real case.
func evidenceHTTPRouteGains(ledger Ledger, recorded []evidenceHTTPCase, uncovered map[string]bool, probes []FallbackHTTPProbe) map[string][]string {
	requests := make([]evidenceHTTPCase, 0, len(recorded)+len(probes))
	requests = append(requests, recorded...)
	for _, probe := range probes {
		requests = append(requests, evidenceHTTPCase{
			Name:   probe.Name,
			Method: probe.Method,
			Path:   evidenceRequestTargetPath(probe.Target),
			Status: 200,
		})
	}
	index := newEvidenceRouteIndex(ledger, requests)
	return evidenceGains(ledger, uncovered, nil, probes, func(o Obligation) []string {
		if o.Family != FamilyRoute {
			return nil
		}
		return index.links[o.ID]
	})
}

// evidenceCLIGains adds the CLI probes as successful recorded cases to the already-read CLI
// cases and returns the command and flag obligations each probe would newly bind. Environment
// obligations are not considered: a probe carries only arguments, never environment additions,
// so it cannot newly set a variable. The probes go through the same admission and verdict rules
// as recorded cases.
func evidenceCLIGains(ledger Ledger, recorded []evidenceRecordedCase, uncovered map[string]bool, probes []FallbackCLIProbe) map[string][]string {
	cases := make([]evidenceRecordedCase, 0, len(recorded)+len(probes))
	cases = append(cases, recorded...)
	for _, probe := range probes {
		cases = append(cases, evidenceRecordedCase{
			Name:   probe.Name,
			Args:   probe.Args,
			Status: evidenceRecordedStatus{kind: evidenceStatusCode, code: 0},
		})
	}
	index := newEvidenceCLIIndex(ledger, cases)
	return evidenceGains(ledger, uncovered, probes, nil, func(o Obligation) []string {
		switch o.Family {
		case FamilyCommand:
			return index.command(o).Cases
		case FamilyFlag:
			return index.flag(o).Cases
		default:
			return nil
		}
	})
}
