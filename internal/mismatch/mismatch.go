// Package mismatch ports the stable case-identity hash from rust-anything's src/mismatch.rs.
package mismatch

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

const (
	offset64 uint64 = 0xcbf29ce484222325
	prime64  uint64 = 0x100000001b3
)

func fnv(b []byte) uint64 {
	h := offset64
	for _, c := range b {
		h ^= uint64(c)
		h *= prime64
	}
	return h
}

// Hash returns the 16-hex-digit FNV-64 of a value's canonical JSON (sorted object keys).
func Hash(v any) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		raw, _ := json.Marshal(v)
		return fmt.Sprintf("%016x", fnv(raw))
	}
	raw := bytes.TrimSuffix(b.Bytes(), []byte("\n"))
	return fmt.Sprintf("%016x", fnv(raw))
}

// RedactPath replaces JSON object keys in a mismatch path with stable hashes.
func RedactPath(path string) string {
	var out strings.Builder
	rest := path
	for {
		i := strings.Index(rest, `["`)
		if i < 0 {
			out.WriteString(rest)
			return out.String()
		}
		out.WriteString(rest[:i])
		raw := rest[i+1:]
		var key string
		dec := json.NewDecoder(strings.NewReader(raw))
		if err := dec.Decode(&key); err != nil {
			out.WriteString(rest[i:])
			return out.String()
		}
		consumed := int(dec.InputOffset())
		out.WriteString(`["#` + Hash(key) + `"`)
		rest = raw[consumed:]
	}
}

// RedactMismatch returns a value-free shape of a mismatch map.
func RedactMismatch(m map[string]any) map[string]any {
	out := map[string]any{"fn": m["fn"], "case": Hash(m["args"])}
	if v, ok := m["known_failure"].(bool); ok && v {
		out["known_failure"] = true
	}
	for _, side := range []struct{ key, field string }{{"expected_hash", "expected"}, {"actual_hash", "actual"}} {
		obj, _ := m[side.field].(map[string]any)
		inner := obj["ok"]
		if inner == nil {
			inner = obj["error"]
		}
		switch inner.(type) {
		case string, []any, map[string]any:
			out[side.key] = Hash(inner)
		}
	}
	if at, ok := m["at"]; ok {
		out["at"] = redactAt(at)
	}
	return out
}
func redactAt(v any) any {
	m, ok := v.(map[string]any)
	if !ok {
		return v
	}
	out := map[string]any{}
	for k, x := range m {
		if k == "context" {
			continue
		}
		if k == "path" {
			if s, ok := x.(string); ok {
				out[k] = RedactPath(s)
				continue
			}
		}
		out[k] = x
	}
	return out
}
