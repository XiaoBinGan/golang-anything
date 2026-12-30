// Package rustguide holds offline Rust migration checks paired with optional
// actionbook/rust-skills names. It emits only known names and never loads files,
// hooks or instructions from a user's skill tree.
package rustguide

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"
	"sync"
)

const upstream = "https://github.com/actionbook/rust-skills/blob/5c40d3ad785193231b7d0dbfb8e1eb447e5edd94/skills"

type route struct {
	topic string
	codes []string
	skill string
	probe string
}

// A diagnostic suggests a question. It cannot decide the caller's contract.
var routesOnce sync.Once
var routesValue []route

func routes() []route {
	routesOnce.Do(func() {
		routesValue = []route{
			{
				topic: "ownership",
				codes: []string{"E0382", "E0505", "E0507", "E0509"},
				skill: "m01-ownership",
				probe: "Should two handles share writes or hold snapshots? Before adding clone(), write through one handle and read through the other. Repeat in reverse and keep an independent equal value as a control. Check intermediate reads even when the final values match.",
			},
			{
				topic: "lifetime",
				codes: []string{"E0106", "E0515", "E0597", "E0716"},
				skill: "m01-ownership",
				probe: "Who owns the result after the call? Keep a result, reuse or drop the input buffer, then read the result again where the original API allows it. Check whether the caller expects a view or an owned snapshot.",
			},
			{
				topic: "mutability",
				codes: []string{"E0499", "E0502", "E0503", "E0506", "E0594", "E0596"},
				skill: "m03-mutability",
				probe: "Which writes escape the call? Shorten the borrow if possible. Check returned values and caller-visible arguments after success, an early error and a second call on the same object.",
			},
			{
				topic: "traits",
				codes: []string{"E0277", "E0599"},
				skill: "m04-zero-cost",
				probe: "Read the required bound and the concrete receiver. For Send or Sync, also review concurrency. Before substituting a type, compare the same calls through the public interface, including a rejected input.",
			},
			{
				topic: "types",
				codes: []string{"E0308", "E0282", "E0283"},
				skill: "m05-type-driven",
				probe: "Which distinctions survive the conversion? Test the smallest and largest valid values and one invalid value. Compare missing, null and zero separately when callers can distinguish them.",
			},
			{
				topic: "errors",
				codes: []string{"E0004"},
				skill: "m06-error-handling",
				probe: "Which failures do callers distinguish? Trigger each one and compare error type, observable message and side effects. Test recovery with a valid call on the same instance. Avoid silent defaults.",
			},
			{
				topic: "concurrency",
				codes: []string{"E0373"},
				skill: "m07-concurrency",
				probe: "Which operation wins? Pause the first call, finish a second, then release the first. Repeat with cancellation and check intermediate events, final state and duplicate effects.",
			},
			{
				topic: "performance",
				codes: []string{},
				skill: "m10-performance",
				probe: "Confirm which backend ran. Compare the same outputs first, then time the caller and the Rust work separately with bench --explain. Include small and batched inputs and report fallback.",
			},
			{
				topic: "dependencies",
				codes: []string{"E0432", "E0433"},
				skill: "m11-ecosystem",
				probe: "Check the imported path, locked crate version, enabled features and target. Compare one success and one failure on each supported target, including the installed package with optional features off.",
			},
			{
				topic: "lifecycle",
				codes: []string{},
				skill: "m12-lifecycle",
				probe: "Who closes the resource? Trace open, failed use, retry and close. Check that the next caller can acquire it and that cleanup ran exactly once on each exit path.",
			},
			{
				topic: "ffi",
				codes: []string{"E0133"},
				skill: "unsafe-checker",
				probe: "Document ownership, length, encoding and release at the boundary. Prefer a safe wrapper. Test empty and non-ASCII data and repeated calls with valid buffers. Passing examples cannot establish memory safety.",
			},
		}
	})
	return routesValue
}

type domain struct {
	name  string
	probe string
}

var domainsOnce sync.Once
var domainsValue []domain

func domains() []domain {
	domainsOnce.Do(func() {
		domainsValue = []domain{
			{name: "cli", probe: "Compare exit status, stdout and stderr separately, including empty input and a malformed flag."},
			{name: "web", probe: "Compare status, headers and body for a successful request, a redirect and a rejected request."},
			{name: "fintech", probe: "Compare exact totals, currency units and rounding at ties. Replay a repeated operation and count durable entries."},
			{name: "cloud-native", probe: "Interrupt a request after commit but before acknowledgment. Retry it and count downstream effects."},
			{name: "embedded", probe: "Check target limits with an empty buffer, a full buffer and a rejected over-capacity write."},
			{name: "iot", probe: "Replay duplicate and out-of-order messages across a simulated reconnect. Compare device state and emitted events."},
			{name: "ml", probe: "Keep the fixture, preprocessing and seed fixed. Compare output shape, ordering and values within an agreed tolerance."},
		}
	})
	return domainsValue
}

// asciiEqualFold mirrors str::eq_ignore_ascii_case: Unicode confusables do not
// become a route just because strings.EqualFold would accept them.
func asciiEqualFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		x, y := a[i], b[i]
		if 'A' <= x && x <= 'Z' {
			x += 'a' - 'A'
		}
		if 'A' <= y && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}

func routeFor(issue string) (route, bool) {
	for _, r := range routes() {
		if asciiEqualFold(r.topic, issue) {
			return r, true
		}
		for _, code := range r.codes {
			if asciiEqualFold(code, issue) {
				return r, true
			}
		}
	}
	return route{}, false
}

func domainFor(name string) (domain, bool) {
	for _, d := range domains() {
		if d.name == name {
			return d, true
		}
	}
	return domain{}, false
}

// Topics lists the Rust issues accepted by Explain, in table order.
func Topics() string {
	names := make([]string, 0, len(routes()))
	for _, r := range routes() {
		names = append(names, r.topic)
	}
	return strings.Join(names, ", ")
}

// Domains lists the caller checks accepted by Explain, in table order.
func Domains() string {
	names := make([]string, 0, len(domains()))
	for _, d := range domains() {
		names = append(names, d.name)
	}
	return strings.Join(names, ", ")
}

// Explain returns the offline migration check for a Rust diagnostic code or
// topic, optionally followed by one caller-domain check. A nil issue prints the
// index; a non-nil domain without an issue is an error, as upstream.
func Explain(issue, domainName *string) (string, error) {
	if issue == nil {
		if domainName != nil {
			return "", fmt.Errorf("choose a Rust issue before specifying a domain")
		}
		var b strings.Builder
		b.WriteString("golang-anything docs explain rust <code-or-topic> [--domain <domain>]\n\n")
		for _, r := range routes() {
			fmt.Fprintf(&b, "%-13s %-20s %s\n", r.topic, r.skill, strings.Join(r.codes, " "))
		}
		fmt.Fprintf(&b, "\nDomains: %s\nExample: golang-anything docs explain rust E0382 --domain web\n", Domains())
		return b.String(), nil
	}
	r, ok := routeFor(*issue)
	if !ok {
		return "", fmt.Errorf("unknown Rust issue. Run `golang-anything docs explain rust` for supported codes or choose %s", Topics())
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Rust migration check (%s)\n%s\n", r.topic, r.probe)
	skills := []string{r.skill}
	if domainName != nil {
		d, ok := domainFor(*domainName)
		if !ok {
			return "", fmt.Errorf("choose a domain from %s", Domains())
		}
		fmt.Fprintf(&b, "\nFor %s, also check the caller. %s\n", d.name, d.probe)
		skills = append(skills, "domain-"+d.name)
	}
	b.WriteString("\nIf already available, consult these optional actionbook/rust-skills guides for design alternatives. No installation is required.\n")
	for _, skill := range skills {
		fmt.Fprintf(&b, "- [%s](%s/%s/SKILL.md)\n", skill, upstream, skill)
	}
	b.WriteString("\nCapture the behavior on the original first. Keep any checks the bridge cannot express in a caller test. Rebuild the port and rerun diff and gate. A clean build alone cannot verify behavior.\n")
	return b.String(), nil
}

// sgrPattern strips the SGR color sequences Cargo may put around fragments of a
// diagnostic header.
var sgrPatternOnce sync.Once
var sgrPatternCache *regexp.Regexp

// sgrPattern compiles once on first use; zero-value vars keep this package init-task free.
func sgrPattern() *regexp.Regexp {
	sgrPatternOnce.Do(func() { sgrPatternCache = regexp.MustCompile("\x1b\\[[0-9;]*m") })
	return sgrPatternCache
}

// diagnostic accepts only a complete, recognized rustc header at column zero
// after stripping colors. It returns names from the route table, never input.
func diagnostic(line string) (code, skill string, ok bool) {
	if !strings.HasPrefix(line, "error[") && !strings.HasPrefix(line, "\x1b") {
		return "", "", false
	}
	plain := sgrPattern().ReplaceAllString(line, "")
	rest, found := strings.CutPrefix(plain, "error[")
	if !found {
		return "", "", false
	}
	code, _, found = strings.Cut(rest, "]:")
	if !found {
		return "", "", false
	}
	for _, r := range routes() {
		for _, candidate := range r.codes {
			if candidate == code {
				return candidate, r.skill, true
			}
		}
	}
	return "", "", false
}

// rustLines matches str::lines: split on '\n', strip a '\r' only when it
// precedes that '\n', and do not add an empty line after a final terminator.
func rustLines(text string) []string {
	var lines []string
	for start := 0; start < len(text); {
		rel := strings.IndexByte(text[start:], '\n')
		if rel < 0 {
			lines = append(lines, text[start:])
			break
		}
		end := start + rel
		line := text[start:end]
		if strings.HasSuffix(line, "\r") {
			line = line[:len(line)-1]
		}
		lines = append(lines, line)
		start = end + 1
	}
	return lines
}

// CargoTail keeps the last 25 lines and the first recognized diagnostic before
// them. Warnings after a compiler error therefore cannot push the useful header
// out of the report.
func CargoTail(stderr string) string {
	lines := rustLines(stderr)
	if len(lines) == 0 {
		return ""
	}
	start := 0
	if len(lines) > 25 {
		start = len(lines) - 25
	}
	header := ""
	for _, line := range lines[:start] {
		if _, _, ok := diagnostic(line); ok {
			header = line
			break
		}
	}
	tail := lines[start:]
	if header == "" {
		return strings.Join(tail, "\n")
	}
	kept := make([]string, 0, len(tail)+2)
	kept = append(kept, header, "...")
	kept = append(kept, tail...)
	return strings.Join(kept, "\n")
}

// BuildHint turns a failed Cargo build report into a guide command. Only a
// recognized rustc header after a line that marks a failed cargo build
// qualifies; unrelated text, quoted errors and unknown codes stay quiet.
func BuildHint(message string) (string, bool) {
	lines := rustLines(message)
	afterFailure := false
	for _, line := range lines {
		if !afterFailure {
			if strings.Contains(line, "cargo build") && strings.Contains(line, "failed") {
				afterFailure = true
			}
			continue
		}
		if code, skill, ok := diagnostic(line); ok {
			return fmt.Sprintf("For a behavior check, run `golang-anything docs explain rust %s` (optional skill: %s).", code, skill), true
		}
	}
	return "", false
}

// TrimCargoStderr bounds captured Cargo stderr. It preserves one recognized
// diagnostic header ahead of the tail, shortens an oversized header, and
// prevents a cut in the middle of a line from promoting quoted example text to
// a column-zero error on the next report.
func TrimCargoStderr(buf []byte, limit int) []byte {
	if limit < 0 {
		limit = 0
	}
	if len(buf) <= limit {
		return buf
	}
	cut := len(buf) - limit
	start, prefix := 0, 0
	for start < cut {
		rel := bytes.IndexByte(buf[start:], '\n')
		lineLen := len(buf) - start
		if rel >= 0 {
			lineLen = rel + 1
		}
		sampleLen := lineLen
		if sampleLen > 1024 {
			sampleLen = 1024
		}
		sample := buf[start : start+sampleLen]
		if bytes.HasPrefix(sample, []byte("error[")) || (len(sample) > 0 && sample[0] == 0x1b) {
			if code, _, ok := diagnostic(string(sample)); ok {
				if sampleLen < limit && sample[sampleLen-1] == '\n' {
					prefix = sampleLen
					copy(buf[:prefix], buf[start:start+prefix])
				} else {
					short := fmt.Sprintf("error[%s]: ...\n", code)
					if len(short) < limit {
						prefix = len(short)
						copy(buf[:prefix], short)
					}
				}
				break
			}
		}
		start += lineLen
	}
	tail := cut + prefix
	if tail > 0 && tail < len(buf) && buf[tail-1] != '\n' && (buf[tail] == 'e' || buf[tail] == 0x1b) {
		// A partial line must not turn an embedded example into a column-zero error.
		buf[tail] = ' '
	}
	copy(buf[prefix:], buf[tail:])
	return buf[:prefix+len(buf[tail:])]
}
