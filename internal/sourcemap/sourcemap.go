// Package sourcemap ports the source-map-v3 reader from rust-anything's src/sourcemap.rs.
package sourcemap

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// MaxBytes is the largest script or map read.
const MaxBytes = 64 << 20

type segment struct {
	column   int
	original *struct{ source, line, column int }
}

// Original identifies the source of a generated position (0-based).
type Original struct {
	File    string
	Line    int
	Column  int
	Source  int
	Ignored bool
}

// SourceMap is a parsed version-3 source map.
type SourceMap struct {
	sources  []*string
	contents []*string
	ignored  []bool
	lines    [][]segment
}

func readLimited(path, what string) (string, error) {
	st, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("%s cannot be read: %w", what, err)
	}
	if st.Size() > MaxBytes {
		return "", fmt.Errorf("%s is %d bytes, over the %d-byte limit for reading source maps", what, st.Size(), MaxBytes)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("%s cannot be read: %w", what, err)
	}
	return string(raw), nil
}

// ForScript returns the map named by script's sourceMappingURL comment.
func ForScript(script string) (*SourceMap, error) {
	text, err := readLimited(script, "the script")
	if err != nil {
		return nil, err
	}
	urlText := mappingURL(text)
	if urlText == "" {
		return nil, nil
	}
	dir := filepath.Dir(script)
	if strings.HasPrefix(strings.ToLower(urlText), "data:") {
		data, err := dataURL(urlText[5:])
		if err != nil {
			return nil, err
		}
		return Parse(data, dir)
	}
	if strings.HasPrefix(strings.ToLower(urlText), "file://") {
		u, err := url.Parse(urlText)
		if err != nil {
			return nil, err
		}
		return ParseFile(filepath.FromSlash(u.Path), dir)
	}
	if strings.Contains(urlText, "://") {
		return nil, fmt.Errorf("its map is at `%s`, not in a file", urlText)
	}
	path := existingOrDecoded(dir, urlText)
	return ParseFile(path, filepath.Dir(path))
}

// ParseFile reads and parses a map file.
func ParseFile(path, base string) (*SourceMap, error) {
	raw, err := readLimited(path, "its map `"+path+"`")
	if err != nil {
		return nil, err
	}
	return Parse(raw, base)
}

// Parse reads a map whose relative sources are relative to base.
func Parse(text, base string) (*SourceMap, error) {
	if strings.HasPrefix(text, ")]}") {
		if i := strings.IndexByte(text, '\n'); i >= 0 {
			text = text[i+1:]
		} else {
			text = ""
		}
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(text), &raw); err != nil {
		return nil, fmt.Errorf("its map is not JSON: %w", err)
	}
	if _, ok := raw["sections"]; ok {
		return nil, fmt.Errorf("its map is an index map (`sections`), which is not read")
	}
	var version int
	_ = json.Unmarshal(raw["version"], &version)
	if version != 3 {
		return nil, fmt.Errorf("its map is version %d, and only version 3 is read", version)
	}
	var mappings string
	if err := json.Unmarshal(raw["mappings"], &mappings); err != nil {
		return nil, fmt.Errorf("its map has no `mappings` text")
	}
	var sourceRoot string
	_ = json.Unmarshal(raw["sourceRoot"], &sourceRoot)
	var sources []json.RawMessage
	if err := json.Unmarshal(raw["sources"], &sources); err != nil {
		return nil, fmt.Errorf("its map has no `sources` list")
	}
	out := &SourceMap{}
	for _, s := range sources {
		var str string
		if json.Unmarshal(s, &str) == nil {
			p := sourcePath(sourceRoot, str, base)
			out.sources = append(out.sources, p)
		} else {
			out.sources = append(out.sources, nil)
		}
	}
	if rawContents, ok := raw["sourcesContent"]; ok {
		var list []*string
		if json.Unmarshal(rawContents, &list) == nil {
			out.contents = list
		}
	}
	out.ignored = make([]bool, len(out.sources))
	for _, key := range []string{"ignoreList", "x_google_ignoreList"} {
		if b, ok := raw[key]; ok {
			var list []int
			if json.Unmarshal(b, &list) == nil {
				for _, i := range list {
					if i >= 0 && i < len(out.ignored) {
						out.ignored[i] = true
					}
				}
			}
		}
	}
	lines, err := decodeMappings(mappings, len(out.sources))
	if err != nil {
		return nil, err
	}
	out.lines = lines
	return out, nil
}

func mappingURL(text string) string {
	lines := strings.Split(text, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimLeft(lines[i], " \t\r")
		if strings.HasPrefix(line, "//#") {
			line = line[3:]
		} else if strings.HasPrefix(line, "//@") {
			line = line[3:]
		} else {
			continue
		}
		line = strings.TrimLeft(line, " \t")
		if strings.HasPrefix(line, "sourceMappingURL=") {
			u := strings.TrimSpace(line[len("sourceMappingURL="):])
			if u != "" {
				return u
			}
		}
	}
	return ""
}

func dataURL(data string) (string, error) {
	meta, payload, ok := strings.Cut(data, ",")
	if !ok {
		return "", fmt.Errorf("its inline map is a `data:` URL without a `,`")
	}
	if strings.Contains(strings.ToLower(meta), ";base64") {
		b, err := base64.StdEncoding.WithPadding(base64.NoPadding).DecodeString(strings.TrimRight(payload, "="))
		if err != nil {
			return "", fmt.Errorf("its inline map is not valid base64: %w", err)
		}
		return string(b), nil
	}
	u, err := url.PathUnescape(payload)
	if err != nil {
		return "", fmt.Errorf("its inline map is not valid URL text: %w", err)
	}
	return u, nil
}

func sourcePath(root, source, base string) *string {
	if strings.HasPrefix(strings.ToLower(source), "file://") {
		u, err := url.Parse(source)
		if err != nil {
			return nil
		}
		p := normalize(filepath.FromSlash(u.Path))
		return &p
	}
	if strings.Contains(source, "://") || strings.HasPrefix(strings.ToLower(source), "data:") {
		return nil
	}
	joined := source
	if root != "" {
		if strings.HasSuffix(root, "/") {
			joined = root + source
		} else {
			joined = root + "/" + source
		}
	}
	if strings.HasPrefix(strings.ToLower(joined), "file://") {
		u, err := url.Parse(joined)
		if err != nil {
			return nil
		}
		p := normalize(filepath.FromSlash(u.Path))
		return &p
	}
	if strings.Contains(joined, "://") || strings.HasPrefix(strings.ToLower(joined), "data:") {
		return nil
	}
	p := normalize(existingOrDecoded(base, joined))
	return &p
}

func existingOrDecoded(dir, raw string) string {
	p := filepath.Join(dir, raw)
	if _, err := os.Stat(p); err == nil {
		return p
	}
	decoded, err := url.PathUnescape(raw)
	if err != nil {
		return p
	}
	return filepath.Join(dir, decoded)
}

func normalize(p string) string { return filepath.Clean(p) }

func decodeMappings(mappings string, sources int) ([][]segment, error) {
	var lines [][]segment
	source, line, column := 0, 0, 0
	for _, text := range strings.Split(mappings, ";") {
		var segments []segment
		generated := 0
		for _, raw := range strings.Split(text, ",") {
			if raw == "" {
				continue
			}
			fields, err := decodeVLQs(raw)
			if err != nil {
				return nil, fmt.Errorf("its map's `mappings` %v", err)
			}
			if len(fields) > 5 {
				return nil, fmt.Errorf("its map's `mappings` hold a segment with more than 5 fields")
			}
			generated += fields[0]
			var orig *struct{ source, line, column int }
			switch len(fields) {
			case 1:
			case 4, 5:
				source += fields[1]
				line += fields[2]
				column += fields[3]
				if source < 0 || line < 0 || column < 0 {
					return nil, fmt.Errorf("its map's `mappings` go below zero")
				}
				if source >= sources {
					return nil, fmt.Errorf("its map's `mappings` name source %d of a list of %d", source, sources)
				}
				orig = &struct{ source, line, column int }{source, line, column}
			default:
				return nil, fmt.Errorf("its map's `mappings` hold a segment with %d fields", len(fields))
			}
			if generated < 0 {
				return nil, fmt.Errorf("its map's `mappings` go below zero")
			}
			if len(segments) > 0 && generated < segments[len(segments)-1].column {
				return nil, fmt.Errorf("its map's `mappings` hold segments whose generated columns go backwards")
			}
			segments = append(segments, segment{column: generated, original: orig})
		}
		lines = append(lines, segments)
	}
	return lines, nil
}

func decodeVLQs(s string) ([]int, error) {
	var out []int
	for len(s) > 0 {
		v, n, err := decodeVLQ(s)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
		s = s[n:]
	}
	return out, nil
}

func decodeVLQ(s string) (int, int, error) {
	value, shift := 0, 0
	for i := 0; i < len(s); i++ {
		b := s[i]
		if shift > 55 {
			return 0, 0, fmt.Errorf("hold a number too large to be a position")
		}
		var digit int
		switch {
		case b >= 'A' && b <= 'Z':
			digit = int(b - 'A')
		case b >= 'a' && b <= 'z':
			digit = int(b-'a') + 26
		case b >= '0' && b <= '9':
			digit = int(b-'0') + 52
		case b == '+' || b == '-':
			digit = 62
		case b == '/' || b == '_':
			digit = 63
		default:
			return 0, 0, fmt.Errorf("hold `%c`", b)
		}
		value |= (digit & 31) << shift
		shift += 5
		if digit&32 == 0 {
			if value&1 == 1 {
				return -(value >> 1), i + 1, nil
			}
			return value >> 1, i + 1, nil
		}
	}
	return 0, 0, fmt.Errorf("end inside a number")
}

// Original returns the greatest mapped position at or before (line, column), across lines.
func (m *SourceMap) Original(line, column int) *Original {
	if line < 0 || len(m.lines) == 0 {
		return nil
	}
	if line >= len(m.lines) {
		line = len(m.lines) - 1
	}
	for l := line; l >= 0; l-- {
		segments := m.lines[l]
		var seg *segment
		if l == line {
			hi := 0
			for hi < len(segments) && segments[hi].column <= column {
				hi++
			}
			if hi == 0 {
				continue
			}
			seg = &segments[hi-1]
		} else if len(segments) > 0 {
			seg = &segments[len(segments)-1]
		} else {
			continue
		}
		if seg.original == nil {
			return nil
		}
		src := seg.original.source
		if src < 0 || src >= len(m.sources) || m.sources[src] == nil {
			return nil
		}
		return &Original{File: *m.sources[src], Line: seg.original.line, Column: seg.original.column, Source: src, Ignored: m.ignored[src]}
	}
	return nil
}

// OnlySource returns the only file source when the map has exactly one.
func (m *SourceMap) OnlySource() (int, string, bool) {
	if len(m.sources) == 1 && m.sources[0] != nil {
		return 0, *m.sources[0], true
	}
	return 0, "", false
}

// Changed reports whether the source on disk differs from the text the map embeds.
func (m *SourceMap) Changed(index int) (bool, bool) {
	if index < 0 || index >= len(m.sources) || index >= len(m.contents) || m.sources[index] == nil || m.contents[index] == nil {
		return false, false
	}
	raw, err := os.ReadFile(*m.sources[index])
	if err != nil {
		return false, false
	}
	return strings.TrimPrefix(string(raw), "\ufeff") != strings.TrimPrefix(*m.contents[index], "\ufeff"), true
}
