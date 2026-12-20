// Package result reads saved JSON results and applies JSON pointers and simple array slicing.
package result

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// LoadFrom reads <dir>/<id>.json.
func LoadFrom(dir, id string) (any, error) {
	raw, err := os.ReadFile(filepath.Join(dir, id+".json"))
	if err != nil {
		return nil, err
	}
	var v any
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return v, nil
}

// Pointer follows an RFC 6901 JSON pointer through maps and arrays.
func Pointer(v any, ptr string) (any, error) {
	if ptr == "" || ptr == "/" {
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

// Slice applies offset/limit to an array result.
func Slice(v any, offset, limit int) any {
	arr, ok := v.([]any)
	if !ok {
		return v
	}
	if offset < 0 {
		offset = 0
	}
	if offset >= len(arr) {
		return []any{}
	}
	arr = arr[offset:]
	if limit > 0 && limit < len(arr) {
		arr = arr[:limit]
	}
	return arr
}
