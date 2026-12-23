package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// shadowHeaderRules are the recording's rules for one method and full request target. A noisy
// header varies between two original runs, so only its presence is compared. An optional header
// may be absent from either side.
type shadowHeaderRules struct {
	optional map[string]bool
	noisy    map[string]bool
}

// shadowHeaderRuleIndex scopes header rules the way upstream's shadow_headers does: first by
// method, then by the recorded path with its query. Query and route variants do not share rules.
type shadowHeaderRuleIndex map[string]map[string]shadowHeaderRules

func (index shadowHeaderRuleIndex) forRequest(method, target string) shadowHeaderRules {
	if paths, ok := index[method]; ok {
		if rules, ok := paths[target]; ok {
			return rules
		}
	}
	return shadowHeaderRules{}
}

type shadowHeaderCase struct {
	method   string
	path     string
	headers  map[string]string
	optional []string
	literals map[string]bool
}

// loadShadowHeaderRules reads the response-header rules from the app's HTTP cases. A missing,
// unreadable or malformed case folder yields no rules, matching upstream's
// `load_specs(...).unwrap_or_default()`: a wrong recording may cause extra differences, never
// hide one.
func loadShadowHeaderRules(repo string) shadowHeaderRuleIndex {
	dir := filepath.Join(CasesDir(repo), HTTPDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	paths := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".toml") {
			continue
		}
		paths = append(paths, filepath.Join(dir, entry.Name()))
	}
	sort.Slice(paths, func(i, j int) bool {
		return strings.TrimSuffix(filepath.Base(paths[i]), ".toml") <
			strings.TrimSuffix(filepath.Base(paths[j]), ".toml")
	})
	index := shadowHeaderRuleIndex{}
	for _, path := range paths {
		spec, err := parseShadowHeaderCase(path)
		if err != nil {
			return nil
		}
		pathsByTarget := index[spec.method]
		if pathsByTarget == nil {
			pathsByTarget = map[string]shadowHeaderRules{}
			index[spec.method] = pathsByTarget
		}
		rules := pathsByTarget[spec.path]
		if rules.optional == nil {
			rules.optional = map[string]bool{}
		}
		if rules.noisy == nil {
			rules.noisy = map[string]bool{}
		}
		for _, name := range spec.optional {
			rules.optional[strings.ToLower(name)] = true
		}
		for name, value := range spec.headers {
			lower := strings.ToLower(name)
			if strings.Contains(value, "[..]") && !spec.literals["header "+lower] {
				rules.noisy[lower] = true
			}
		}
		pathsByTarget[spec.path] = rules
	}
	return index
}

// parseShadowHeaderCase extracts only what shadow headers need from an HTTP case. Other tables
// and fields (flow, bodies, effects) are outside this reader and do not affect its rules.
func parseShadowHeaderCase(path string) (shadowHeaderCase, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return shadowHeaderCase{}, err
	}
	spec := shadowHeaderCase{
		method:   "GET",
		headers:  map[string]string{},
		literals: map[string]bool{},
	}
	section := ""
	seenPath, seenStatus := false, false
	for lineIndex, rawLine := range strings.Split(string(raw), "\n") {
		lineNo := lineIndex + 1
		line := strings.TrimSpace(strings.TrimSuffix(rawLine, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			if !strings.HasSuffix(line, "]") {
				return shadowHeaderCase{}, fmt.Errorf("line %d: invalid section", lineNo)
			}
			section = strings.TrimSpace(line[1 : len(line)-1])
			continue
		}
		keyRaw, valueRaw, ok := strings.Cut(line, "=")
		if !ok {
			return shadowHeaderCase{}, fmt.Errorf("line %d: expected key = value", lineNo)
		}
		keyRaw = strings.TrimSpace(keyRaw)
		valueRaw = strings.TrimSpace(valueRaw)
		if !validTOMLKey(keyRaw) || valueRaw == "" {
			return shadowHeaderCase{}, fmt.Errorf("line %d: invalid TOML field", lineNo)
		}
		key := keyRaw
		if len(keyRaw) >= 2 && (keyRaw[0] == '"' || keyRaw[0] == '\'') {
			decoded, err := parseTOMLString(keyRaw)
			if err != nil {
				return shadowHeaderCase{}, fmt.Errorf("line %d: invalid field name", lineNo)
			}
			key = decoded
		}
		switch section {
		case "request":
			switch key {
			case "method":
				value, err := parseHTTPReplayTOMLString(valueRaw)
				if err != nil || !isHTTPToken(value) {
					return shadowHeaderCase{}, fmt.Errorf("line %d: invalid method", lineNo)
				}
				spec.method = value
			case "path":
				value, err := parseHTTPReplayTOMLString(valueRaw)
				if err != nil {
					return shadowHeaderCase{}, fmt.Errorf("line %d: path must be a string", lineNo)
				}
				spec.path = value
				seenPath = true
			}
		case "response":
			switch key {
			case "status":
				value, err := strconv.Atoi(strings.ReplaceAll(valueRaw, "_", ""))
				if err != nil || value < 0 || value > 65535 {
					return shadowHeaderCase{}, fmt.Errorf("line %d: invalid status", lineNo)
				}
				seenStatus = true
			case "optional_headers":
				names, err := parseHTTPReplayStringArray(valueRaw)
				if err != nil {
					return shadowHeaderCase{}, fmt.Errorf("line %d: invalid optional_headers", lineNo)
				}
				for _, name := range names {
					if !isHTTPToken(name) {
						return shadowHeaderCase{}, fmt.Errorf("line %d: invalid optional header name", lineNo)
					}
					spec.optional = append(spec.optional, strings.ToLower(name))
				}
			case "literal":
				fields, err := parseHTTPReplayStringArray(valueRaw)
				if err != nil {
					return shadowHeaderCase{}, fmt.Errorf("line %d: invalid literal fields", lineNo)
				}
				for _, field := range fields {
					lower := strings.ToLower(field)
					if lower != "body" && lower != "effects" &&
						!(strings.HasPrefix(lower, "header ") && len(lower) > len("header ")) {
						return shadowHeaderCase{}, fmt.Errorf("line %d: unknown literal response field", lineNo)
					}
					spec.literals[lower] = true
				}
			}
		case "response.headers":
			if err := addHTTPReplayHeader(spec.headers, key, valueRaw); err != nil {
				return shadowHeaderCase{}, fmt.Errorf("line %d: %w", lineNo, err)
			}
		}
	}
	if !seenPath {
		return shadowHeaderCase{}, errors.New("missing request.path")
	}
	if !seenStatus {
		return shadowHeaderCase{}, errors.New("missing response.status")
	}
	return spec, nil
}
