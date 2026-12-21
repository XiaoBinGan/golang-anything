// Package mismatch ports the stable case-identity hash from rust-anything's src/mismatch.rs.
package mismatch

import (
	"bytes"
	"encoding/json"
	"fmt"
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
