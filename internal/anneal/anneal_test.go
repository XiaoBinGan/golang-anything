package anneal

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func testCrate(t *testing.T, request bool) string {
	t.Helper()
	dir := t.TempDir()
	if request {
		if err := os.MkdirAll(filepath.Join(dir, "anneal"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(Request)), []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func fakeProgram(t *testing.T, dir string, exit int, receipt string) *Program {
	t.Helper()
	path := filepath.Join(dir, "fake-cargo-anneal")
	write := ""
	if receipt != "" {
		write = `while [ $# -gt 0 ]; do if [ "$1" = --receipt-out ]; then out="$2"; fi; shift; done
cat > "$out" <<'ANNEAL_RECEIPT_EOF'
` + receipt + `
ANNEAL_RECEIPT_EOF
`
	}
	script := "#!/bin/sh\n[ \"$1\" = anneal ] && [ \"$2\" = verify ] || exit 9\n" + write + "echo 'from anneal' >&2\nexit " + itoa(exit) + "\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return &Program{Path: path, Explicit: true}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	if neg {
		digits = append([]byte{'-'}, digits...)
	}
	return string(digits)
}

func receiptMap(t *testing.T, text string) map[string]any {
	t.Helper()
	var receipt map[string]any
	if err := json.Unmarshal([]byte(text), &receipt); err != nil {
		t.Fatal(err)
	}
	return receipt
}

func TestResolvePrefersExplicitEnvironmentAndTreatsEmptyAsUnset(t *testing.T) {
	if got := Resolve("", false); got != nil {
		t.Fatalf("Resolve(empty, false) = %+v, want nil", got)
	}
	if got := Resolve("", true); got == nil || got.Path != "cargo-anneal" || got.Explicit {
		t.Fatalf("Resolve(empty, true) = %+v, want installed cargo-anneal", got)
	}
	if got := Resolve("/x/anneal", false); got == nil || got.Path != "/x/anneal" || !got.Explicit {
		t.Fatalf("Resolve(explicit, false) = %+v, want explicit program", got)
	}
	env := map[string]string{UpstreamEnv: "/legacy/anneal"}
	got := ResolveFromEnv(func(name string) string { return env[name] }, func(string) (string, error) {
		t.Fatal("lookPath used when the environment named a program")
		return "", nil
	})
	if got == nil || got.Path != "/legacy/anneal" || got.NamedBy != UpstreamEnv {
		t.Fatalf("upstream environment alias = %+v", got)
	}
	env = map[string]string{ProgramEnv: "/go/anneal", UpstreamEnv: "/legacy/anneal"}
	got = ResolveFromEnv(func(name string) string { return env[name] }, func(string) (string, error) { return "", os.ErrNotExist })
	if got == nil || got.Path != "/go/anneal" || got.NamedBy != ProgramEnv {
		t.Fatalf("Go environment override = %+v", got)
	}
	got = ResolveFromEnv(func(string) string { return "" }, func(name string) (string, error) {
		if name != "cargo-anneal" {
			t.Fatalf("looked up %q", name)
		}
		return "/bin/cargo-anneal", nil
	})
	if got == nil || got.Path != "cargo-anneal" || got.Explicit {
		t.Fatalf("installed fallback = %+v", got)
	}
}

func TestNoUnsafeOrOffMeansNoLineAndNoNote(t *testing.T) {
	dir := testCrate(t, true)
	var notes []string
	if got := CheckWith(dir, 0, ModeReport, nil, true, &notes); got != nil {
		t.Fatalf("0 unsafe report = %+v, want no check", got)
	}
	if got := CheckWith(dir, 3, ModeOff, nil, true, &notes); got != nil {
		t.Fatalf("off with unsafe = %+v, want no check", got)
	}
	if len(notes) != 0 {
		t.Fatalf("notes = %q, want none", notes)
	}
}

func TestNotInstalledIsNoteUnlessRequired(t *testing.T) {
	dir := testCrate(t, false)
	var notes []string
	if got := CheckWith(dir, 2, ModeReport, nil, true, &notes); got != nil {
		t.Fatalf("not installed report = %+v, want nil", got)
	}
	if len(notes) != 1 || !strings.HasPrefix(notes[0], "2 `unsafe` uses kept with `// SAFETY:`. Anneal") {
		t.Fatalf("notes = %q", notes)
	}
	if !strings.Contains(notes[0], "cargo install --locked cargo-anneal") {
		t.Fatalf("note lacks the install hint: %q", notes[0])
	}
	notes = nil
	check := CheckWith(dir, 0, ModeRequire, nil, true, &notes)
	if check == nil || check.Passed || !strings.Contains(check.Detail, "requires Anneal, and it is not installed") {
		t.Fatalf("not installed require = %+v", check)
	}
	if len(notes) != 0 {
		t.Fatalf("require produced notes: %q", notes)
	}
}

func TestUnsupportedPlatformOrMissingRequestIsNoteInReport(t *testing.T) {
	dir := testCrate(t, false)
	installed := Resolve("", true)
	var notes []string
	if got := CheckWith(dir, 1, ModeReport, installed, false, &notes); got != nil {
		t.Fatalf("other platform report = %+v, want nil", got)
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "x86-64 Linux only") {
		t.Fatalf("platform notes = %q", notes)
	}
	if got := CheckWith(dir, 1, ModeReport, installed, true, &notes); got != nil {
		t.Fatalf("missing request report = %+v, want nil", got)
	}
	if len(notes) != 2 || !strings.Contains(notes[1], Request) {
		t.Fatalf("request notes = %q", notes)
	}
}

func TestVerifiedReceiptPassesWithProof(t *testing.T) {
	dir := testCrate(t, true)
	program := fakeProgram(t, dir, 0, `{"status":"selected_unit_verified"}`)
	var notes []string
	check := CheckWith(dir, 1, ModeReport, program, false, &notes)
	if check == nil || !check.Passed || check.Skipped {
		t.Fatalf("verified check = %+v", check)
	}
	want := "verified (selected_unit_verified); receipt in " + Receipt
	if check.Detail != want {
		t.Fatalf("detail = %q, want %q", check.Detail, want)
	}
	if len(notes) != 0 {
		t.Fatalf("verified notes = %q", notes)
	}
	if check.Proof == nil || check.Proof.Tool() != "cargo-anneal" {
		t.Fatalf("proof = %+v", check.Proof)
	}
	if !reflect.DeepEqual(check.Proof.RestsOn(), []string{"spec:" + Request, "program-named-by:" + ProgramEnv}) {
		t.Fatalf("proof assumptions = %q", check.Proof.RestsOn())
	}
	if !strings.Contains(check.Proof.Scope(), "the functions "+Request) {
		t.Fatalf("proof scope = %q", check.Proof.Scope())
	}

	whole := fakeProgram(t, dir, 0, `{"status":"crate_verified"}`)
	check = CheckWith(dir, 1, ModeRequire, whole, true, &notes)
	if check == nil || !check.Passed || check.Proof == nil {
		t.Fatalf("crate verified = %+v", check)
	}
	if check.Proof.Scope() != "the whole crate, against its own spec" {
		t.Fatalf("whole crate scope = %q", check.Proof.Scope())
	}
	if !reflect.DeepEqual(check.Proof.RestsOn(), []string{"spec:" + Request, "program-named-by:" + ProgramEnv}) {
		t.Fatalf("whole crate assumptions = %q", check.Proof.RestsOn())
	}
	installed := &Program{Path: whole.Path}
	check = CheckWith(dir, 1, ModeRequire, installed, true, &notes)
	if check == nil || check.Proof == nil || len(check.Proof.RestsOn()) != 1 {
		t.Fatalf("installed program proof = %+v", check)
	}
}

func TestFailedProofWarnsUnlessRequired(t *testing.T) {
	dir := testCrate(t, true)
	receipt := `{"status":"proof_failed","phase":"audit","detail":"type mismatch\nat Proof.lean:3","hint":"compare Expected.lean"}`
	var notes []string
	check := CheckWith(dir, 1, ModeReport, fakeProgram(t, dir, 1, receipt), true, &notes)
	if check == nil || !check.Passed || check.Skipped {
		t.Fatalf("failed report check = %+v", check)
	}
	want := "warning: failed: proof_failed in phase `audit`: type mismatch\nat Proof.lean:3\nhint: compare Expected.lean"
	if check.Detail != want {
		t.Fatalf("report detail = %q, want %q", check.Detail, want)
	}
	check = CheckWith(dir, 1, ModeRequire, fakeProgram(t, dir, 1, receipt), true, &notes)
	if check == nil || check.Passed || check.Skipped {
		t.Fatalf("failed require check = %+v", check)
	}
	if !strings.HasPrefix(check.Detail, "failed: proof_failed") {
		t.Fatalf("require detail = %q", check.Detail)
	}
	if !strings.Contains(check.Fix, "cargo anneal verify --request") || !strings.Contains(check.Fix, "fix the code, the spec or the proof") {
		t.Fatalf("require fix = %q", check.Fix)
	}
}

func TestRefusedCodeIsUnsupported(t *testing.T) {
	dir := testCrate(t, true)
	receipt := `{"status":"unsupported","phase":"capture","detail":"{\"status\":\"unsupported\",\"unsupported\":[{\"def_id\":1,\"path\":\"take_ref\",\"reason\":\"unsupported type: &u64\"}]}"}`
	var notes []string
	check := CheckWith(dir, 1, ModeReport, fakeProgram(t, dir, 1, receipt), true, &notes)
	if check == nil || !check.Passed || check.Skipped {
		t.Fatalf("unsupported report check = %+v", check)
	}
	if check.Detail != "warning: not supported for this code: take_ref: unsupported type: &u64" {
		t.Fatalf("report detail = %q", check.Detail)
	}
	check = CheckWith(dir, 1, ModeRequire, fakeProgram(t, dir, 1, receipt), true, &notes)
	if check == nil || check.Passed {
		t.Fatalf("unsupported require check = %+v", check)
	}
	if !strings.Contains(check.Fix, "Anneal refuses this code today") {
		t.Fatalf("fix = %q", check.Fix)
	}
	if !strings.Contains(check.OwnerOptions, "anneal") || !strings.Contains(check.OwnerOptions, "require") {
		t.Fatalf("owner options = %q", check.OwnerOptions)
	}
}

func TestMoreThanThreeErrorsSayHowManyReceiptHolds(t *testing.T) {
	dir := testCrate(t, true)
	receipt := func(n int) string {
		items := make([]any, 0, n)
		for i := 1; i <= n; i++ {
			items = append(items, map[string]any{"def_id": i, "path": "f" + itoa(i), "reason": "unsupported type: &u64"})
		}
		detail, _ := json.Marshal(map[string]any{"status": "unsupported", "unsupported": items})
		raw, _ := json.Marshal(map[string]any{"status": "unsupported", "phase": "capture", "detail": string(detail)})
		return string(raw)
	}
	var notes []string
	detail := func(n int) string {
		check := CheckWith(dir, 1, ModeReport, fakeProgram(t, dir, 1, receipt(n)), true, &notes)
		if check == nil {
			t.Fatalf("n=%d produced no check", n)
		}
		return check.Detail
	}
	want := "warning: not supported for this code: f1: unsupported type: &u64\nf2: unsupported type: &u64\nf3: unsupported type: &u64\n2 more errors, listed in " + Receipt
	if got := detail(5); got != want {
		t.Fatalf("five errors = %q, want %q", got, want)
	}
	want = "warning: not supported for this code: f1: unsupported type: &u64\nf2: unsupported type: &u64\nf3: unsupported type: &u64"
	if got := detail(3); got != want {
		t.Fatalf("three errors = %q, want %q", got, want)
	}
	if got := detail(1); strings.Contains(got, "more error") || !strings.Contains(got, "f1: unsupported") {
		t.Fatalf("one error = %q", got)
	}
}

func TestNoReceiptIsCouldNotRunWithStderr(t *testing.T) {
	dir := testCrate(t, true)
	var notes []string
	check := CheckWith(dir, 1, ModeRequire, fakeProgram(t, dir, 2, ""), true, &notes)
	if check == nil || check.Passed {
		t.Fatalf("no receipt require = %+v", check)
	}
	if check.Detail != "could not run: exit 2, from anneal" {
		t.Fatalf("detail = %q", check.Detail)
	}
	if !strings.HasPrefix(check.Fix, "run `cargo anneal setup`") {
		t.Fatalf("fix = %q", check.Fix)
	}
}

func TestTaintedPassIsNotVerified(t *testing.T) {
	receipt := receiptMap(t, `{"status":"tainted_crate_verified","taint_reasons":["sorry_in_proof"]}`)
	got := Classify(0, receipt, "")
	want := Outcome{Status: Failed, Detail: "tainted_crate_verified: passed only with relaxed checks (sorry_in_proof)"}
	if got != want {
		t.Fatalf("tainted = %+v, want %+v", got, want)
	}
}

func TestStaleReceiptIsNotThisRunsVerification(t *testing.T) {
	dir := testCrate(t, true)
	receipt := filepath.Join(dir, filepath.FromSlash(Receipt))
	if err := os.MkdirAll(receipt, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(receipt, "sentinel"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	program := fakeProgram(t, dir, 0, `{"status":"selected_unit_verified"}`)
	outcome := Run(dir, program.Path)
	if outcome.Status != NotRun || !strings.Contains(outcome.Detail, "cannot be removed") || !strings.Contains(outcome.Detail, Receipt) {
		t.Fatalf("run with undeletable receipt = %+v", outcome)
	}
	var notes []string
	check := CheckWith(dir, 1, ModeRequire, program, true, &notes)
	if check == nil || check.Passed || !strings.Contains(check.Detail, "cannot be removed") || strings.Contains(check.Detail, "verified") {
		t.Fatalf("required check = %+v", check)
	}
}

func TestRelativeCratePathPassesPathsRelativeToCrate(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "target", "anneal-relative")
	if err := os.MkdirAll(filepath.Join(dir, "anneal"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(Request)), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	program := fakeProgram(t, absDir, 0, `{"status":"selected_unit_verified"}`)
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(base); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(old) }()
	got := Run(filepath.Join("target", "anneal-relative"), program.Path)
	want := Outcome{Status: Verified, Detail: "verified (selected_unit_verified); receipt in " + Receipt}
	if got != want {
		t.Fatalf("relative run = %+v, want %+v", got, want)
	}
}

func TestErrorsHandlesDiagnosticsPlainTextHintAndNoDetail(t *testing.T) {
	receipt := receiptMap(t, `{"detail":"{\"diagnostics\":[\"a\",\"b\",\"c\",\"d\"]}","hint":"try again"}`)
	want := "a\nb\nc\n1 more error, listed in " + Receipt + "\nhint: try again"
	if got := Errors(receipt); got != want {
		t.Fatalf("diagnostics = %q, want %q", got, want)
	}
	plain := receiptMap(t, `{"detail":"\n first \n\n second \n"}`)
	if got := Errors(plain); got != "first\nsecond" {
		t.Fatalf("plain detail = %q", got)
	}
	empty := receiptMap(t, `{"status":"tool_failed"}`)
	if got := Errors(empty); got != "no detail in the receipt" {
		t.Fatalf("empty detail = %q", got)
	}
}

func TestClassifyVerifiedNeedsZeroExitAndSignalLosesToReceipt(t *testing.T) {
	receipt := receiptMap(t, `{"status":"crate_verified"}`)
	if got := Classify(1, receipt, "boom"); got.Status != NotRun || got.Detail != "exit 1, boom" {
		t.Fatalf("verified with nonzero exit = %+v", got)
	}
	if got := Classify(0, receiptMap(t, `{"status":"tool_failed","detail":"no compiler"}`), ""); got != (Outcome{Status: NotRun, Detail: "no compiler"}) {
		t.Fatalf("tool failed = %+v", got)
	}
	if got := Classify(-1, nil, ""); got.Detail != "exit by signal, " {
		t.Fatalf("signal detail = %q", got.Detail)
	}
}

func TestParseModeDefaultsToReport(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  Mode
	}{{"", ModeReport}, {"report", ModeReport}, {"off", ModeOff}, {"require", ModeRequire}} {
		got, err := ParseMode(tc.value)
		if err != nil || got != tc.want {
			t.Fatalf("ParseMode(%q) = %q, %v; want %q", tc.value, got, err, tc.want)
		}
	}
	if _, err := ParseMode("sometimes"); err == nil || !strings.Contains(err.Error(), "anneal must be off, report or require") {
		t.Fatalf("invalid mode error = %v", err)
	}
}

func TestProofNamedByAndWholeCrate(t *testing.T) {
	proof := NewProof(false, true, UpstreamEnv)
	if proof.Tool() != "cargo-anneal" || proof.Scope() != "the functions "+Request+" selects, against its own spec" {
		t.Fatalf("proof = %+v tool=%q scope=%q", proof, proof.Tool(), proof.Scope())
	}
	if got := proof.RestsOn(); !reflect.DeepEqual(got, []string{"spec:" + Request, "program-named-by:" + UpstreamEnv}) {
		t.Fatalf("rests on = %q", got)
	}
	if scope := NewProof(true, false, "").Scope(); scope != "the whole crate, against its own spec" {
		t.Fatalf("whole scope = %q", scope)
	}
}

func TestReportKeepsReportModePassingAndNotRunSkipped(t *testing.T) {
	dir := t.TempDir()
	check := Report(Outcome{Status: NotRun, Detail: "exit 2, x"}, ModeReport, dir, true)
	if check == nil || !check.Passed || !check.Skipped || !strings.HasPrefix(check.Detail, "warning: could not run:") {
		t.Fatalf("report not_run = %+v", check)
	}
	check = Report(Outcome{Status: Unsupported, Detail: "x: y"}, ModeRequire, dir, true)
	if check == nil || check.Passed || check.Skipped || check.Detail != "not supported for this code: x: y" {
		t.Fatalf("require unsupported = %+v", check)
	}
	if !strings.Contains(check.OwnerOptions, `"anneal": "require"`) {
		t.Fatalf("owner options = %q", check.OwnerOptions)
	}
	check = Report(Outcome{Status: NotRun, Detail: "exit 2"}, ModeRequire, dir, true)
	if check == nil || check.Passed || check.Skipped || check.Detail != "could not run: exit 2" {
		t.Fatalf("require not_run = %+v", check)
	}
}

func TestLimitsAreBounded(t *testing.T) {
	if got := Count(1, "`unsafe` use"); got != "1 `unsafe` use" {
		t.Fatalf("singular count = %q", got)
	}
	if got := Count(2, "`unsafe` use"); got != "2 `unsafe` uses" {
		t.Fatalf("plural count = %q", got)
	}
	long := strings.Repeat("é", 400) + "\nsecond"
	got := Classify(3, nil, long)
	if want := "exit 3, " + strings.Repeat("é", 300); got.Detail != want {
		t.Fatalf("bounded stderr = %q (len %d)", got.Detail, len([]rune(got.Detail)))
	}
}

func TestReportAttachesProvenClaimFromProof(t *testing.T) {
	check := Report(
		Outcome{Status: Verified, Detail: "verified (crate_verified); receipt in " + Receipt},
		ModeReport, t.TempDir(), true, UpstreamEnv,
	)
	if check.Outcome != ClaimPassed || check.Reason != "" || len(check.Claims) != 1 {
		t.Fatalf("verified check = %+v", check)
	}
	claim := check.Claims[0]
	if claim.ID() != Name || claim.Against() != AgainstSpec || claim.Outcome() != ClaimPassed ||
		claim.Level() != LevelProven || claim.Tool() != "cargo-anneal" || claim.Reason() != "" {
		t.Fatalf("proven claim = %+v", claim)
	}
	if claim.Scope() != "the whole crate, against its own spec" {
		t.Fatalf("proven scope = %q", claim.Scope())
	}
	if want := []string{"spec:" + Request, "program-named-by:" + UpstreamEnv}; !reflect.DeepEqual(claim.Assumptions(), want) {
		t.Fatalf("proven assumptions = %q, want %q", claim.Assumptions(), want)
	}
	assumptions := claim.Assumptions()
	assumptions[0] = "changed"
	if claim.Assumptions()[0] != "spec:"+Request {
		t.Fatal("claim assumptions expose the stored slice")
	}
}

func TestReportClaimsStayUnknownUnlessProven(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		name       string
		outcome    Outcome
		reason     string
		report     ClaimOutcome
		required   ClaimOutcome
		wantReason string
	}{
		{"unsupported", Outcome{Status: Unsupported, Detail: "f: type"}, "Anneal does not support this code", ClaimUnsupported, ClaimFailed, "refuses this code"},
		{"failed", Outcome{Status: Failed, Detail: "proof_failed in phase `audit`: x"}, "Anneal did not accept it", ClaimWarning, ClaimFailed, "fix the code"},
		{"not run", Outcome{Status: NotRun, Detail: "exit 2"}, "Anneal could not run", ClaimNotRun, ClaimFailed, "cargo anneal setup"},
		{"unknown", Outcome{Status: Status("other"), Detail: "x"}, "Anneal could not run", ClaimNotRun, ClaimFailed, "cargo anneal setup"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			check := Report(tc.outcome, ModeReport, dir, false)
			claim := check.Claims[0]
			if check.Outcome != tc.report || check.Reason != tc.reason || claim.Outcome() != tc.report ||
				claim.Level() != LevelUnknown || claim.Against() != AgainstSpec || claim.Reason() != tc.reason ||
				claim.Scope() != "what Anneal checks of the `unsafe` code" || claim.Tool() != "" {
				t.Fatalf("warning claim = %+v", claim)
			}
			check = Report(tc.outcome, ModeRequire, dir, false)
			claim = check.Claims[0]
			if check.Outcome != tc.required || claim.Outcome() != tc.report || claim.Level() != LevelUnknown ||
				!strings.Contains(check.Fix, tc.wantReason) {
				t.Fatalf("required claim = %+v, fix=%q", claim, check.Fix)
			}
		})
	}
}

func TestClaimConstructorsAndNilProofAreBounded(t *testing.T) {
	claim := ProvenClaim("x", nil)
	if claim.Level() != LevelProven || claim.Scope() != "" || claim.Tool() != "" || len(claim.Assumptions()) != 0 {
		t.Fatalf("nil proof claim = %+v", claim)
	}
	for _, claim := range []Claim{
		UnsupportedClaim("x", AgainstSpec, "scope", "why"),
		WarningClaim("x", AgainstSpec, "scope", "why"),
		NotRunClaim("x", AgainstSpec, "scope", "why"),
	} {
		if claim.Level() != LevelUnknown || claim.Reason() != "why" || claim.Scope() != "scope" || claim.Outcome() == ClaimPassed {
			t.Fatalf("unknown claim = %+v", claim)
		}
	}
}

func TestReadReceiptIsBoundedValidUTF8JSON(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "receipt.json")
	base := `{"status":"selected_unit_verified"}`
	write := func(raw []byte) {
		t.Helper()
		if err := os.WriteFile(path, raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	atLimit := base + strings.Repeat(" ", maxReceipt-len(base))
	write([]byte(atLimit))
	if got := readReceipt(path); got["status"] != "selected_unit_verified" {
		t.Fatalf("receipt at the limit = %#v", got)
	}
	overLimit := base + strings.Repeat(" ", maxReceipt+1-len(base))
	write([]byte(overLimit))
	if got := readReceipt(path); got != nil {
		t.Fatalf("receipt over the limit = %#v, want nil", got)
	}
	write([]byte("{\"status\":\"\xff\"}"))
	if got := readReceipt(path); got != nil {
		t.Fatalf("receipt with invalid UTF-8 = %#v, want nil", got)
	}
}

func TestReceiptKeepsEmptyPhaseAndEmptyHintDistinctFromMissing(t *testing.T) {
	receipt := map[string]any{
		"status": "proof_failed",
		"phase":  "",
		"detail": "type mismatch",
		"hint":   "",
	}
	got := Classify(1, receipt, "")
	want := Outcome{Status: Failed, Detail: "proof_failed in phase ``: type mismatch\nhint: "}
	if got != want {
		t.Fatalf("empty phase/hint = %+v, want %+v", got, want)
	}
	got = Classify(1, map[string]any{"status": "proof_failed", "detail": "type mismatch"}, "")
	want = Outcome{Status: Failed, Detail: "proof_failed in phase `?`: type mismatch"}
	if got != want {
		t.Fatalf("missing phase/hint = %+v, want %+v", got, want)
	}
	if got := Errors(map[string]any{"detail": "x", "hint": 3}); got != "x" {
		t.Fatalf("non-string hint = %q", got)
	}
}
