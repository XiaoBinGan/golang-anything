// Package junit writes a small JUnit XML summary of recorded-case results.
package junit

import (
	"encoding/xml"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/diff"
)

type testsuite struct {
	XMLName  xml.Name   `xml:"testsuite"`
	Name     string     `xml:"name,attr"`
	Tests    int        `xml:"tests,attr"`
	Failures int        `xml:"failures,attr"`
	Errors   int        `xml:"errors,attr"`
	Cases    []testcase `xml:"testcase"`
}
type testcase struct {
	Classname string `xml:"classname,attr,omitempty"`
	Name      string `xml:"name,attr"`
	Failure   string `xml:"failure,omitempty"`
}

// GateCheck is one already-decided gate check. The JUnit report copies the verdict; it never
// reruns the gate or re-derives which cases failed. Detail and Fix remain available to callers
// that describe the verdict, but are deliberately not copied into XML: CI needs the check's
// name and state, not recorded inputs, private commands, or other diagnostics.
type GateCheck struct {
	Name    string
	Passed  bool
	Skipped bool
	Detail  string
	Fix     string
}

// FromDiff builds a suite with one testcase per function and failure messages for mismatches.
func FromDiff(out diff.Outcome) []byte {
	failures := map[string][]string{}
	for _, m := range out.Mismatch {
		failures[m.Fn] = append(failures[m.Fn], fmt.Sprintf("%s: %s", m.Why, m.Expected))
	}
	var names []string
	for fn := range out.PerFn {
		names = append(names, fn)
	}
	for fn := range failures {
		if _, ok := out.PerFn[fn]; !ok {
			names = append(names, fn)
		}
	}
	sort.Strings(names)
	suite := testsuite{Name: "golang-anything", Tests: len(names)}
	for _, fn := range names {
		tc := testcase{Name: fn}
		if len(failures[fn]) > 0 {
			tc.Failure = strings.Join(failures[fn], "\n")
			suite.Failures++
		}
		suite.Cases = append(suite.Cases, tc)
	}
	raw, _ := xml.MarshalIndent(suite, "", "  ")
	return append([]byte(xml.Header), append(raw, '\n')...)
}

// Write writes a JUnit report for out to path.
func Write(path string, out diff.Outcome) error {
	return os.WriteFile(path, FromDiff(out), 0o644)
}

// FromGateChecks builds one testcase per gate check. Failures carry only the stable gate
// message, never the check's detail or fix, so a converted report cannot replay or leak the
// diagnostics that were saved beside the verdict. Skipped checks are passed checks in a gate
// verdict; JUnit records that state so CI does not count them as tests that ran.
func FromGateChecks(checks []GateCheck) []byte {
	var out strings.Builder
	fmt.Fprintf(&out, "%s<testsuite name=\"golang-anything gate\" tests=\"%d\" failures=\"%d\" errors=\"0\"",
		xml.Header, len(checks), gateFailureCount(checks))
	if skipped := gateSkippedCount(checks); skipped > 0 {
		fmt.Fprintf(&out, " skipped=\"%d\"", skipped)
	}
	out.WriteString(">\n")
	for _, check := range checks {
		out.WriteString("  <testcase classname=\"golang-anything.gate\" name=\"")
		out.WriteString(xmlAttr(check.Name))
		out.WriteString("\"")
		switch {
		case !check.Passed:
			out.WriteString("><failure message=\"Gate check failed\"/></testcase>\n")
		case check.Skipped:
			out.WriteString("><skipped/></testcase>\n")
		default:
			out.WriteString("/>\n")
		}
	}
	out.WriteString("</testsuite>\n")
	return []byte(out.String())
}

func gateFailureCount(checks []GateCheck) int {
	failures := 0
	for _, check := range checks {
		if !check.Passed {
			failures++
		}
	}
	return failures
}

func gateSkippedCount(checks []GateCheck) int {
	skipped := 0
	for _, check := range checks {
		if check.Passed && check.Skipped {
			skipped++
		}
	}
	return skipped
}

// xmlAttr escapes the five XML attribute entities by name, matching the gate converter's
// output. encoding/xml would use numeric references for quotes and apostrophes, which is valid
// XML but not byte-compatible with the reports the Go implementation is replacing.
func xmlAttr(value string) string {
	return strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		"\"", "&quot;",
		"'", "&apos;",
	).Replace(value)
}
