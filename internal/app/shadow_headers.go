package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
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
	root, err := parseTOMLDocumentMap(string(raw))
	if err != nil {
		return shadowHeaderCase{}, err
	}
	request := tomlTable(root, "request")
	response := tomlTable(root, "response")
	if request == nil {
		return shadowHeaderCase{}, errors.New("missing request.path")
	}
	if response == nil {
		return shadowHeaderCase{}, errors.New("missing response.status")
	}
	if value, ok := request["method"]; ok {
		method, isString := value.(string)
		if !isString || !isHTTPToken(method) {
			return shadowHeaderCase{}, errors.New("invalid method")
		}
		spec.method = method
	}
	pathValue, ok := request["path"].(string)
	if !ok {
		return shadowHeaderCase{}, errors.New("missing request.path")
	}
	spec.path = pathValue
	status, ok := response["status"].(int64)
	if !ok || status < 0 || status > 65535 {
		return shadowHeaderCase{}, errors.New("missing response.status")
	}
	if value, ok := response["optional_headers"]; ok {
		items, isList := value.([]any)
		if !isList {
			return shadowHeaderCase{}, errors.New("invalid optional_headers")
		}
		for _, item := range items {
			name, isString := item.(string)
			if !isString {
				continue // upstream keeps only the strings in this list
			}
			if !isHTTPToken(name) {
				return shadowHeaderCase{}, fmt.Errorf("invalid optional header name %q", name)
			}
			spec.optional = append(spec.optional, strings.ToLower(name))
		}
	}
	if value, ok := response["literal"]; ok {
		items, isList := value.([]any)
		if !isList {
			return shadowHeaderCase{}, errors.New("invalid literal fields")
		}
		for _, item := range items {
			field, isString := item.(string)
			if !isString {
				return shadowHeaderCase{}, errors.New("invalid literal fields")
			}
			lower := strings.ToLower(field)
			if lower != "body" && lower != "effects" &&
				!(strings.HasPrefix(lower, "header ") && len(lower) > len("header ")) {
				return shadowHeaderCase{}, fmt.Errorf("unknown literal response field %q", field)
			}
			spec.literals[lower] = true
		}
	}
	if value, ok := response["headers"]; ok {
		headers, isTable := value.(map[string]any)
		if !isTable {
			// Upstream reads a non-table header value as no headers.
			return spec, nil
		}
		names := make([]string, 0, len(headers))
		for name := range headers {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			if !isHTTPToken(name) {
				return shadowHeaderCase{}, fmt.Errorf("invalid header name %q", name)
			}
			text, _ := headers[name].(string)
			lower := strings.ToLower(name)
			if _, exists := spec.headers[lower]; exists {
				return shadowHeaderCase{}, fmt.Errorf("duplicate header %q", name)
			}
			spec.headers[lower] = text
		}
	}
	return spec, nil
}
