package junit

import (
	"encoding/xml"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/diff"
)

func TestFromDiff(t *testing.T) {
	out := diff.Outcome{PerFn: map[string]int{"f": 2, "g": 1}, Mismatch: []diff.Mismatch{{Fn: "g", Why: "wrong"}}}
	raw := string(FromDiff(out))
	if !strings.Contains(raw, `tests="2"`) || !strings.Contains(raw, `failures="1"`) || !strings.Contains(raw, `name="g"`) {
		t.Fatalf("junit = %s", raw)
	}
}

func TestFromGateChecksCopiesOnlyVerdictAndNames(t *testing.T) {
	checks := []GateCheck{
		{Name: "passing", Passed: true, Detail: "PRIVATE passing detail", Fix: "PRIVATE passing fix"},
		{Name: "failing", Passed: false, Detail: "PRIVATE recorded input", Fix: "PRIVATE command"},
		{Name: "a & b < \"x\"> '", Passed: true},
	}
	raw := string(FromGateChecks(checks))
	for _, want := range []string{
		`<?xml version="1.0" encoding="UTF-8"?>`,
		`<testsuite name="golang-anything gate" tests="3" failures="1" errors="0">`,
		`<testcase classname="golang-anything.gate" name="passing"/>`,
		`<testcase classname="golang-anything.gate" name="failing"><failure message="Gate check failed"/></testcase>`,
		`name="a &amp; b &lt; &quot;x&quot;&gt; &apos;"`,
		"</testsuite>\n",
	} {
		if !strings.Contains(raw, want) {
			t.Errorf("gate JUnit missing %q:\n%s", want, raw)
		}
	}
	if strings.Contains(raw, "PRIVATE") || strings.Contains(raw, "fix:") {
		t.Fatalf("gate JUnit leaked diagnostics:\n%s", raw)
	}
	if strings.Count(raw, "<testcase ") != len(checks) || strings.Count(raw, "<failure ") != 1 {
		t.Fatalf("gate JUnit case or failure count disagrees:\n%s", raw)
	}
}

func TestFromGateChecksMapsSkippedChecksWithoutClaimingTheyRan(t *testing.T) {
	checks := []GateCheck{
		{Name: "ran", Passed: true},
		{Name: "off", Passed: true, Skipped: true, Detail: "PRIVATE skipped detail"},
		{Name: "broken", Passed: false, Detail: "PRIVATE failure detail"},
		// A contradictory record is never reported as skipped: the failed state wins.
		{Name: "contradictory", Passed: false, Skipped: true, Detail: "PRIVATE contradictory detail"},
	}
	raw := string(FromGateChecks(checks))
	for _, want := range []string{
		`tests="4" failures="2" errors="0" skipped="1"`,
		`<testcase classname="golang-anything.gate" name="ran"/>`,
		`<testcase classname="golang-anything.gate" name="off"><skipped/></testcase>`,
		`<testcase classname="golang-anything.gate" name="broken"><failure message="Gate check failed"/></testcase>`,
		`<testcase classname="golang-anything.gate" name="contradictory"><failure message="Gate check failed"/></testcase>`,
	} {
		if !strings.Contains(raw, want) {
			t.Errorf("gate JUnit missing %q:\n%s", want, raw)
		}
	}
	if strings.Contains(raw, "PRIVATE") {
		t.Fatalf("gate JUnit leaked skipped or failure detail:\n%s", raw)
	}
	var decoded struct {
		Tests    int `xml:"tests,attr"`
		Failures int `xml:"failures,attr"`
		Errors   int `xml:"errors,attr"`
		Skipped  int `xml:"skipped,attr"`
		Cases    []struct {
			Name    string    `xml:"name,attr"`
			Skipped *struct{} `xml:"skipped"`
			Failure *struct {
				Message string `xml:"message,attr"`
			} `xml:"failure"`
		} `xml:"testcase"`
	}
	if err := xml.Unmarshal([]byte(raw), &decoded); err != nil {
		t.Fatalf("gate JUnit is not valid XML: %v\n%s", err, raw)
	}
	if decoded.Tests != 4 || decoded.Failures != 2 || decoded.Errors != 0 || decoded.Skipped != 1 {
		t.Fatalf("gate JUnit counts = %+v, want tests 4 failures 2 errors 0 skipped 1", decoded)
	}
	if len(decoded.Cases) != 4 || decoded.Cases[1].Skipped == nil || decoded.Cases[1].Failure != nil ||
		decoded.Cases[2].Failure == nil || decoded.Cases[2].Failure.Message != "Gate check failed" {
		t.Fatalf("gate JUnit case states = %+v", decoded.Cases)
	}
}
