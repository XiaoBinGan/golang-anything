// Package routeparams ports rust-anything's src/path_params.rs route parameter extraction.
package routeparams

import "strings"

// PathParams extracts route parameters from path, percent-decoding UTF-8 values.
func PathParams(route, path string) map[string]string {
	out := map[string]string{}
	segments := strings.Split(strings.TrimPrefix(path, "/"), "/")
	next := 0
	for _, part := range strings.Split(strings.TrimPrefix(route, "/"), "/") {
		segment := ""
		if next < len(segments) {
			segment = segments[next]
		}
		next++
		prefix, name, suffix, ok := param(part)
		if !ok {
			continue
		}
		if strings.HasPrefix(name, "*") {
			rest := strings.Join(append([]string{segment}, segments[min(next, len(segments)):]...), "/")
			rest = strings.TrimPrefix(rest, prefix)
			out[strings.TrimPrefix(name, "*")] = decode(rest)
			break
		}
		value := segment
		if strings.HasPrefix(value, prefix) {
			if v, ok := strings.CutSuffix(strings.TrimPrefix(value, prefix), suffix); ok {
				value = v
			}
		}
		out[name] = decode(value)
	}
	return out
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func param(part string) (string, string, string, bool) {
	unescape := func(s string) string { return strings.ReplaceAll(strings.ReplaceAll(s, "{{", "{"), "}}", "}") }
	at := 0
	for {
		i := strings.Index(part[at:], "{")
		if i < 0 {
			return "", "", "", false
		}
		i += at
		if strings.HasPrefix(part[i:], "{{") {
			at = i + 2
			continue
		}
		rel := strings.Index(part[i:], "}")
		if rel < 0 {
			return "", "", "", false
		}
		end := i + rel
		return unescape(part[:i]), part[i+1 : end], unescape(part[end+1:]), true
	}
}

func decode(text string) string {
	bytes := []byte(text)
	var out []byte
	for i := 0; i < len(bytes); {
		if bytes[i] == '%' && i+2 < len(bytes) {
			hi, ok1 := hex(bytes[i+1])
			lo, ok2 := hex(bytes[i+2])
			if ok1 && ok2 {
				out = append(out, hi*16+lo)
				i += 3
				continue
			}
		}
		out = append(out, bytes[i])
		i++
	}
	return string(out)
}
func hex(b byte) (byte, bool) {
	switch {
	case b >= '0' && b <= '9':
		return b - '0', true
	case b >= 'a' && b <= 'f':
		return b - 'a' + 10, true
	case b >= 'A' && b <= 'F':
		return b - 'A' + 10, true
	}
	return 0, false
}
