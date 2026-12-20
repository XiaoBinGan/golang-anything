// Package result reads saved JSON results and applies JSON pointers and simple array slicing.
package result

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// LoadFrom reads <dir>/<id>.json. The id must be one plain file name: an empty id, a
// path separator or ".." could read a file outside dir and is refused.
func LoadFrom(dir, id string) (any, error) {
	if id == "" {
		return nil, fmt.Errorf("result: empty result id")
	}
	if strings.ContainsAny(id, `/\`) || strings.Contains(id, "..") {
		return nil, fmt.Errorf("result: id %q must be a plain file name", id)
	}
	raw, err := os.ReadFile(filepath.Join(dir, id+".json"))
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	// A saved result is one JSON value. Trailing bytes after it are a tampered or
	// truncated file, not a second value to ignore.
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, fmt.Errorf("result: %s: trailing data after the JSON value", id)
		}
		return nil, fmt.Errorf("result: %s: trailing data after the JSON value: %w", id, err)
	}
	return v, nil
}

// Pointer follows an RFC 6901 JSON pointer through maps and arrays. The empty
// pointer is the whole document; "/" addresses the member with the empty key.
func Pointer(v any, ptr string) (any, error) {
	if ptr == "" {
		return v, nil
	}
	if !strings.HasPrefix(ptr, "/") {
		return nil, fmt.Errorf("result: pointer must start with /: %q", ptr)
	}
	for _, part := range strings.Split(ptr[1:], "/") {
		part = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
		switch x := v.(type) {
		case map[string]any:
			next, ok := x[part]
			if !ok {
				return nil, fmt.Errorf("result: pointer %q: missing %q", ptr, part)
			}
			v = next
		case []any:
			if part == "" || (len(part) > 1 && part[0] == '0') {
				return nil, fmt.Errorf("result: pointer %q: bad index %q", ptr, part)
			}
			i, err := strconv.Atoi(part)
			if err != nil || i < 0 || i >= len(x) {
				return nil, fmt.Errorf("result: pointer %q: bad index %q", ptr, part)
			}
			v = x[i]
		default:
			return nil, fmt.Errorf("result: pointer %q: cannot descend into %T", ptr, v)
		}
	}
	return v, nil
}

// Slice applies offset/limit to an array result. Negative values are refused rather
// than silently treated as "from the start" or "all".
func Slice(v any, offset, limit int) (any, error) {
	if offset < 0 {
		return nil, fmt.Errorf("result: offset must not be negative: %d", offset)
	}
	if limit < 0 {
		return nil, fmt.Errorf("result: limit must not be negative: %d", limit)
	}
	arr, ok := v.([]any)
	if !ok {
		if offset != 0 || limit != 0 {
			return nil, fmt.Errorf("result: offset/limit need an array result, got %T", v)
		}
		return v, nil
	}
	if offset >= len(arr) {
		return []any{}, nil
	}
	arr = arr[offset:]
	if limit > 0 && limit < len(arr) {
		arr = arr[:limit]
	}
	return arr, nil
}
