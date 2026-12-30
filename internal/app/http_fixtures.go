package app

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ErrNoHTTPCases marks a repository whose HTTP case directory is missing or
// holds no capture workflows. Callers use errors.Is to tell "nothing recorded"
// from a malformed fixture that must be reported.
var ErrNoHTTPCases = errors.New("no HTTP cases")

// formatHTTPReplayFixture renders one HTTP capture fixture in the TOML shape
// read by parseHTTPReplayFixture. A flow fixture always carries its
// recorded_path and the non-empty flow tables, in the same order as the
// upstream recorder writes them. Rendering is deterministic so generated
// fixtures can be compared byte for byte.
func formatHTTPReplayFixture(fixture *httpReplayFixture) (string, error) {
	if fixture == nil {
		return "", errors.New("missing HTTP replay fixture")
	}
	if !isHTTPToken(fixture.method) {
		return "", fmt.Errorf("invalid fixture method %q", fixture.method)
	}
	if !validHTTPRecordTarget(fixture.method, fixture.path) {
		return "", fmt.Errorf("invalid fixture path %q", fixture.path)
	}
	if fixture.status < 100 || fixture.status > 999 {
		return "", fmt.Errorf("invalid fixture status %d", fixture.status)
	}
	if fixture.flow != nil && fixture.recordedPath == "" {
		return "", errors.New("a flow case must include its recorded_path")
	}
	var b strings.Builder
	if fixture.flow != nil {
		fmt.Fprintf(&b, "recorded_path = %s\n\n", tomlQuote(fixture.recordedPath))
	}
	b.WriteString("[request]\n")
	fmt.Fprintf(&b, "method = %s\n", tomlQuote(fixture.method))
	fmt.Fprintf(&b, "path = %s\n", tomlQuote(fixture.path))
	switch {
	case fixture.hasBodyFile:
		fmt.Fprintf(&b, "body_file = %s\n", tomlQuote(fixture.bodyFile))
	case fixture.hasBodyBase64:
		fmt.Fprintf(&b, "body_base64 = %s\n", tomlQuote(fixture.bodyBase64))
	case fixture.hasBody || len(fixture.requestBody) > 0:
		fmt.Fprintf(&b, "body = %s\n", tomlQuote(string(fixture.requestBody)))
	}
	if len(fixture.requestHeaders) > 0 {
		b.WriteString("\n[request.headers]\n")
		for _, key := range sortedHTTPFixtureHeaderKeys(fixture.requestHeaders) {
			fmt.Fprintf(&b, "%s = %s\n", tomlQuote(strings.ToLower(key)), tomlQuote(fixture.requestHeaders[key]))
		}
	}
	b.WriteString("\n[response]\n")
	fmt.Fprintf(&b, "status = %d\n", fixture.status)
	if fixture.binary {
		b.WriteString("binary = true\n")
	}
	if len(fixture.literals) > 0 {
		fields := make([]string, 0, len(fixture.literals))
		for field, present := range fixture.literals {
			if present {
				fields = append(fields, field)
			}
		}
		sort.Strings(fields)
		quoted := make([]string, 0, len(fields))
		for _, field := range fields {
			quoted = append(quoted, tomlQuote(field))
		}
		fmt.Fprintf(&b, "literal = [%s]\n", strings.Join(quoted, ", "))
	}
	optional := make([]string, 0, len(fixture.optionalHeaders))
	for header, present := range fixture.optionalHeaders {
		if present {
			optional = append(optional, header)
		}
	}
	sort.Strings(optional)
	quotedOptional := make([]string, 0, len(optional))
	for _, header := range optional {
		quotedOptional = append(quotedOptional, tomlQuote(strings.ToLower(header)))
	}
	fmt.Fprintf(&b, "optional_headers = [%s]\n", strings.Join(quotedOptional, ", "))
	if len(fixture.responseHeaders) > 0 {
		b.WriteString("\n[response.headers]\n")
		for _, key := range sortedHTTPFixtureHeaderKeys(fixture.responseHeaders) {
			fmt.Fprintf(&b, "%s = %s\n", tomlQuote(strings.ToLower(key)), tomlQuote(fixture.responseHeaders[key]))
		}
	}
	if fixture.flow != nil {
		fmt.Fprintf(&b, "\n[flow]\nexpect_status = %d\n", fixture.flow.ExpectStatus)
		if len(fixture.flow.Capture) > 0 {
			b.WriteString("\n[flow.capture]\n")
			for _, key := range sortedHTTPFixtureKeys(fixture.flow.Capture) {
				fmt.Fprintf(&b, "%s = %s\n", tomlQuote(key), tomlQuote(fixture.flow.Capture[key]))
			}
		}
		if len(fixture.flow.ResponseRefs) > 0 {
			b.WriteString("\n[flow.response_refs]\n")
			for _, key := range sortedHTTPFixtureKeys(fixture.flow.ResponseRefs) {
				fmt.Fprintf(&b, "%s = %s\n", tomlQuote(key), tomlQuote(fixture.flow.ResponseRefs[key]))
			}
		}
	}
	return b.String(), nil
}

// sortedHTTPFixtureHeaderKeys orders header names the way the parser stores
// them, so fixtures built with mixed-case header maps still render
// canonically and round-trip byte for byte.
func sortedHTTPFixtureHeaderKeys(values map[string]string) []string {
	keys := sortedHTTPFixtureKeys(values)
	sort.SliceStable(keys, func(i, j int) bool {
		return strings.ToLower(keys[i]) < strings.ToLower(keys[j])
	})
	return keys
}

func sortedHTTPFixtureKeys(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// RecordedHTTPRoutes returns the distinct recorded routes as "METHOD /path"
// without their query, in case-name order. It reads every TOML fixture below
// the HTTP case directory, using recorded_path when present and the request
// path otherwise, matching the upstream route evidence used when lifting a
// recorded server.
func RecordedHTTPRoutes(repo string) ([]string, error) {
	dir := filepath.Join(CasesDir(repo), HTTPDir)
	noCases := fmt.Errorf("%w in %s", ErrNoHTTPCases, dir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, noCases
		}
		return nil, fmt.Errorf("reading HTTP cases in %s: %w", dir, err)
	}
	type caseFile struct {
		name string
		stem string
	}
	files := make([]caseFile, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || filepath.Ext(name) != ".toml" {
			continue
		}
		files = append(files, caseFile{name: name, stem: strings.TrimSuffix(name, ".toml")})
	}
	sort.Slice(files, func(i, j int) bool {
		if files[i].stem != files[j].stem {
			return files[i].stem < files[j].stem
		}
		return files[i].name < files[j].name
	})
	if len(files) == 0 {
		return nil, noCases
	}
	seen := make(map[string]bool, len(files))
	routes := make([]string, 0, len(files))
	for _, file := range files {
		path := filepath.Join(dir, file.name)
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", path, err)
		}
		fixture, err := parseHTTPReplayFixture(file.name, string(raw))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		routePath := fixture.path
		if fixture.recordedPath != "" {
			routePath = fixture.recordedPath
		}
		if at := strings.IndexByte(routePath, '?'); at >= 0 {
			routePath = routePath[:at]
		}
		route := fixture.method + " " + routePath
		if !seen[route] {
			seen[route] = true
			routes = append(routes, route)
		}
	}
	return routes, nil
}
