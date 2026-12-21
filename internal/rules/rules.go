// Package rules reads and appends the port rules learned from corrections.
package rules

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf16"
)

const header = "# Port rules\n\nBehavior the port must keep exactly, learned from corrections. Add one with `golang-anything rules --add`.\n\n"

// Outcome is the result of a rules read/add.
type Outcome struct {
	File    string   `json:"file"`
	Rules   []string `json:"rules"`
	Added   []string `json:"added,omitempty"`
	Skipped []string `json:"skipped,omitempty"`
}

// File returns the rules file for root.
func File(root string) string { return filepath.Join(root, "RULES.md") }

func collapse(s string) string { return strings.Join(strings.Fields(s), " ") }

// parse reads `- ` / `* ` bullets, joining indented continuation lines and collapsing whitespace.
func parse(text string) []string {
	var out []string
	inRule := false
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimLeft(line, " \t\r")
		if strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ") {
			out = append(out, collapse(trimmed[2:]))
			inRule = true
			continue
		}
		if inRule && trimmed != "" && (strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")) {
			if len(out) > 0 {
				out[len(out)-1] = collapse(out[len(out)-1] + " " + trimmed)
			}
			continue
		}
		inRule = false
	}
	res := out[:0]
	for _, r := range out {
		if r != "" {
			res = append(res, r)
		}
	}
	return res
}

func decode(raw []byte) (string, string) {
	switch {
	case len(raw) >= 2 && raw[0] == 0xff && raw[1] == 0xfe:
		u := make([]uint16, 0, (len(raw)-2)/2)
		for i := 2; i+1 < len(raw); i += 2 {
			u = append(u, uint16(raw[i])|uint16(raw[i+1])<<8)
		}
		return string(utf16.Decode(u)), "utf16le"
	case len(raw) >= 2 && raw[0] == 0xfe && raw[1] == 0xff:
		u := make([]uint16, 0, (len(raw)-2)/2)
		for i := 2; i+1 < len(raw); i += 2 {
			u = append(u, uint16(raw[i])<<8|uint16(raw[i+1]))
		}
		return string(utf16.Decode(u)), "utf16be"
	case len(raw) >= 3 && raw[0] == 0xef && raw[1] == 0xbb && raw[2] == 0xbf:
		return string(raw[3:]), "utf8bom"
	default:
		return string(raw), "utf8"
	}
}

func encode(s, enc string) []byte {
	switch enc {
	case "utf16le", "utf16be":
		u := utf16.Encode([]rune(s))
		out := make([]byte, 0, 2+len(u)*2)
		if enc == "utf16le" {
			out = append(out, 0xff, 0xfe)
			for _, x := range u {
				out = append(out, byte(x), byte(x>>8))
			}
		} else {
			out = append(out, 0xfe, 0xff)
			for _, x := range u {
				out = append(out, byte(x>>8), byte(x))
			}
		}
		return out
	case "utf8bom":
		return append([]byte{0xef, 0xbb, 0xbf}, []byte(s)...)
	default:
		return []byte(s)
	}
}

// Read loads rules from <root>/RULES.md. It returns no error when the file does not exist.
func Read(root string) ([]string, error) {
	raw, err := os.ReadFile(File(root))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	text, _ := decode(raw)
	return parse(text), nil
}

// Add appends unique rules, preserving the existing text and its encoding.
func Add(root string, adds []string) (Outcome, error) {
	if st, err := os.Stat(root); err != nil || !st.IsDir() {
		return Outcome{}, fmt.Errorf("rules: no folder %s", root)
	}
	path := File(root)
	raw, readErr := os.ReadFile(path)
	if readErr != nil && !os.IsNotExist(readErr) {
		return Outcome{}, readErr
	}
	text, enc := decode(raw)
	existing := parse(text)
	out := Outcome{File: path, Rules: existing}
	seen := map[string]bool{}
	for _, r := range existing {
		seen[r] = true
	}
	var tailRules []string
	for _, rawRule := range adds {
		r := collapse(rawRule)
		if r == "" {
			return Outcome{}, fmt.Errorf("rules: --add needs a non-empty rule")
		}
		if seen[r] {
			out.Skipped = append(out.Skipped, r)
			continue
		}
		seen[r] = true
		out.Rules = append(out.Rules, r)
		out.Added = append(out.Added, r)
		tailRules = append(tailRules, r)
	}
	if len(tailRules) == 0 {
		return out, nil
	}
	if enc == "utf8" && len(raw) == 0 {
		text = header
	}
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	for _, r := range tailRules {
		text += "- " + r + "\n"
	}
	if enc == "utf16le" || enc == "utf16be" {
		if readErr != nil {
			enc = "utf8"
		}
	}
	if err := os.WriteFile(path, encode(text, enc), 0o644); err != nil {
		return Outcome{}, err
	}
	return out, nil
}

// Section renders the rules section included in an agent prompt.
func Section(root string) string {
	list, _ := Read(root)
	if len(list) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "## Project rules\n\nFrom `%s`: behavior the port must keep exactly, learned from corrections. Follow every one.\n\n", File(root))
	for _, r := range list {
		fmt.Fprintf(&b, "- %s\n", r)
	}
	return b.String()
}

// JSON renders an outcome.
func (o Outcome) JSON() ([]byte, error) { return json.MarshalIndent(o, "", "  ") }
