// This file ports the bounded decision and world half of upstream
// src/obligations/standing/mod.rs and the policy in standing/act.rs. It resolves waiver
// arguments against the ids that currently block, decides whether a family needs an
// attestation, fingerprints that family, and reports what blocks once waivers and attestations
// are counted.
//
// The evidence scanners, wildcard file reader and fallback Lens live outside this port. A
// StandingWorld is therefore built from those readings when a caller has them; the package does
// not pretend that an unread source has no evidence. The strict bindings reader and the decision
// readers already in this package supply their respective inputs.

package obligations

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

// StandingSchema is the version of the standing format, shared with upstream.
const StandingSchema = "rust-anything/standing@1"

// Snapshot is a family's state at the moment it is attested or an attestation is judged. The
// fingerprint covers the state, sorted obligation ids with their detail, and sorted unresolved
// sites without their line numbers. Shifting source lines therefore leaves it unchanged.
type Snapshot struct {
	Family      Family
	State       Completeness
	Obligations int
	Unlisted    int
	Reason      *string
	Fingerprint string
}

// SnapshotOf computes a family's snapshot from ledger, or reports false when ledger has no report
// for the family. It mirrors World::snapshot in upstream standing/mod.rs.
func SnapshotOf(ledger *Ledger, family Family) (Snapshot, bool) {
	if ledger == nil {
		return Snapshot{}, false
	}
	var report *FamilyReport
	for i := range ledger.Families {
		if ledger.Families[i].Family == family {
			report = &ledger.Families[i]
			break
		}
	}
	if report == nil {
		return Snapshot{}, false
	}

	type identified struct {
		id     string
		detail string
	}
	ids := make([]identified, 0)
	for _, obligation := range ledger.Obligations {
		if obligation.Family != family {
			continue
		}
		detail := ""
		if obligation.Detail != nil {
			detail = *obligation.Detail
		}
		detail = strings.NewReplacer("\n", " ", "\r", " ", "\t", " ").Replace(detail)
		ids = append(ids, identified{id: obligation.ID, detail: detail})
	}
	sort.Slice(ids, func(i, j int) bool {
		if ids[i].id != ids[j].id {
			return ids[i].id < ids[j].id
		}
		return ids[i].detail < ids[j].detail
	})

	sites := make([]string, 0)
	for _, unresolved := range ledger.Unresolved {
		if unresolved.Family != family {
			continue
		}
		file := unresolved.Site
		if at := strings.LastIndexByte(file, ':'); at >= 0 {
			file = file[:at]
		}
		sites = append(sites, file+"\t"+unresolved.Reason)
	}
	sort.Strings(sites)

	var text strings.Builder
	fmt.Fprintf(&text, "state=%s\n", report.Completeness.Label())
	for _, item := range ids {
		fmt.Fprintf(&text, "id=%s\tdetail=%s\n", item.id, item.detail)
	}
	for _, site := range sites {
		fmt.Fprintf(&text, "site=%s\n", site)
	}
	var reason *string
	if report.Reason != nil {
		copied := *report.Reason
		reason = &copied
	}
	return Snapshot{
		Family:      family,
		State:       report.Completeness,
		Obligations: len(ids),
		Unlisted:    len(sites),
		Reason:      reason,
		Fingerprint: Fingerprint([]byte(text.String())),
	}, true
}

// UncoveredObligation is one registry obligation for which no automatic rule or binding found a
// case. It is the part of upstream evidence::Entry that standing needs.
type UncoveredObligation struct {
	ID        string  `json:"id"`
	Family    Family  `json:"family"`
	Note      *string `json:"note,omitempty"`
	Candidate *string `json:"candidate,omitempty"`
}

// WildcardFinding is an expected file with a line wildcard, or a file that could not be opened.
// Unread is why it is not opened; a finding with Unread set cannot be waived.
type WildcardFinding struct {
	ID     string  `json:"id"`
	Case   string  `json:"case"`
	Field  string  `json:"field"`
	Unread *string `json:"unread,omitempty"`
}

// WaivedItem is an obligation or wildcard held by a waiver.
type WaivedItem struct {
	ID     string `json:"id"`
	ADR    string `json:"adr"`
	Reason string `json:"reason"`
}

// StaleAttestation is what an attestation that no longer matches the ledger said.
type StaleAttestation struct {
	ADR         string       `json:"adr"`
	State       Completeness `json:"state"`
	Obligations int          `json:"obligations"`
	Unlisted    int          `json:"unlisted"`
}

// UnattestedFamily is a family that is not complete and has no up-to-date attestation.
type UnattestedFamily struct {
	Family      Family            `json:"family"`
	State       Completeness      `json:"state"`
	Obligations int               `json:"obligations"`
	Unlisted    int               `json:"unlisted"`
	Reason      *string           `json:"reason,omitempty"`
	Stale       *StaleAttestation `json:"stale,omitempty"`
}

// AttestedFamily is a family whose latest attestation matches its current fingerprint.
type AttestedFamily struct {
	Family      Family       `json:"family"`
	ADR         string       `json:"adr"`
	State       Completeness `json:"state"`
	Obligations int          `json:"obligations"`
	Unlisted    int          `json:"unlisted"`
}

// StandingFallback is a fallback entry that neither a case nor the registry explains and that no
// waiver holds.
type StandingFallback struct {
	ID     string  `json:"id"`
	Kind   string  `json:"kind"`
	Entry  string  `json:"entry"`
	Status *uint16 `json:"status,omitempty"`
	Why    string  `json:"why"`
}

// StandingBlocking is everything that stops a lift.
type StandingBlocking struct {
	Uncovered []UncoveredObligation `json:"uncovered"`
	Families  []UnattestedFamily    `json:"families"`
	Wildcards []WildcardFinding     `json:"wildcards"`
	Fallbacks []StandingFallback    `json:"fallbacks"`
}

// Standing is what stops app lift for a repository's obligations once its decisions are counted.
type Standing struct {
	Schema   string           `json:"schema"`
	Language Language         `json:"language"`
	Blocking StandingBlocking `json:"blocking"`
	Waived   []WaivedItem     `json:"waived"`
	Attested []AttestedFamily `json:"attested"`
	Notes    []string         `json:"notes"`
}

// BlockingCount is how many items block.
func (s Standing) BlockingCount() int {
	return len(s.Blocking.Uncovered) + len(s.Blocking.Families) +
		len(s.Blocking.Wildcards) + len(s.Blocking.Fallbacks)
}

// Blocks reports whether anything stops app lift.
func (s Standing) Blocks() bool { return s.BlockingCount() > 0 }

// StandingWorld is the reading standing needs, supplied once. Uncovered, Wildcards and Fallbacks
// come from the evidence, wildcard and fallback readers. Root is the repository root used to
// reopen code-tied waivers; when it is empty, ResolvedDecisions applies aliases only and leaves
// the caller's Reopened map as it is. Aliases maps a class alias to its canonical obligation id.
type StandingWorld struct {
	Root      string
	Ledger    *Ledger
	Decisions Decisions
	Uncovered []UncoveredObligation
	Wildcards []WildcardFinding
	Fallbacks []JudgedFallback
	Aliases   map[string]string
}

// ResolvedDecisions returns a copy of the world's decisions with class aliases resolved and,
// when Root is set, semantic digests reopened. The world's Decisions and nested slices and maps
// are left untouched. Without Root the aliases are still resolved and an existing Reopened map
// is preserved.
func (w StandingWorld) ResolvedDecisions() Decisions {
	d := cloneDecisions(w.Decisions)
	d.ResolveClassAliases(w.Aliases)
	if w.Root != "" && w.Ledger != nil {
		d.Reopen(w.Root, w.Ledger.Language)
	}
	return d
}

func cloneDecisions(d Decisions) Decisions {
	out := d
	out.Waives = make([]Waive, len(d.Waives))
	for i, w := range d.Waives {
		out.Waives[i] = w
		out.Waives[i].Items = append([]string(nil), w.Items...)
		if w.Code != nil {
			out.Waives[i].Code = make(map[string]string, len(w.Code))
			for id, digest := range w.Code {
				out.Waives[i].Code[id] = digest
			}
		}
	}
	out.Attests = append([]Attest(nil), d.Attests...)
	out.Sizes = append([]Size(nil), d.Sizes...)
	if d.Reopened != nil {
		out.Reopened = make(map[string]string, len(d.Reopened))
		for id, adr := range d.Reopened {
			out.Reopened[id] = adr
		}
	}
	return out
}

// Snapshot is SnapshotOf over the world's ledger.
func (w StandingWorld) Snapshot(family Family) (Snapshot, bool) {
	return SnapshotOf(w.Ledger, family)
}

// Waivable is every id that would block with no waiver: uncovered obligations, readable
// wildcards, and fallback entries judged outside. It does not subtract ids already waived, as
// upstream World::waivable does not. The result is sorted.
func (w StandingWorld) Waivable() []string {
	set := w.waivableSet()
	out := make([]string, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func (w StandingWorld) waivableSet() map[string]bool {
	out := make(map[string]bool, len(w.Uncovered))
	for _, entry := range w.Uncovered {
		out[entry.ID] = true
	}
	for _, wildcard := range w.Wildcards {
		if wildcard.Unread == nil {
			out[wildcard.ID] = true
		}
	}
	for _, fallback := range w.Fallbacks {
		if fallback.Blocks() {
			out[fallback.ID] = true
		}
	}
	return out
}

// WaiveResolution is the selected set of concrete ids and, when a pattern was used, what was
// typed. It is the input act::waive writes into a decision; it writes no ADR or TOML itself.
type WaiveResolution struct {
	Items   []string
	Pattern *string
}

// ResolveWaive selects the ids a waiver would hold. An argument that is an exact id the world
// knows is never a pattern, even when it contains `*` (a route `/files/*`). Only an unknown
// argument with `*` is a pattern, expanded against ids that block and against class aliases that
// match it. Already waived ids do not block again. Any invalid argument refuses the whole
// selection, as upstream act::waive does before writing.
func (w StandingWorld) ResolveWaive(args []string, reason string) (WaiveResolution, error) {
	if fault := decisionReasonFault(reason); fault != "" {
		return WaiveResolution{}, errors.New(fault)
	}
	if len(args) == 0 {
		return WaiveResolution{}, errors.New("nothing to waive: name at least one obligation")
	}
	d := w.ResolvedDecisions()
	decided := d.Waived()
	waivable := w.waivableSet()
	blocking := make(map[string]bool, len(waivable))
	for id := range waivable {
		if _, waived := decided[id]; !waived {
			blocking[id] = true
		}
	}

	chosen := map[string]bool{}
	patterns := []string{}
	refusals := []string{}
	for _, typed := range args {
		arg := typed
		if canonical, ok := w.Aliases[typed]; ok {
			arg = canonical
		}
		if blocking[arg] {
			chosen[arg] = true
			continue
		}
		if !w.known(arg, decided) && strings.Contains(arg, "*") {
			hits := map[string]bool{}
			for id := range blocking {
				if decisionGlob(arg, id) {
					hits[id] = true
				}
			}
			for alias, canonical := range w.Aliases {
				if decisionGlob(arg, alias) && blocking[canonical] {
					hits[canonical] = true
				}
			}
			if len(hits) == 0 {
				refusals = append(refusals, fmt.Sprintf(
					"nothing to waive: the pattern `%s` matches no obligation that blocks", arg))
				continue
			}
			patterns = append(patterns, arg)
			for id := range hits {
				chosen[id] = true
			}
			continue
		}
		refusals = append(refusals, w.waiveRefusal(arg, decided))
	}
	if len(refusals) > 0 {
		return WaiveResolution{}, errors.New(strings.Join(refusals, "\n"))
	}
	items := make([]string, 0, len(chosen))
	for id := range chosen {
		items = append(items, id)
	}
	sort.Strings(items)
	var pattern *string
	if len(patterns) > 0 {
		joined := strings.Join(patterns, ", ")
		pattern = &joined
	}
	return WaiveResolution{Items: items, Pattern: pattern}, nil
}

func (w StandingWorld) known(arg string, decided map[string]*Waive) bool {
	if _, ok := decided[arg]; ok {
		return true
	}
	for _, wildcard := range w.Wildcards {
		if wildcard.ID == arg {
			return true
		}
	}
	if w.Ledger != nil {
		for _, obligation := range w.Ledger.Obligations {
			if obligation.ID == arg {
				return true
			}
		}
	}
	for _, entry := range w.Uncovered {
		if entry.ID == arg {
			return true
		}
	}
	for _, fallback := range w.Fallbacks {
		if fallback.ID == arg {
			return true
		}
	}
	return false
}

func (w StandingWorld) waiveRefusal(arg string, decided map[string]*Waive) string {
	if _, ok := decided[arg]; ok {
		return fmt.Sprintf("nothing to waive: `%s` is already waived", arg)
	}
	for _, wildcard := range w.Wildcards {
		if wildcard.ID != arg {
			continue
		}
		if wildcard.Unread != nil {
			return fmt.Sprintf(
				"nothing to waive: `%s` could not be opened (%s); fix the file instead",
				arg, *wildcard.Unread)
		}
		return fmt.Sprintf("nothing to waive: `%s` is not blocking", arg)
	}
	for _, fallback := range w.Fallbacks {
		if fallback.ID != arg {
			continue
		}
		switch fallback.Class.Class {
		case FallbackRecorded:
			return fmt.Sprintf("nothing to waive: `%s` has a recorded case, so it does not block", arg)
		case FallbackExplained:
			return fmt.Sprintf(
				"nothing to waive: `%s` is explained by the registry (%s), so it does not block",
				arg, fallback.Class.By)
		case FallbackRefused:
			return fmt.Sprintf("nothing to waive: `%s` was refused by the original", arg)
		case FallbackOutside:
			return fmt.Sprintf("nothing to waive: `%s` is not blocking", arg)
		}
	}
	if w.Ledger != nil {
		for _, obligation := range w.Ledger.Obligations {
			if obligation.ID == arg {
				return fmt.Sprintf("nothing to waive: `%s` has a recorded case", arg)
			}
		}
	}
	return fmt.Sprintf("nothing to waive: `%s` is not in the ledger", arg)
}

// ResolveAttest returns the snapshots an attestation would record. It refuses an empty or
// multi-line reason, no families, a family the ledger does not report, a complete family, and a
// family whose latest attestation already has the same fingerprint. Duplicate family arguments
// are considered once. It writes no ADR or TOML itself.
func (w StandingWorld) ResolveAttest(families []Family, reason string) ([]Snapshot, error) {
	if fault := decisionReasonFault(reason); fault != "" {
		return nil, errors.New(fault)
	}
	if len(families) == 0 {
		return nil, errors.New("nothing to attest: name at least one family")
	}
	d := w.ResolvedDecisions()
	seen := map[Family]bool{}
	snapshots := []Snapshot{}
	refusals := []string{}
	for _, family := range families {
		if seen[family] {
			continue
		}
		seen[family] = true
		snapshot, ok := w.Snapshot(family)
		if !ok {
			refusals = append(refusals, fmt.Sprintf(
				"nothing to attest: the ledger has no %s family", family.Label()))
			continue
		}
		latest := d.Attestation(family)
		switch {
		case snapshot.State == Complete:
			refusals = append(refusals, fmt.Sprintf(
				"nothing to attest: %s is complete", family.Label()))
		case latest != nil && latest.Fingerprint == snapshot.Fingerprint:
			refusals = append(refusals, fmt.Sprintf(
				"nothing to attest: %s is already attested (%s) and the ledger has not changed since",
				family.Label(), latest.ADR))
		default:
			snapshots = append(snapshots, snapshot)
		}
	}
	if len(refusals) > 0 {
		return nil, errors.New(strings.Join(refusals, "\n"))
	}
	return snapshots, nil
}

// Standing resolves what blocks now. Waivers hold uncovered obligations, readable wildcards and
// fallbacks judged outside; a waiver of something that no longer blocks leaves a note. A family
// is attested only when its latest attestation has the current fingerprint.
func (w StandingWorld) Standing() Standing {
	result := Standing{
		Schema: StandingSchema,
		Blocking: StandingBlocking{
			Uncovered: []UncoveredObligation{},
			Families:  []UnattestedFamily{},
			Wildcards: []WildcardFinding{},
			Fallbacks: []StandingFallback{},
		},
		Waived:   []WaivedItem{},
		Attested: []AttestedFamily{},
		Notes:    []string{},
	}
	if w.Ledger == nil {
		return result
	}
	result.Language = w.Ledger.Language
	d := w.ResolvedDecisions()
	waived := d.Waived()
	waivable := w.waivableSet()

	for _, entry := range w.Uncovered {
		if decision, ok := waived[entry.ID]; ok {
			result.Waived = append(result.Waived, waivedItem(entry.ID, decision))
			continue
		}
		result.Blocking.Uncovered = append(result.Blocking.Uncovered, entry)
	}
	for _, wildcard := range w.Wildcards {
		if decision, ok := waived[wildcard.ID]; ok && wildcard.Unread == nil {
			result.Waived = append(result.Waived, waivedItem(wildcard.ID, decision))
			continue
		}
		result.Blocking.Wildcards = append(result.Blocking.Wildcards, wildcard)
	}

	result.Notes = w.waiverNotes(d, waived, waivable)
	for _, fallback := range w.Fallbacks {
		switch fallback.Class.Class {
		case FallbackOutside:
			if decision, ok := waived[fallback.ID]; ok {
				result.Waived = append(result.Waived, waivedItem(fallback.ID, decision))
				continue
			}
			result.Blocking.Fallbacks = append(result.Blocking.Fallbacks, StandingFallback{
				ID:     fallback.ID,
				Kind:   fallback.Entry.KindName(),
				Entry:  fallback.Entry.Summary(),
				Status: fallback.Entry.Status,
				Why:    fallback.Class.Why,
			})
		case FallbackExplained:
			result.Notes = append(result.Notes, fmt.Sprintf(
				"`%s` (%s) is explained by the registry now (%s): it no longer blocks",
				fallback.ID, fallback.Entry.Summary(), fallback.Class.By))
		case FallbackRecorded:
			result.Notes = append(result.Notes, fmt.Sprintf(
				"`%s` (%s) has a recorded case now: it no longer blocks",
				fallback.ID, fallback.Entry.Summary()))
		}
	}

	for _, report := range w.Ledger.Families {
		family := report.Family
		latest := d.Attestation(family)
		if report.Completeness == Complete {
			if latest != nil {
				result.Notes = append(result.Notes, fmt.Sprintf(
					"%s is complete now: its attestation (%s) is no longer needed",
					family.Label(), latest.ADR))
			}
			continue
		}
		now, ok := w.Snapshot(family)
		if !ok {
			continue
		}
		if latest != nil && latest.Fingerprint == now.Fingerprint {
			result.Attested = append(result.Attested, AttestedFamily{
				Family:      family,
				ADR:         latest.ADR,
				State:       latest.State,
				Obligations: latest.Obligations,
				Unlisted:    latest.Unlisted,
			})
			continue
		}
		blocking := UnattestedFamily{
			Family:      family,
			State:       now.State,
			Obligations: now.Obligations,
			Unlisted:    now.Unlisted,
			Reason:      now.Reason,
		}
		if latest != nil {
			blocking.Stale = &StaleAttestation{
				ADR:         latest.ADR,
				State:       latest.State,
				Obligations: latest.Obligations,
				Unlisted:    latest.Unlisted,
			}
		}
		result.Blocking.Families = append(result.Blocking.Families, blocking)
	}
	return result
}

func waivedItem(id string, decision *Waive) WaivedItem {
	return WaivedItem{ID: id, ADR: decision.ADR, Reason: decision.Reason}
}

func (w StandingWorld) waiverNotes(d Decisions, waived map[string]*Waive, blocking map[string]bool) []string {
	notes := []string{}
	known := map[string]bool{}
	if w.Ledger != nil {
		for _, obligation := range w.Ledger.Obligations {
			known[obligation.ID] = true
		}
	}
	stored := map[string]bool{}
	for _, fallback := range w.Fallbacks {
		stored[fallback.ID] = true
	}

	reopenedIDs := make([]string, 0, len(d.Reopened))
	for id := range d.Reopened {
		reopenedIDs = append(reopenedIDs, id)
	}
	sort.Strings(reopenedIDs)
	for _, id := range reopenedIDs {
		if !blocking[id] {
			continue
		}
		notes = append(notes, fmt.Sprintf(
			"`%s` was waived (%s), but the code of `%s` changed since: it blocks again. Record a case for it, or read the new code and waive it again",
			id, d.Reopened[id], IDOwner(id)))
	}

	heldIDs := make([]string, 0, len(waived))
	for id := range waived {
		heldIDs = append(heldIDs, id)
	}
	sort.Strings(heldIDs)
	for _, id := range append(heldIDs, reopenedIDs...) {
		if blocking[id] {
			continue
		}
		adr := ""
		if decision, ok := waived[id]; ok {
			adr = decision.ADR
		} else if reopenedADR, ok := d.Reopened[id]; ok {
			adr = reopenedADR
		}
		switch {
		case stored[id]:
			notes = append(notes, fmt.Sprintf(
				"`%s` is waived (%s) but a recorded case or the registry explains it now: the waiver holds nothing",
				id, adr))
		case strings.HasPrefix(id, "fallback:"):
			notes = append(notes, fmt.Sprintf(
				"`%s` is waived (%s) but is no longer in %s: the waiver holds nothing",
				id, adr, FallbackStoredFile))
		case known[id]:
			notes = append(notes, fmt.Sprintf(
				"`%s` is waived (%s) but has a recorded case now: the waiver holds nothing",
				id, adr))
		default:
			notes = append(notes, fmt.Sprintf(
				"`%s` is waived (%s) but is no longer in the ledger or the recorded cases: the waiver holds nothing",
				id, adr))
		}
	}
	return notes
}
