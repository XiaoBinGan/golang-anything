package obligations

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

func standingFallback(id, arg string, status uint16, class FallbackClass) JudgedFallback {
	entry := FallbackEntry{
		Identity: FallbackIdentity{Kind: "cli", Args: []string{arg}},
		Status:   &status,
	}
	return JudgedFallback{ID: id, Entry: entry, Class: class}
}

func standingTestLedger() *Ledger {
	return &Ledger{
		Schema:   Schema,
		Language: LangTS,
		Shape:    "cli",
		Families: []FamilyReport{
			{Family: FamilyExport, Completeness: Complete},
			{Family: FamilyCommand, Completeness: Enumerated, Count: 1, Reason: ptr("cannot follow dispatch")},
			{Family: FamilyFlag, Completeness: Partial, Count: 2, Reason: ptr("dynamic flags")},
			{Family: FamilyRoute, Completeness: Unknown, Reason: ptr("routes are computed")},
			{Family: FamilyEnv, Completeness: NoneFound},
		},
		Obligations: []Obligation{
			{ID: "command:c1", Family: FamilyCommand, Name: "serve", Site: "src/cli.ts:1"},
			{ID: "flag:f1", Family: FamilyFlag, Name: "--one", Site: "src/cli.ts:2", Detail: ptr("alias one")},
			{ID: "flag:f2", Family: FamilyFlag, Name: "--two", Site: "src/cli.ts:3", Detail: ptr("alias two")},
			{ID: "route:r1", Family: FamilyRoute, Name: "GET /items", Site: "src/routes.ts:4"},
			{ID: "env:e1", Family: FamilyEnv, Name: "PORT", Site: "src/cli.ts:5"},
		},
		Unresolved: []Unresolved{
			{Family: FamilyFlag, Site: "src/cli.ts:8", Reason: "computed flag"},
		},
	}
}

func TestSnapshotOfFingerprintsNormalizedFamily(t *testing.T) {
	reason := "cannot follow dispatch"
	ledger := &Ledger{
		Language: LangTS,
		Families: []FamilyReport{{
			Family: FamilyFlag, Completeness: Partial, Count: 3, Reason: &reason,
		}},
		Obligations: []Obligation{
			{ID: "flag:z", Family: FamilyFlag, Detail: ptr("alias\nname\tx")},
			{ID: "flag:a", Family: FamilyFlag, Detail: ptr("b")},
			{ID: "flag:other", Family: FamilyEnv, Detail: ptr("ignored")},
			{ID: "flag:a", Family: FamilyFlag, Detail: ptr("a")},
		},
		Unresolved: []Unresolved{
			{Family: FamilyFlag, Site: "src/b.ts:99", Reason: "dynamic"},
			{Family: FamilyFlag, Site: "src/a.ts:12", Reason: "computed"},
			{Family: FamilyEnv, Site: "src/e.ts:1", Reason: "ignored"},
		},
	}
	snapshot, ok := SnapshotOf(ledger, FamilyFlag)
	if !ok {
		t.Fatal("SnapshotOf did not find the family")
	}
	wantText := "state=partial\n" +
		"id=flag:a\tdetail=a\n" +
		"id=flag:a\tdetail=b\n" +
		"id=flag:z\tdetail=alias name x\n" +
		"site=src/a.ts\tcomputed\n" +
		"site=src/b.ts\tdynamic\n"
	if want := Fingerprint([]byte(wantText)); snapshot.Fingerprint != want {
		t.Fatalf("fingerprint=%s want %s for %q", snapshot.Fingerprint, want, wantText)
	}
	if snapshot.Family != FamilyFlag || snapshot.State != Partial ||
		snapshot.Obligations != 3 || snapshot.Unlisted != 2 ||
		snapshot.Reason == nil || *snapshot.Reason != reason {
		t.Fatalf("snapshot=%+v", snapshot)
	}

	// Moving lines or changing the report's prose does not change the fingerprint.
	shifted := *ledger
	shifted.Unresolved = append([]Unresolved(nil), ledger.Unresolved...)
	shifted.Unresolved[1].Site = "src/a.ts:777"
	shifted.Families = append([]FamilyReport(nil), ledger.Families...)
	otherReason := "different prose"
	shifted.Families[0].Reason = &otherReason
	again, _ := SnapshotOf(&shifted, FamilyFlag)
	if again.Fingerprint != snapshot.Fingerprint {
		t.Fatalf("line shift or reason changed fingerprint: %s != %s", again.Fingerprint, snapshot.Fingerprint)
	}
	if again.Reason == nil || *again.Reason != otherReason {
		t.Fatalf("reason=%v", again.Reason)
	}

	// A changed alias detail or state does change it.
	changed := shifted
	changed.Obligations = append([]Obligation(nil), ledger.Obligations...)
	changed.Obligations[0].Detail = ptr("alias renamed")
	if next, _ := SnapshotOf(&changed, FamilyFlag); next.Fingerprint == snapshot.Fingerprint {
		t.Fatal("detail change left the fingerprint unchanged")
	}
	changed = shifted
	changed.Families = append([]FamilyReport(nil), ledger.Families...)
	changed.Families[0].Completeness = Unknown
	if next, _ := SnapshotOf(&changed, FamilyFlag); next.Fingerprint == snapshot.Fingerprint {
		t.Fatal("state change left the fingerprint unchanged")
	}
}

func TestSnapshotOfMissingFamily(t *testing.T) {
	if _, ok := SnapshotOf(nil, FamilyFlag); ok {
		t.Fatal("nil ledger produced a snapshot")
	}
	if _, ok := SnapshotOf(&Ledger{}, FamilyFlag); ok {
		t.Fatal("ledger without the family produced a snapshot")
	}
}

func standingTestWorld() StandingWorld {
	ledger := standingTestLedger()
	flagSnapshot, _ := SnapshotOf(ledger, FamilyFlag)
	note := "no rule looked"
	candidate := "obligations --inputs cli:serve"
	return StandingWorld{
		Ledger: ledger,
		Decisions: Decisions{
			Waives: []Waive{
				{ADR: "ADR-001", Reason: "covered by hand", Items: []string{"command:c1", "route:r1"}},
				{ADR: "ADR-002", Reason: "template", Items: []string{"wild:read", "wild:unread"}},
				{ADR: "ADR-003", Reason: "outside", Items: []string{"fallback:outside-waived"}},
				{ADR: "ADR-004", Reason: "explained", Items: []string{"fallback:explained"}},
				{ADR: "ADR-005", Reason: "recorded", Items: []string{"fallback:recorded"}},
				{ADR: "ADR-006", Reason: "gone", Items: []string{"env:gone"}},
			},
			Attests: []Attest{
				{
					ADR: "ADR-010", Family: FamilyFlag, State: flagSnapshot.State,
					Obligations: flagSnapshot.Obligations, Unlisted: flagSnapshot.Unlisted,
					Fingerprint: flagSnapshot.Fingerprint,
				},
				{
					ADR: "ADR-011", Family: FamilyCommand, State: Enumerated,
					Obligations: 9, Unlisted: 2, Fingerprint: "stale-fingerprint",
				},
				{ADR: "ADR-012", Family: FamilyExport, State: Complete, Fingerprint: "old"},
			},
		},
		Uncovered: []UncoveredObligation{
			{ID: "command:c1", Family: FamilyCommand, Note: &note, Candidate: &candidate},
			{ID: "route:r1", Family: FamilyRoute},
			{ID: "env:e1", Family: FamilyEnv},
		},
		Wildcards: []WildcardFinding{
			{ID: "wild:read", Case: "cli:serve", Field: "stdout"},
			{ID: "wild:unread", Case: "cli:secret", Field: "stdout", Unread: ptr("link leaves the repository")},
			{ID: "wild:block", Case: "cli:list", Field: "stdout"},
			{ID: "wild:unread-unwaived", Case: "cli:other", Field: "stderr", Unread: ptr("not a regular file")},
		},
		Fallbacks: []JudgedFallback{
			standingFallback("fallback:outside-waived", "waived", 0, FallbackClass{Class: FallbackOutside, Why: "no case"}),
			standingFallback("fallback:outside", "serve", 0, FallbackClass{Class: FallbackOutside, Why: "no case"}),
			standingFallback("fallback:explained", "listed", 0, FallbackClass{Class: FallbackExplained, By: "route GET /items"}),
			standingFallback("fallback:recorded", "tested", 0, FallbackClass{Class: FallbackRecorded}),
			standingFallback("fallback:refused", "bad", 2, FallbackClass{Class: FallbackRefused}),
		},
	}
}

func TestStandingResolvesWaiversAttestationsAndFallbacks(t *testing.T) {
	world := standingTestWorld()
	standing := world.Standing()
	if standing.Schema != StandingSchema || standing.Language != LangTS {
		t.Fatalf("standing header=%+v", standing)
	}
	if got, want := standing.BlockingCount(), 8; got != want || !standing.Blocks() {
		t.Fatalf("blocking count=%d want=%d", got, want)
	}

	if got := len(standing.Blocking.Uncovered); got != 1 {
		t.Fatalf("uncovered blockers=%+v", standing.Blocking.Uncovered)
	} else if entry := standing.Blocking.Uncovered[0]; entry.ID != "env:e1" || entry.Family != FamilyEnv {
		t.Fatalf("uncovered=%+v", entry)
	}

	if got := len(standing.Blocking.Families); got != 3 {
		t.Fatalf("family blockers=%+v", standing.Blocking.Families)
	} else {
		if f := standing.Blocking.Families[0]; f.Family != FamilyCommand || f.Stale == nil ||
			f.Stale.ADR != "ADR-011" || f.Stale.Obligations != 9 || f.Stale.Unlisted != 2 {
			t.Fatalf("command blocker=%+v", f)
		}
		if f := standing.Blocking.Families[1]; f.Family != FamilyRoute || f.Stale != nil ||
			f.Reason == nil || *f.Reason != "routes are computed" {
			t.Fatalf("route blocker=%+v", f)
		}
		if f := standing.Blocking.Families[2]; f.Family != FamilyEnv || f.State != NoneFound {
			t.Fatalf("env blocker=%+v", f)
		}
	}
	if len(standing.Attested) != 1 {
		t.Fatalf("attested=%+v", standing.Attested)
	} else if standing.Attested[0].Family != FamilyFlag || standing.Attested[0].ADR != "ADR-010" {
		t.Fatalf("attested=%+v", standing.Attested)
	}

	wildcardIDs := []string{}
	for _, wildcard := range standing.Blocking.Wildcards {
		wildcardIDs = append(wildcardIDs, wildcard.ID)
	}
	if want := []string{"wild:unread", "wild:block", "wild:unread-unwaived"}; !reflect.DeepEqual(wildcardIDs, want) {
		t.Fatalf("wildcards=%v want=%v", wildcardIDs, want)
	}
	if got := len(standing.Blocking.Fallbacks); got != 1 {
		t.Fatalf("fallback blockers=%+v", standing.Blocking.Fallbacks)
	} else if fb := standing.Blocking.Fallbacks[0]; fb.ID != "fallback:outside" ||
		fb.Kind != "cli" || fb.Entry != "serve" || fb.Why != "no case" {
		t.Fatalf("fallback blocker=%+v", fb)
	}

	waivedIDs := []string{}
	for _, item := range standing.Waived {
		waivedIDs = append(waivedIDs, item.ID+":"+item.ADR)
	}
	wantWaived := []string{
		"command:c1:ADR-001", "route:r1:ADR-001", "wild:read:ADR-002",
		"fallback:outside-waived:ADR-003",
	}
	if !reflect.DeepEqual(waivedIDs, wantWaived) {
		t.Fatalf("waived=%v want=%v", waivedIDs, wantWaived)
	}

	for _, needle := range []string{
		"`env:gone` is waived (ADR-006) but is no longer in the ledger or the recorded cases: the waiver holds nothing",
		"`fallback:explained` is waived (ADR-004) but a recorded case or the registry explains it now: the waiver holds nothing",
		"`fallback:recorded` is waived (ADR-005) but a recorded case or the registry explains it now: the waiver holds nothing",
		"`wild:unread` is waived (ADR-002) but is no longer in the ledger or the recorded cases: the waiver holds nothing",
		"`fallback:explained` (listed) is explained by the registry now (route GET /items): it no longer blocks",
		"`fallback:recorded` (tested) has a recorded case now: it no longer blocks",
		"export is complete now: its attestation (ADR-012) is no longer needed",
	} {
		if !containsString(standing.Notes, needle) {
			t.Errorf("note %q missing from %v", needle, standing.Notes)
		}
	}
}

func containsString(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

func TestStandingWithoutBlockersStillHasArrays(t *testing.T) {
	ledger := &Ledger{
		Language: LangGo,
		Families: []FamilyReport{{Family: FamilyExport, Completeness: Complete}},
	}
	standing := StandingWorld{Ledger: ledger}.Standing()
	if standing.Blocks() || standing.BlockingCount() != 0 {
		t.Fatalf("standing=%+v", standing)
	}
	if standing.Blocking.Uncovered == nil || standing.Blocking.Families == nil ||
		standing.Blocking.Wildcards == nil || standing.Blocking.Fallbacks == nil ||
		standing.Waived == nil || standing.Attested == nil || standing.Notes == nil {
		t.Fatalf("empty standing has nil arrays: %+v", standing)
	}
}

func TestStandingWaiverNotesForReopenedCode(t *testing.T) {
	ledger := &Ledger{
		Language:    LangGo,
		Families:    []FamilyReport{{Family: FamilyExport, Completeness: Complete}},
		Obligations: []Obligation{{ID: "export:a.go#Run", Family: FamilyExport}},
	}
	world := StandingWorld{
		Ledger: ledger,
		Decisions: Decisions{
			Reopened: map[string]string{"export:a.go#Run": "ADR-020"},
		},
		Uncovered: []UncoveredObligation{{ID: "export:a.go#Run", Family: FamilyExport}},
	}
	standing := world.Standing()
	if !containsString(standing.Notes,
		"`export:a.go#Run` was waived (ADR-020), but the code of `Run` changed since: it blocks again. Record a case for it, or read the new code and waive it again") {
		t.Fatalf("notes=%v", standing.Notes)
	}
	if len(standing.Blocking.Uncovered) != 1 {
		t.Fatalf("reopened waiver still held: %+v", standing.Blocking.Uncovered)
	}
}

func TestWorldResolvedDecisionsAliasesWithoutMutatingInput(t *testing.T) {
	world := StandingWorld{
		Decisions: Decisions{Waives: []Waive{{
			ADR: "ADR-001", Items: []string{"export:old", "other"},
			Code: map[string]string{"export:old": "digest", "other": "kept"},
		}}},
		Aliases: map[string]string{"export:old": "export:new"},
	}
	resolved := world.ResolvedDecisions()
	if got, want := resolved.Waives[0].Items, []string{"export:new", "other"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("resolved items=%v want=%v", got, want)
	}
	if got, want := resolved.Waives[0].Code, map[string]string{"export:new": "digest", "other": "kept"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("resolved code=%v want=%v", got, want)
	}
	if got := world.Decisions.Waives[0].Items[0]; got != "export:old" {
		t.Fatalf("input items changed to %q", got)
	}
	if got := world.Decisions.Waives[0].Code["export:old"]; got != "digest" {
		t.Fatalf("input code changed: %v", world.Decisions.Waives[0].Code)
	}
}

func TestWorldResolvedDecisionsReopensCodeUnderRoot(t *testing.T) {
	repo := t.TempDir()
	source := "package main\nfunc Run() { println(\"old\") }\n"
	if err := os.WriteFile(filepath.Join(repo, "main.go"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	id := ExportID("main.go", "Run")
	digest := ReadCodeSource(LangGo, "main.go", source).Digest(id)
	world := StandingWorld{
		Root:   repo,
		Ledger: &Ledger{Language: LangGo},
		Decisions: Decisions{Waives: []Waive{{
			ADR: "ADR-001", Items: []string{id}, Code: map[string]string{id: digest},
		}}},
	}
	if resolved := world.ResolvedDecisions(); len(resolved.Waives[0].Items) != 1 {
		t.Fatalf("unchanged code reopened waiver: %+v", resolved.Waives[0])
	} else if len(resolved.Reopened) != 0 {
		t.Fatalf("unchanged code reopened: %v", resolved.Reopened)
	}
	if err := os.WriteFile(filepath.Join(repo, "main.go"), []byte("package main\nfunc Run() { println(\"new\") }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	resolved := world.ResolvedDecisions()
	if len(resolved.Waives[0].Items) != 0 || resolved.Reopened[id] != "ADR-001" {
		t.Fatalf("changed code was not reopened: %+v", resolved)
	}
	if len(world.Decisions.Waives[0].Items) != 1 {
		t.Fatal("input decisions changed during reopen")
	}
}

func TestWorldWaivableIncludesOnlyWritableAndOutsideEntries(t *testing.T) {
	world := StandingWorld{
		Ledger: &Ledger{Language: LangTS},
		Uncovered: []UncoveredObligation{
			{ID: "z:uncovered", Family: FamilyEnv},
			{ID: "a:uncovered", Family: FamilyEnv},
		},
		Wildcards: []WildcardFinding{
			{ID: "wild:read"},
			{ID: "wild:unread", Unread: ptr("no access")},
		},
		Fallbacks: []JudgedFallback{
			standingFallback("fallback:outside", "x", 0, FallbackClass{Class: FallbackOutside}),
			standingFallback("fallback:refused", "x", 1, FallbackClass{Class: FallbackRefused}),
			standingFallback("fallback:recorded", "x", 0, FallbackClass{Class: FallbackRecorded}),
		},
	}
	want := []string{"a:uncovered", "fallback:outside", "wild:read", "z:uncovered"}
	if got := world.Waivable(); !reflect.DeepEqual(got, want) {
		t.Fatalf("waivable=%v want=%v", got, want)
	}
}

func waiveTestWorld() StandingWorld {
	status := uint16(0)
	world := StandingWorld{
		Ledger: &Ledger{
			Language: LangTS,
			Obligations: []Obligation{
				{ID: "route:/files/*", Family: FamilyRoute},
				{ID: "flag:a/one", Family: FamilyFlag},
				{ID: "flag:b/two", Family: FamilyFlag},
				{ID: "flag:done", Family: FamilyFlag},
				{ID: "export:covered", Family: FamilyExport},
			},
		},
		Uncovered: []UncoveredObligation{
			{ID: "route:/files/*", Family: FamilyRoute},
			{ID: "flag:a/one", Family: FamilyFlag},
			{ID: "flag:b/two", Family: FamilyFlag},
		},
		Wildcards: []WildcardFinding{
			{ID: "wild:unread", Unread: ptr("not a regular file")},
		},
		Fallbacks: []JudgedFallback{
			standingFallback("fallback:outside", "serve", status, FallbackClass{Class: FallbackOutside}),
			standingFallback("fallback:recorded", "tested", status, FallbackClass{Class: FallbackRecorded}),
			standingFallback("fallback:explained", "listed", status, FallbackClass{Class: FallbackExplained, By: "route /items"}),
			standingFallback("fallback:refused", "bad", 2, FallbackClass{Class: FallbackRefused}),
		},
		Decisions: Decisions{Waives: []Waive{
			{ADR: "ADR-001", Items: []string{"flag:done"}},
		}},
		Aliases: map[string]string{
			"flag:old/a": "flag:a/one",
			"flag:old/b": "flag:b/two",
		},
	}
	return world
}

func TestResolveWaiveTreatsKnownStarIDAsExactAndExpandsUnknownPatterns(t *testing.T) {
	world := waiveTestWorld()
	resolution, err := world.ResolveWaive([]string{"route:/files/*", "flag:*", "flag:old/*"}, "these block")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"flag:a/one", "flag:b/two", "route:/files/*"}
	if !reflect.DeepEqual(resolution.Items, want) {
		t.Fatalf("items=%v want=%v", resolution.Items, want)
	}
	if resolution.Pattern == nil || *resolution.Pattern != "flag:*, flag:old/*" {
		t.Fatalf("pattern=%v", resolution.Pattern)
	}

	aliasOnly, err := world.ResolveWaive([]string{"flag:old/*"}, "aliases still name the same thing")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"flag:a/one", "flag:b/two"}; !reflect.DeepEqual(aliasOnly.Items, want) {
		t.Fatalf("alias items=%v want=%v", aliasOnly.Items, want)
	}
	if aliasOnly.Pattern == nil || *aliasOnly.Pattern != "flag:old/*" {
		t.Fatalf("alias pattern=%v", aliasOnly.Pattern)
	}

	noPattern, err := world.ResolveWaive([]string{"flag:a/one"}, "exact id")
	if err != nil {
		t.Fatal(err)
	}
	if noPattern.Pattern != nil || !reflect.DeepEqual(noPattern.Items, []string{"flag:a/one"}) {
		t.Fatalf("exact resolution=%+v", noPattern)
	}
}

func TestResolveWaiveRefusesEverythingInvalidBeforeSelection(t *testing.T) {
	world := waiveTestWorld()
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"already waived", []string{"flag:done"}, "`flag:done` is already waived"},
		{"unread wildcard", []string{"wild:unread"}, "`wild:unread` could not be opened (not a regular file); fix the file instead"},
		{"recorded fallback", []string{"fallback:recorded"}, "`fallback:recorded` has a recorded case, so it does not block"},
		{"explained fallback", []string{"fallback:explained"}, "`fallback:explained` is explained by the registry (route /items), so it does not block"},
		{"refused fallback", []string{"fallback:refused"}, "`fallback:refused` was refused by the original"},
		{"ledger already covered", []string{"export:covered"}, "`export:covered` has a recorded case"},
		{"unknown id", []string{"nope"}, "`nope` is not in the ledger"},
		{"empty pattern", []string{"flag:none*"}, "the pattern `flag:none*` matches no obligation that blocks"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := world.ResolveWaive(tc.args, "why")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err=%v want substring %q", err, tc.want)
			}
			if len(got.Items) != 0 || got.Pattern != nil {
				t.Fatalf("refused resolution returned data: %+v", got)
			}
		})
	}

	_, err := world.ResolveWaive([]string{"nope", "also-nope"}, "why")
	if err == nil || !strings.Contains(err.Error(), "`nope` is not in the ledger") ||
		!strings.Contains(err.Error(), "`also-nope` is not in the ledger") {
		t.Fatalf("aggregated err=%v", err)
	}
	_, err = world.ResolveWaive([]string{"nope", "flag:a/one"}, "why")
	if err == nil || !strings.Contains(err.Error(), "`nope` is not in the ledger") {
		t.Fatalf("partial selection err=%v", err)
	}
}

func TestResolveWaiveValidatesReasonAndArguments(t *testing.T) {
	world := waiveTestWorld()
	for _, reason := range []string{"", "   \t", "two\nlines", "bad\rreturn"} {
		if _, err := world.ResolveWaive([]string{"flag:a/one"}, reason); err == nil {
			t.Fatalf("reason %q was accepted", reason)
		}
	}
	if _, err := world.ResolveWaive(nil, "why"); err == nil ||
		err.Error() != "nothing to waive: name at least one obligation" {
		t.Fatalf("empty args err=%v", err)
	}
	resolution, err := world.ResolveWaive([]string{"flag:a/one", "flag:a/one"}, "why")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"flag:a/one"}; !reflect.DeepEqual(resolution.Items, want) {
		t.Fatalf("duplicate arg items=%v", resolution.Items)
	}
}

func TestResolveAttestAcceptsStaleAndRefusesCompleteCurrentAndMissing(t *testing.T) {
	world := standingTestWorld()
	snapshots, err := world.ResolveAttest([]Family{FamilyCommand, FamilyCommand}, "the command list is computed")
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshots) != 1 || snapshots[0].Family != FamilyCommand || snapshots[0].State != Enumerated {
		t.Fatalf("snapshots=%+v", snapshots)
	}
	if want, _ := SnapshotOf(world.Ledger, FamilyCommand); !reflect.DeepEqual(snapshots[0], want) {
		t.Fatalf("snapshot=%+v want=%+v", snapshots[0], want)
	}

	cases := []struct {
		name     string
		families []Family
		want     string
	}{
		{"already attested", []Family{FamilyFlag}, "flag is already attested (ADR-010) and the ledger has not changed since"},
		{"complete", []Family{FamilyExport}, "export is complete"},
		{"missing", []Family{Family("other")}, "the ledger has no other family"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := world.ResolveAttest(tc.families, "why")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err=%v want %q", err, tc.want)
			}
			if got != nil {
				t.Fatalf("refused attestation returned %+v", got)
			}
		})
	}

	_, err = world.ResolveAttest([]Family{FamilyExport, Family("other")}, "why")
	if err == nil || !strings.Contains(err.Error(), "export is complete") ||
		!strings.Contains(err.Error(), "the ledger has no other family") {
		t.Fatalf("aggregated err=%v", err)
	}
}

func TestResolveAttestValidatesReasonAndEmptyFamilies(t *testing.T) {
	world := standingTestWorld()
	if _, err := world.ResolveAttest([]Family{FamilyCommand}, ""); err == nil {
		t.Fatal("empty reason accepted")
	}
	if _, err := world.ResolveAttest([]Family{FamilyCommand}, "two\nlines"); err == nil {
		t.Fatal("multi-line reason accepted")
	}
	if _, err := world.ResolveAttest(nil, "why"); err == nil ||
		err.Error() != "nothing to attest: name at least one family" {
		t.Fatalf("empty families err=%v", err)
	}
	got, err := StandingWorld{Ledger: &Ledger{Language: LangGo}}.ResolveAttest([]Family{FamilyFlag}, "why")
	if err == nil || got != nil || !strings.Contains(err.Error(), "the ledger has no flag family") {
		t.Fatalf("nil ledger result=%v err=%v", got, err)
	}
}

func TestResolveWaiveErrorsListSortedOrStableRefusals(t *testing.T) {
	// The refusal order follows the caller's arguments; chosen ids are always sorted.
	world := waiveTestWorld()
	_, err := world.ResolveWaive([]string{"flag:b/nope", "flag:a/nope"}, "why")
	if err == nil {
		t.Fatal("missing ids accepted")
	}
	lines := strings.Split(err.Error(), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], "`flag:b/nope`") ||
		!strings.Contains(lines[1], "`flag:a/nope`") {
		t.Fatalf("refusal order=%v", lines)
	}
	sorted := append([]string(nil), world.Waivable()...)
	sort.Strings(sorted)
	if !reflect.DeepEqual(sorted, world.Waivable()) {
		t.Fatalf("waivable not sorted: %v", world.Waivable())
	}
}
