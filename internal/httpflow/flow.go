// Package httpflow holds the bounded response-flow core used by HTTP replay:
// capture scalar JSON response values, substitute earlier captures into later
// local request paths, and validate the resulting dependency graph before any
// request runs.
package httpflow

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Flow is the per-request contract for a response-flow step. ExpectStatus is
// required; Capture maps new binding names to JSON pointers in the response,
// and ResponseRefs maps response pointers to bindings captured earlier (or in
// the same step).
type Flow struct {
	ExpectStatus uint16            `json:"expect_status"`
	Capture      map[string]string `json:"capture,omitempty"`
	ResponseRefs map[string]string `json:"response_refs,omitempty"`
}

// UnmarshalJSON enforces the upstream shape: an object with a required integer
// expect_status, optional string maps, and no unknown or null fields. Duplicate
// keys, including escaped spellings of the same key, are rejected.
func (f *Flow) UnmarshalJSON(data []byte) error {
	value, err := parseJSON(data)
	if err != nil {
		return err
	}
	if value.kind != jsonObject {
		return errors.New("flow must be an object")
	}
	var next Flow
	seenStatus := false
	for _, field := range value.fields {
		switch field.key {
		case "expect_status":
			status, err := uint16Status(field.value)
			if err != nil {
				return err
			}
			next.ExpectStatus = status
			seenStatus = true
		case "capture":
			next.Capture, err = stringMap(field.value, "flow.capture")
			if err != nil {
				return err
			}
		case "response_refs":
			next.ResponseRefs, err = stringMap(field.value, "flow.response_refs")
			if err != nil {
				return err
			}
		default:
			return fmt.Errorf("unknown flow field %s", field.key)
		}
	}
	if !seenStatus {
		return errors.New("missing field `expect_status`")
	}
	if next.Capture == nil {
		next.Capture = map[string]string{}
	}
	if next.ResponseRefs == nil {
		next.ResponseRefs = map[string]string{}
	}
	*f = next
	return nil
}

func uint16Status(value *jsonValue) (uint16, error) {
	if value.kind != jsonNumber || strings.ContainsAny(value.text, ".eE") {
		return 0, errors.New("flow.expect_status must be an integer")
	}
	if strings.HasPrefix(value.text, "-") {
		return 0, errors.New("flow.expect_status must be an integer in 0..65535")
	}
	n, err := strconv.ParseUint(value.text, 10, 16)
	if err != nil {
		return 0, errors.New("flow.expect_status must be an integer in 0..65535")
	}
	return uint16(n), nil
}

func stringMap(value *jsonValue, field string) (map[string]string, error) {
	if value.kind != jsonObject {
		return nil, fmt.Errorf("%s must be a table", field)
	}
	out := make(map[string]string, len(value.fields))
	for _, entry := range value.fields {
		if entry.value.kind != jsonString {
			return nil, fmt.Errorf("%s values must be strings", field)
		}
		out[entry.key] = entry.value.text
	}
	return out, nil
}

func identifier(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		b := name[i]
		if b == '_' || ('a' <= b && b <= 'z') || ('A' <= b && b <= 'Z') || (i > 0 && '0' <= b && b <= '9') {
			continue
		}
		return false
	}
	return true
}

func checkPointer(pointer string) error {
	if !strings.HasPrefix(pointer, "/") {
		return errors.New("a response pointer must start with /")
	}
	for i := 0; i < len(pointer); i++ {
		if pointer[i] != '~' {
			continue
		}
		if i+1 >= len(pointer) || (pointer[i+1] != '0' && pointer[i+1] != '1') {
			return errors.New("invalid JSON pointer escape")
		}
		i++
	}
	return nil
}

// pathRef is one {{name}} placeholder and its byte range in a request path.
type pathRef struct {
	start, end int
	name       string
}

// pathRefs finds placeholders that occupy complete path segments before the
// query. Delimiters in the query or fragment are not bindings; unbalanced
// path delimiters and partial segments are refused rather than guessed at.
func pathRefs(path string) ([]pathRef, error) {
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
		return nil, errors.New("flow path must be local")
	}
	query := len(path)
	if at := strings.IndexAny(path, "?#"); at >= 0 {
		query = at
	}
	var refs []pathRef
	pos := 0
	for {
		rel := strings.Index(path[pos:], "{{")
		if rel < 0 {
			break
		}
		start := pos + rel
		limit := start
		if query < limit {
			limit = query
		}
		if strings.Contains(path[pos:limit], "}}") {
			return nil, errors.New("unmatched path binding delimiter")
		}
		closeAt := strings.Index(path[start+2:], "}}")
		if closeAt < 0 {
			return nil, errors.New("unclosed path binding")
		}
		end := start + 2 + closeAt + 2
		name := path[start+2 : end-2]
		if !identifier(name) {
			return nil, errors.New("invalid path binding name")
		}
		beforeOK := start > 0 && path[start-1] == '/'
		afterOK := end == len(path) || path[end] == '/' || path[end] == '?' || path[end] == '#'
		if !(start < query && beforeOK && afterOK) {
			return nil, errors.New("a path binding must occupy one complete path segment")
		}
		refs = append(refs, pathRef{start: start, end: end, name: name})
		pos = end
	}
	if pos <= query && strings.Contains(path[pos:query], "}}") {
		return nil, errors.New("unmatched path binding delimiter")
	}
	return refs, nil
}

// References returns the unique JSON pointer to binding-name mapping described
// by Capture and ResponseRefs. Two different names at one pointer conflict.
func (f Flow) References() (map[string]string, error) {
	refs := make(map[string]string, len(f.Capture)+len(f.ResponseRefs))
	for _, name := range sortedKeys(f.Capture) {
		pointer := f.Capture[name]
		if previous, ok := refs[pointer]; ok && previous != name {
			return nil, fmt.Errorf("conflicting response bindings at %s", pointer)
		}
		refs[pointer] = name
	}
	for _, pointer := range sortedKeys(f.ResponseRefs) {
		name := f.ResponseRefs[pointer]
		if previous, ok := refs[pointer]; ok && previous != name {
			return nil, fmt.Errorf("conflicting response bindings at %s", pointer)
		}
		refs[pointer] = name
	}
	return refs, nil
}

// Validate checks one flow step in sequence. names starts with every binding
// captured by earlier steps and gains this step's captures on success. A nil
// names map still validates this step, but cannot report duplicates against
// earlier steps.
func (f Flow) Validate(path string, names map[string]struct{}) error {
	if f.ExpectStatus < 100 || f.ExpectStatus > 599 {
		return errors.New("invalid flow.expect_status")
	}
	refs, err := pathRefs(path)
	if err != nil {
		return err
	}
	for _, ref := range refs {
		if _, ok := names[ref.name]; !ok {
			return fmt.Errorf("path binding %s has no earlier capture (cases run in name order)", ref.name)
		}
	}
	seen := make(map[string]struct{}, len(names)+len(f.Capture))
	for name := range names {
		seen[name] = struct{}{}
	}
	var added []string
	for _, name := range sortedKeys(f.Capture) {
		pointer := f.Capture[name]
		if !identifier(name) {
			return errors.New("invalid capture name")
		}
		if err := checkPointer(pointer); err != nil {
			return err
		}
		if _, exists := seen[name]; exists {
			return fmt.Errorf("duplicate capture %s", name)
		}
		seen[name] = struct{}{}
		added = append(added, name)
	}
	references, err := f.References()
	if err != nil {
		return err
	}
	for _, pointer := range sortedKeys(references) {
		name := references[pointer]
		if err := checkPointer(pointer); err != nil {
			return err
		}
		if _, ok := seen[name]; !ok {
			return fmt.Errorf("response reference %s has no capture", name)
		}
	}
	if names != nil {
		for _, name := range added {
			names[name] = struct{}{}
		}
	}
	return nil
}

// MarshalJSON keeps the upstream omitted-empty-map shape.
func (f Flow) MarshalJSON() ([]byte, error) {
	type plain Flow
	return json.Marshal(plain(f))
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
