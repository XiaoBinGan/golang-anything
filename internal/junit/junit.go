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
	Cases    []testcase `xml:"testcase"`
}
type testcase struct {
	Classname string `xml:"classname,attr,omitempty"`
	Name      string `xml:"name,attr"`
	Failure   string `xml:"failure,omitempty"`
}

// GateCheck is one already-decided gate check. The JUnit report copies the verdict; it never
// reruns the gate or re-derives which cases failed.
type GateCheck struct {
	Name   string
	Passed bool
	Detail string
	Fix    string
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

// FromGateChecks builds one testcase per gate check. A failed check's detail and fix are the
// failure message, so CI shows the same advice the gate printed without rerunning it.
func FromGateChecks(checks []GateCheck) []byte {
	suite := testsuite{Name: "golang-anything gate", Tests: len(checks)}
	for _, check := range checks {
		tc := testcase{Classname: "golang-anything.gate", Name: check.Name}
		if !check.Passed {
			message := check.Detail
			if check.Fix != "" {
				if message != "" {
					message += "\n"
				}
				message += "fix: " + check.Fix
			}
			tc.Failure = message
			suite.Failures++
		}
		suite.Cases = append(suite.Cases, tc)
	}
	raw, _ := xml.MarshalIndent(suite, "", "  ")
	return append([]byte(xml.Header), append(raw, '\n')...)
}
