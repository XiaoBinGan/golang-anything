package audit

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func writeCrateManifest(t *testing.T, crateDir, body string) {
	t.Helper()
	if err := os.MkdirAll(crateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(crateDir, manifestFile), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mustReadLog(t *testing.T, root string) Log {
	t.Helper()
	log, err := ReadLog(root)
	if err != nil {
		t.Fatal(err)
	}
	return log
}

func gitAt(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func initGitRepo(t *testing.T, dir string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	gitAt(t, dir, "init", "-q")
	gitAt(t, dir, "add", "-A")
	gitAt(t, dir, "-c", "user.name=agent", "-c", "user.email=agent@local",
		"-c", "commit.gpgsign=false", "commit", "-q", "--no-verify", "-m", "initial")
	return gitAt(t, dir, "rev-parse", "HEAD")
}

func TestUnitEntryReadsGoManifestAndResolvesOptionalRoot(t *testing.T) {
	crate := t.TempDir()
	writeCrateManifest(t, crate, `{"schema":"golang-anything/port@1","unit":"src/a.ts","crate":"example.com/a"}`)
	repo, entry, ok := unitEntry(crate)
	if !ok {
		t.Fatal("unitEntry did not accept a scaffolded Go manifest")
	}
	if repo != canonical(crate) {
		t.Fatalf("repo = %q, want the crate folder %q", repo, canonical(crate))
	}
	want := Entry{Unit: "src/a.ts", CrateName: "example.com/a", CrateDir: "."}
	if !reflect.DeepEqual(entry, want) {
		t.Fatalf("entry = %#v, want %#v", entry, want)
	}

	parent := t.TempDir()
	repoDir := filepath.Join(parent, "repo")
	nested := filepath.Join(repoDir, "go-ports", "u")
	writeCrateManifest(t, nested,
		`{"unit":"src/u.ts","crate_name":"u-rs","root":"../.."}`)
	repo, entry, ok = unitEntry(nested)
	if !ok {
		t.Fatal("unitEntry did not accept an upstream-shaped manifest")
	}
	if repo != canonical(repoDir) {
		t.Fatalf("repo = %q, want %q", repo, canonical(repoDir))
	}
	want = Entry{Unit: "src/u.ts", CrateName: "u-rs", CrateDir: "go-ports/u"}
	if !reflect.DeepEqual(entry, want) {
		t.Fatalf("entry = %#v, want %#v", entry, want)
	}
}

func TestUnitEntryRejectsMissingOrIncompleteManifests(t *testing.T) {
	for name, body := range map[string]string{
		"no unit":       `{"crate":"c"}`,
		"no crate name": `{"unit":"a.ts"}`,
		"bad json":      `{"unit":`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeCrateManifest(t, dir, body)
			if _, _, ok := unitEntry(dir); ok {
				t.Fatalf("unitEntry accepted %s", body)
			}
		})
	}
	dir := t.TempDir()
	if _, _, ok := unitEntry(dir); ok {
		t.Fatal("unitEntry accepted a folder with no manifest")
	}
}

func TestRelativeHandlesInsideOutsideAndSymlinks(t *testing.T) {
	parent := t.TempDir()
	repo := filepath.Join(parent, "repo")
	outsideDir := filepath.Join(parent, "outside")
	if err := os.MkdirAll(filepath.Join(repo, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outsideDir, 0o755); err != nil {
		t.Fatal(err)
	}
	inside := filepath.Join(repo, "src", "a.ts")
	outside := filepath.Join(outsideDir, "x.ts")
	for _, path := range []string{inside, outside} {
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if got, want := relative(repo, inside), "src/a.ts"; got != want {
		t.Fatalf("inside = %q, want %q", got, want)
	}
	if got, want := relative(repo, outside), "../outside/x.ts"; got != want {
		t.Fatalf("outside = %q, want %q", got, want)
	}
	if got, want := relative(repo, repo), "."; got != want {
		t.Fatalf("repo = %q, want %q", got, want)
	}
	link := filepath.Join(repo, "linked.ts")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if got, want := relative(repo, link), "../outside/x.ts"; got != want {
		t.Fatalf("symlink = %q, want %q", got, want)
	}
}

func TestSwitchedRecordsSwitchFieldsAndSkipsUnknownCrate(t *testing.T) {
	dir := t.TempDir()
	writeCrateManifest(t, dir, `{"unit":"src/a.ts","crate":"example.com/a","root":""}`)
	changed := filepath.Join(dir, "a.py")
	if err := os.WriteFile(changed, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	Switched(dir, "enable", SwitchOutcome{
		On:          true,
		Files:       []string{changed},
		Functions:   []string{"f", "g"},
		LastDiff:    &Count{Matched: 7, Total: 10},
		PortVersion: "port123",
	}, "only", true, []string{"forced after 3 skipped checks"})

	log := mustReadLog(t, dir)
	if len(log.Entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(log.Entries))
	}
	entry := log.Entries[0]
	if _, err := time.Parse(time.RFC3339, entry.Time); err != nil {
		t.Fatalf("time %q is not UTC to the second: %v", entry.Time, err)
	}
	if entry.Version != Version || entry.Commit != "" || entry.Dirty != nil {
		t.Fatalf("stamps = version %q commit %q dirty %v", entry.Version, entry.Commit, entry.Dirty)
	}
	want := Entry{
		Time:      entry.Time,
		Command:   "enable",
		Change:    "on",
		Unit:      "src/a.ts",
		CrateName: "example.com/a",
		Crate:     "example.com/a",
		CrateDir:  ".",
		Functions: []string{"f", "g"},
		Files:     []string{"a.py"},
		Forced:    true,
		Selection: "only",
		Cases:     &Count{Matched: 7, Total: 10},
		Version:   Version,
		Port:      "port123",
		Notes:     []string{"forced after 3 skipped checks"},
	}
	if !reflect.DeepEqual(entry, want) {
		t.Fatalf("entry = %#v\nwant  %#v", entry, want)
	}

	Switched(dir, "disable", SwitchOutcome{
		On:          false,
		Functions:   []string{"f"},
		LastDiff:    &Count{Matched: 7, Total: 10},
		PortVersion: "port123",
	}, "", false, []string{"export file is missing"})
	entry = mustReadLog(t, dir).Entries[1]
	if entry.Command != "disable" || entry.Change != "off" {
		t.Fatalf("second entry = %#v", entry)
	}
	if entry.Functions != nil || entry.Files != nil || entry.Cases != nil ||
		entry.Selection != "" || entry.Forced {
		t.Fatalf("off read a subset or stale fields: %#v", entry)
	}
	if entry.Port != "port123" {
		t.Fatalf("off port = %q, want the supplied port version", entry.Port)
	}
	if !reflect.DeepEqual(entry.Notes, []string{"export file is missing"}) {
		t.Fatalf("notes = %#v", entry.Notes)
	}

	// A disable that changed files keeps the functions it put back in the original.
	Switched(dir, "disable", SwitchOutcome{
		On:        false,
		Files:     []string{changed},
		Functions: []string{"f"},
	}, "", false, nil)
	entry = mustReadLog(t, dir).Entries[2]
	if !reflect.DeepEqual(entry.Functions, []string{"f"}) ||
		!reflect.DeepEqual(entry.Files, []string{"a.py"}) {
		t.Fatalf("disable with changed files = %#v", entry)
	}

	missing := t.TempDir()
	Switched(missing, "enable", SwitchOutcome{On: true}, "", false, nil)
	if log := mustReadLog(t, missing); len(log.Entries) != 0 {
		t.Fatalf("switch without a manifest wrote %#v", log.Entries)
	}
}

func TestGateRecordsChecksCasesNotesAndHeldOutEvidence(t *testing.T) {
	dir := t.TempDir()
	writeCrateManifest(t, dir, `{"unit":"src/a.ts","crate":"example.com/a"}`)
	heldOut := &HeldOutCounts{Requested: 4, Seed: 42, Fresh: 2, Failed: 1}
	notes := []string{"accepted known diffs"}
	outcome := GateOutcome{
		Passed: true,
		Checks: []GateCheck{
			{Name: "behavior", Passed: true},
			{Name: "literals", Passed: false},
			{Name: "held-out", Passed: true, Skipped: true},
		},
		Cases:       &Count{Matched: 8, Total: 9},
		Port:        "port456",
		GateInputID: "inputs789",
		ReplayID:    "replay012",
		HeldOut:     heldOut,
		Notes:       notes,
		Comparison:  "float tolerance 1e-6",
	}
	Gate(dir, outcome)
	if !reflect.DeepEqual(notes, []string{"accepted known diffs"}) {
		t.Fatalf("Gate mutated the caller's notes: %#v", notes)
	}
	log := mustReadLog(t, dir)
	if len(log.Entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(log.Entries))
	}
	entry := log.Entries[0]
	if entry.Command != "gate" || entry.Change != "gate" || entry.Version != Version {
		t.Fatalf("entry = %#v", entry)
	}
	wantGate := &GateResult{
		Passed:       true,
		ChecksPassed: 2,
		Checks:       3,
		Failed:       []string{"literals"},
		NotRun:       []string{"held-out"},
	}
	if !reflect.DeepEqual(entry.Gate, wantGate) {
		t.Fatalf("gate = %#v, want %#v", entry.Gate, wantGate)
	}
	if !reflect.DeepEqual(entry.Cases, outcome.Cases) {
		t.Fatalf("cases = %#v", entry.Cases)
	}
	if entry.Port != "port456" || entry.Inputs != "inputs789" || entry.Replay != "replay012" {
		t.Fatalf("port/inputs/replay = %q/%q/%q", entry.Port, entry.Inputs, entry.Replay)
	}
	if entry.HeldOut == nil || entry.HeldOut.Seed != 42 || entry.HeldOut.Requested != 4 {
		t.Fatalf("held_out = %#v", entry.HeldOut)
	}
	if want := []string{"accepted known diffs", "float tolerance 1e-6"}; !reflect.DeepEqual(entry.Notes, want) {
		t.Fatalf("notes = %#v, want %#v", entry.Notes, want)
	}
	if entry.Unit != "src/a.ts" || entry.CrateName != "example.com/a" || entry.CrateDir != "." {
		t.Fatalf("base = %#v", entry)
	}

	Gate(dir, GateOutcome{Passed: false, Checks: []GateCheck{{Name: "behavior"}}})
	entry = mustReadLog(t, dir).Entries[1]
	if entry.Notes != nil {
		t.Fatalf("exact comparison added a note: %#v", entry.Notes)
	}
	if entry.Gate.ChecksPassed != 0 || entry.Gate.Checks != 1 || entry.Port != "" {
		t.Fatalf("second gate = %#v", entry.Gate)
	}
	if log := mustReadLog(t, t.TempDir()); len(log.Entries) != 0 {
		t.Fatalf("gate without manifest wrote %#v", log.Entries)
	}
}

func TestWiredChoosesRoutesCommandsOrPublicAPI(t *testing.T) {
	parent := t.TempDir()
	repo := filepath.Join(parent, "repo")
	crate := filepath.Join(repo, "go-ports", "u")
	writeCrateManifest(t, crate,
		`{"unit":"src/a.ts","crate":"example.com/u","root":"../.."}`)

	Wired(repo, WireOutcome{
		Unit:     "ignored.ts",
		CrateDir: crate,
		Commands: []string{"a", "b"},
	}, false)
	Wired(repo, WireOutcome{
		Unit:     "override.ts",
		CrateDir: crate,
		Commands: []string{"ignored"},
		Routes:   []string{"GET /x"},
		Replay:   &Count{Matched: 2, Total: 3},
	}, true)
	Wired(repo, WireOutcome{
		CrateDir: crate,
		Shadow:   filepath.Join(crate, "shadow.cjs"),
		Routes:   []string{"ignored"},
		Commands: []string{"ignored"},
	}, false)

	log := mustReadLog(t, repo)
	if len(log.Entries) != 3 {
		t.Fatalf("entries = %d, want 3", len(log.Entries))
	}
	first := log.Entries[0]
	if first.Command != "app wire" || first.Change != "wire" ||
		first.Unit != "src/a.ts" || first.CrateName != "example.com/u" ||
		first.CrateDir != "go-ports/u" {
		t.Fatalf("first = %#v", first)
	}
	if want := []string{"a", "b"}; !reflect.DeepEqual(first.Routes, want) {
		t.Fatalf("commands routes = %#v, want %#v", first.Routes, want)
	}
	if first.SkippedGate || first.Cases != nil {
		t.Fatalf("first = %#v", first)
	}
	second := log.Entries[1]
	if want := []string{"GET /x"}; !reflect.DeepEqual(second.Routes, want) {
		t.Fatalf("routes = %#v, want %#v", second.Routes, want)
	}
	if !second.SkippedGate || second.Cases == nil || second.Cases.Matched != 2 || second.Cases.Total != 3 {
		t.Fatalf("second = %#v", second)
	}
	if second.Unit != "src/a.ts" {
		t.Fatalf("wire replaced the manifest unit with %q", second.Unit)
	}
	if want := []string{"the public API"}; !reflect.DeepEqual(log.Entries[2].Routes, want) {
		t.Fatalf("shadow routes = %#v, want %#v", log.Entries[2].Routes, want)
	}
}

func TestWiredWithoutManifestStillRecordsUnitAndFolder(t *testing.T) {
	dir := t.TempDir()
	Wired(dir, WireOutcome{Unit: "u.ts", CrateDir: dir, Commands: []string{"run"}}, false)
	entry := mustReadLog(t, dir).Entries[0]
	if entry.Unit != "u.ts" || entry.CrateDir != "." || entry.CrateName != "" {
		t.Fatalf("entry = %#v", entry)
	}
	if want := []string{"run"}; !reflect.DeepEqual(entry.Routes, want) {
		t.Fatalf("routes = %#v, want %#v", entry.Routes, want)
	}
}

func TestLiftedRefusedIsNotLoggedAndLoggedReportsSuccess(t *testing.T) {
	dir := t.TempDir()
	if Lifted(dir, LiftOutcome{Lifted: false, Units: []string{"src/a.ts"}}) {
		t.Fatal("a refused lift reported a write")
	}
	if log := mustReadLog(t, dir); len(log.Entries) != 0 {
		t.Fatalf("refused lift wrote %#v", log.Entries)
	}
	if !Lifted(dir, LiftOutcome{
		Lifted: true,
		Units:  []string{"src/a.ts"},
		Replay: &Count{Matched: 3, Total: 3},
	}) {
		t.Fatal("a completed lift was not logged")
	}
	entry := mustReadLog(t, dir).Entries[0]
	if entry.Command != "app lift" || entry.Change != "lift" || entry.Version != Version {
		t.Fatalf("entry = %#v", entry)
	}
	if !reflect.DeepEqual(entry.Units, []string{"src/a.ts"}) ||
		entry.Cases == nil || entry.Cases.Matched != 3 || entry.Cases.Total != 3 {
		t.Fatalf("lift fields = %#v", entry)
	}
	if entry.CrateDir != "" || entry.Dirty != nil || entry.Commit != "" {
		t.Fatalf("lift stamps = %#v", entry)
	}
}

func TestLiftedReportsAFailedAuditWrite(t *testing.T) {
	notADirectory := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(notADirectory, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if Lifted(notADirectory, LiftOutcome{Lifted: true}) {
		t.Fatal("a lift whose audit log could not be written reported success")
	}
}

func TestLastSwitchSkipsGatesAndMatchesCrateFolderOrLiftedUnit(t *testing.T) {
	entries := []Entry{
		{Change: "on", CrateDir: "rust/a"},
		{Change: "gate", CrateDir: "rust/a"},
		{Change: "lift", CrateDir: "rust/app", Units: []string{"src/z.ts"}},
		{Change: "wire", CrateDir: "rust/b"},
		{Change: "gate", Units: []string{"src/z.ts"}},
	}
	if got := LastSwitch(entries, "rust/b", "other"); got != &entries[3] {
		t.Fatalf("wire = %p, want entry 3", got)
	}
	if got := LastSwitch(entries, "rust/a", "other"); got != &entries[0] {
		t.Fatalf("crate = %p, want entry 0 (the gate is not a switch)", got)
	}
	if got := LastSwitch(entries, "elsewhere", "src/z.ts"); got != &entries[2] {
		t.Fatalf("unit = %p, want entry 2 (the later gate is skipped)", got)
	}
	if got := LastSwitch(entries, "elsewhere", "missing"); got != nil {
		t.Fatalf("missing = %#v, want nil", got)
	}
}

func TestRecordStampsCommitAndDirtyState(t *testing.T) {
	dir := t.TempDir()
	writeCrateManifest(t, dir, `{"unit":"src/a.ts","crate":"example.com/a"}`)
	unit := filepath.Join(dir, "src", "a.ts")
	if err := os.MkdirAll(filepath.Dir(unit), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(unit, []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	head := initGitRepo(t, dir)

	Switched(dir, "enable", SwitchOutcome{On: true, Functions: []string{"f"}}, "", false, nil)
	entry := mustReadLog(t, dir).Entries[0]
	if entry.Commit != head {
		t.Fatalf("commit = %q, want %q", entry.Commit, head)
	}
	if entry.Dirty == nil || *entry.Dirty {
		t.Fatalf("dirty before the audit file existed = %v, want false", entry.Dirty)
	}

	// The audit write itself is now untracked in the crate folder, so the next switch sees a
	// dirty tree. A specific tracked path still reports only its own changes.
	if got := dirty(dir, []string{"src/a.ts"}); got == nil || *got {
		t.Fatalf("dirty tracked path = %v, want false", got)
	}
	if err := os.WriteFile(unit, []byte("v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := dirty(dir, []string{"src/a.ts"}); got == nil || !*got {
		t.Fatalf("dirty after edit = %v, want true", got)
	}
	Switched(dir, "enable", SwitchOutcome{On: true}, "", false, nil)
	entry = mustReadLog(t, dir).Entries[1]
	if entry.Dirty == nil || !*entry.Dirty {
		t.Fatalf("dirty after edits = %v, want true", entry.Dirty)
	}
	if entry.Commit != head {
		t.Fatalf("commit = %q, want %q", entry.Commit, head)
	}
}

func TestDirtyIsUnknownOutsideAGitRepository(t *testing.T) {
	if got := dirty(t.TempDir(), []string{"."}); got != nil {
		t.Fatalf("dirty outside git = %v, want nil", got)
	}
}
