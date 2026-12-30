package rustguide

import (
	"strings"
	"testing"
)

func ptr(s string) *string { return &s }

func TestTopicsAndDiagnosticsHaveOneRouteAndALocalProbe(t *testing.T) {
	seen := map[string]bool{}
	for _, r := range routes() {
		guide, err := Explain(ptr(r.topic), nil)
		if err != nil {
			t.Fatalf("Explain(%q): %v", r.topic, err)
		}
		if seen[r.topic] {
			t.Errorf("duplicate topic %q", r.topic)
		}
		seen[r.topic] = true
		if !strings.Contains(guide, r.probe) || !strings.Contains(guide, "/"+r.skill+"/SKILL.md") {
			t.Errorf("guide for %q omits its probe or skill link:\n%s", r.topic, guide)
		}
		for _, code := range r.codes {
			if seen[code] {
				t.Errorf("duplicate code %q", code)
			}
			seen[code] = true
			fromCode, err := Explain(ptr(code), nil)
			if err != nil {
				t.Fatalf("Explain(%q): %v", code, err)
			}
			if fromCode != guide {
				t.Errorf("topic %q and code %q produced different guides", r.topic, code)
			}
			errText := "cargo build failed (exit status: 101):\nerror[" + code + "]: example"
			hint, ok := BuildHint(errText)
			if !ok || !strings.Contains(hint, r.skill) || !strings.Contains(hint, code) {
				t.Errorf("BuildHint for %s = %q, %v", code, hint, ok)
			}
		}
	}
}

func TestEveryDomainAddsItsCallerProbeAndSkill(t *testing.T) {
	for _, d := range domains() {
		guide, err := Explain(ptr("E0382"), ptr(d.name))
		if err != nil {
			t.Fatalf("Explain(domain %q): %v", d.name, err)
		}
		for _, want := range []string{"m01-ownership", d.probe, "/domain-" + d.name + "/SKILL.md"} {
			if !strings.Contains(guide, want) {
				t.Errorf("domain %q guide omits %q:\n%s", d.name, want, guide)
			}
		}
	}
}

func TestExplainIndexAndValidation(t *testing.T) {
	index, err := Explain(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"golang-anything docs explain rust <code-or-topic> [--domain <domain>]",
		"ownership", "E0382", "Domains: " + Domains(),
		"golang-anything docs explain rust E0382 --domain web",
	} {
		if !strings.Contains(index, want) {
			t.Errorf("index omits %q:\n%s", want, index)
		}
	}
	if _, err := Explain(nil, ptr("cli")); err == nil || !strings.Contains(err.Error(), "choose a Rust issue") {
		t.Errorf("domain without issue error = %v", err)
	}
	for _, input := range []string{"", "E9999", "E0382abc", "../m01-ownership", "E0382\nexample"} {
		_, issueErr := Explain(ptr(input), nil)
		_, domainErr := Explain(ptr("E0382"), ptr(input))
		if issueErr == nil || domainErr == nil {
			t.Errorf("untrusted input %q was accepted as issue=%v domain=%v", input, issueErr, domainErr)
		}
		if issueErr != nil && strings.Contains(issueErr.Error(), "example") {
			t.Errorf("issue error echoed untrusted input: %v", issueErr)
		}
		if domainErr != nil && strings.Contains(domainErr.Error(), "example") {
			t.Errorf("domain error echoed untrusted input: %v", domainErr)
		}
	}
	// Route matching is ASCII case-insensitive, like eq_ignore_ascii_case.
	if _, err := Explain(ptr("e0382"), nil); err != nil {
		t.Errorf("lowercase code rejected: %v", err)
	}
	// Domain names are exact, not case-folded.
	if _, err := Explain(ptr("E0382"), ptr("Web")); err == nil {
		t.Error("domain matching unexpectedly folded case")
	}
}

func TestOnlyAKnownRustcHeaderSuggestsACommand(t *testing.T) {
	for _, msg := range []string{
		"",
		"error[E0382]: unrelated",
		"cargo build failed:\nerror[E9999]: unknown",
		"cargo build failed:\n  | error[E0502]: quoted\nwarning: E0382",
		"cargo build failed:\nerror[E0382 extra]: test",
		"cargo build failed:\nerror[E0382]",
	} {
		if hint, ok := BuildHint(msg); ok {
			t.Errorf("BuildHint(%q) = %q, want none", msg, hint)
		}
	}
	msg := "cargo build failed:\r\nerror[E9999]: unknown\r\nerror[E0502]: borrow\r\nerror[E0382]: moved"
	hint, ok := BuildHint(msg)
	if !ok {
		t.Fatal("recognized colored/CRLF cargo failure produced no hint")
	}
	if !strings.Contains(hint, "docs explain rust E0502") || strings.Contains(hint, "E0382") {
		t.Errorf("hint did not select the first known error: %s", hint)
	}
}

func TestCargoTailPreservesAColoredHeaderOnce(t *testing.T) {
	header := "\x1b[1m\x1b[91merror[E0382]\x1b[0m\x1b[1m: borrow of moved value\x1b[0m"
	for _, extra := range []int{0, 24, 25, 50} {
		stderr := header + "\n" + strings.Repeat("warning: unused variable\n", extra)
		tail := CargoTail(stderr)
		if got := strings.Count(tail, header); got != 1 {
			t.Errorf("%d warnings: header appears %d times:\n%s", extra, got, tail)
		}
		message := "cargo build failed:\n" + tail
		hint, ok := BuildHint(message)
		if !ok || !strings.Contains(hint, "docs explain rust E0382") {
			t.Errorf("%d warnings: BuildHint(%q) = %q, %v", extra, message, hint, ok)
		}
	}
}

func TestCargoTailKeepsLastLinesAndTheFirstEarlierHeader(t *testing.T) {
	var lines []string
	lines = append(lines, "warning: before", "error[E0502]: first", "error[E0382]: second")
	for i := 0; i < 30; i++ {
		lines = append(lines, "warning: tail")
	}
	lines = append(lines, "last line")
	tail := CargoTail(strings.Join(lines, "\n"))
	if !strings.HasPrefix(tail, "error[E0502]: first\n...\n") {
		t.Errorf("tail did not keep the first earlier diagnostic:\n%s", tail)
	}
	if strings.Contains(tail, "error[E0382]: second") || !strings.HasSuffix(tail, "last line") {
		t.Errorf("tail kept the wrong region:\n%s", tail)
	}
	if got := len(rustLines(tail)); got != 27 {
		t.Errorf("tail has %d lines, want 25 + header + ellipsis", got)
	}
	if got := CargoTail("a\r\nb\r\n"); got != "a\nb" {
		t.Errorf("CRLF lines = %q", got)
	}
	if got := CargoTail(""); got != "" {
		t.Errorf("empty stderr = %q", got)
	}
}

func TestTrimCargoStderrDoesNotPromoteAQuotedErrorOrKeepAnUnboundedHeader(t *testing.T) {
	example := []byte("example: error[E0382]: example only\n")
	example = TrimCargoStderr(example, len("error[E0382]: example only\n"))
	text := string(example)
	if _, ok := BuildHint("cargo build failed:\n" + text); ok {
		t.Errorf("quoted example became a recognized error: %q", text)
	}

	log := []byte("error[E0382]: " + strings.Repeat("x", 4096) + "\nlast line\n")
	log = TrimCargoStderr(log, 128)
	if len(log) > 128 {
		t.Fatalf("trimmed log is %d bytes", len(log))
	}
	if !strings.HasPrefix(string(log), "error[E0382]: ...\n") || !strings.HasSuffix(string(log), "last line\n") {
		t.Errorf("trimmed log lost its bounded header or tail: %q", log)
	}

	colored := []byte("\x1b[1merror[E0382]\x1b[0m: moved\n" + strings.Repeat("warning: unused\n", 100))
	colored = TrimCargoStderr(colored, 128)
	if len(colored) > 128 || !strings.Contains(string(colored), "error[E0382]") {
		t.Errorf("colored header was not preserved within the limit: %q", colored)
	}
}

func TestTrimCargoStderrHandlesEmptyAndTinyLimits(t *testing.T) {
	if got := TrimCargoStderr([]byte("short\n"), 10); string(got) != "short\n" {
		t.Errorf("input within limit changed: %q", got)
	}
	if got := TrimCargoStderr(nil, 0); len(got) != 0 {
		t.Errorf("empty input grew: %q", got)
	}
	for _, limit := range []int{0, 1, 2, 10} {
		got := TrimCargoStderr([]byte("error[E0382]: some text\nlast line\n"), limit)
		if limit < 0 {
			limit = 0
		}
		if len(got) > limit {
			t.Errorf("limit %d: got %d bytes (%q)", limit, len(got), got)
		}
		if _, ok := BuildHint("cargo build failed:\n" + string(got)); ok && !strings.HasPrefix(string(got), "error[") {
			t.Errorf("limit %d promoted a partial line: %q", limit, got)
		}
	}
}
