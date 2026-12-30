package frontdoor

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
	"github.com/XiaoBinGan/golang-anything/internal/ts"
)

// PublicAPI builds a library front door's public API from an analysis report.
// Units kept in the original, and units without exports, are left out. Each
// unit's module name is derived from its final path component and stays unique
// as the units are visited in report order, just as upstream's public_api does.
//
// TypeScript and JavaScript exports are read from source so exported classes,
// which the analysis plan does not list as functions, remain part of the API.
// Other languages use the exports already found by analyze. The shared decoding
// accepts UTF-16 byte-order marks and replaces invalid UTF-8, matching the
// source reader the rest of the analysis uses.
func PublicAPI(root string, report *analyze.Report) []APIUnit {
	if report == nil {
		return []APIUnit{}
	}
	if root == "" {
		root = report.Root
	}
	taken := map[string]bool{}
	out := []APIUnit{}
	for _, unit := range report.Units {
		if unit.Status == "keep" {
			continue
		}
		exports := libraryExports(root, report.Language, unit)
		if len(exports) == 0 {
			continue
		}
		stem := strings.TrimRight(unit.ID, "/")
		if at := strings.LastIndexByte(stem, '/'); at >= 0 {
			stem = stem[at+1:]
		}
		if at := strings.IndexByte(stem, '.'); at >= 0 {
			stem = stem[:at]
		}
		out = append(out, APIUnit{
			Unit:    unit.ID,
			Module:  libraryModuleName(taken, stem),
			Exports: exports,
		})
	}
	return out
}

// libraryModuleName returns stem as a unique Rust module name. The first
// collision gets _2, the next _3, and so on.
func libraryModuleName(taken map[string]bool, stem string) string {
	base := ident(stem)
	module := base
	for n := 2; taken[module]; n++ {
		module = fmt.Sprintf("%s_%d", base, n)
	}
	taken[module] = true
	return module
}

// libraryExports reads the exports of every source file in a unit. TypeScript
// and JavaScript expose functions and classes; Python exposes top-level
// functions and classes, honoring its literal __all__. Other languages carry
// the exports analyze found on the unit itself. Files are decoded like the rest
// of the analyzer: a BOM selects UTF-16, and invalid UTF-8 is replaced rather
// than silently dropping the unit from the public API.
func libraryExports(root, language string, unit analyze.Unit) []string {
	script := allScriptFiles(unit.Files) || (scriptLanguage(language) && len(unit.Files) == 0)
	python := pythonLanguage(language) || allPythonFiles(unit.Files)
	if script {
		out := []string{}
		for _, file := range unit.Files {
			raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file)))
			if err != nil {
				continue
			}
			text := decodeLibrarySource(raw)
			for _, fn := range ts.ExportedFunctions(file, text) {
				if fn.Name != "" {
					out = append(out, fn.Name)
				}
			}
			for _, class := range ts.ExportedClasses(file, text) {
				if class.Name != "" {
					out = append(out, class.Name)
				}
			}
		}
		return out
	}
	if python {
		out := []string{}
		readAny := false
		for _, file := range unit.Files {
			if !isPythonFile(file) {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file)))
			if err != nil {
				continue
			}
			readAny = true
			out = append(out, ts.PythonExportNames(file, decodeLibrarySource(raw))...)
		}
		if readAny {
			return out
		}
	}

	out := make([]string, 0, len(unit.Exports))
	for _, export := range unit.Exports {
		if export.Name != "" {
			out = append(out, export.Name)
		}
	}
	return out
}

// decodeLibrarySource reads a library source the way analyze does: a UTF-16
// byte-order mark selects that encoding and invalid UTF-8 becomes U+FFFD.
// It uses the standard library instead of x/text so the front door adds no
// text encoding packages to startup.
func decodeLibrarySource(raw []byte) string {
	if len(raw) >= 2 {
		switch {
		case raw[0] == 0xff && raw[1] == 0xfe:
			return decodeUTF16Source(raw[2:], true)
		case raw[0] == 0xfe && raw[1] == 0xff:
			return decodeUTF16Source(raw[2:], false)
		}
	}
	if len(raw) >= 3 && raw[0] == 0xef && raw[1] == 0xbb && raw[2] == 0xbf {
		// A UTF-8 byte-order mark is stripped and the rest is passed through.
		return string(raw[3:])
	}
	return decodeUTF8Source(raw)
}

// decodeUTF16Source encodes UTF-16 code units as UTF-8, replacing unpaired
// surrogates and an odd trailing byte with U+FFFD like the x/text decoder.
func decodeUTF16Source(raw []byte, littleEndian bool) string {
	units := make([]uint16, 0, len(raw)/2+1)
	for i := 0; i+1 < len(raw); i += 2 {
		if littleEndian {
			units = append(units, uint16(raw[i])|uint16(raw[i+1])<<8)
		} else {
			units = append(units, uint16(raw[i])<<8|uint16(raw[i+1]))
		}
	}
	runes := utf16.Decode(units)
	if len(raw)%2 == 1 {
		runes = append(runes, utf8.RuneError)
	}
	return string(runes)
}

// decodeUTF8Source is the WHATWG UTF-8 decoder x/text uses: each ill-formed
// sequence becomes U+FFFD, and the claimed length shrinks to its maximal
// subpart before the next byte is read.
func decodeUTF8Source(raw []byte) string {
	if utf8.Valid(raw) {
		return string(raw)
	}
	var out strings.Builder
	out.Grow(len(raw) + 8)
	n := len(raw)
	for i := 0; i < n; {
		c := raw[i]
		if c < 0x80 {
			out.WriteByte(c)
			i++
			continue
		}
		lo, hi, size := utf8Accept(c)
		if size == 1 {
			out.WriteRune(utf8.RuneError)
			i++
			continue
		}
		if i+size > n {
			switch {
			case i+1 >= n || raw[i+1] < lo || hi < raw[i+1]:
				size = 1
			case i+2 >= n || raw[i+2] < 0x80 || 0xbf < raw[i+2]:
				size = 2
			default:
				size = 3
			}
			out.WriteRune(utf8.RuneError)
			i += size
			continue
		}
		invalid := false
		if raw[i+1] < lo || hi < raw[i+1] {
			size = 1
			invalid = true
		} else if size > 2 {
			if size == 3 {
				if raw[i+2] < 0x80 || 0xbf < raw[i+2] {
					size = 2
					invalid = true
				}
			} else if raw[i+2] < 0x80 || 0xbf < raw[i+2] {
				size = 2
				invalid = true
			} else if raw[i+3] < 0x80 || 0xbf < raw[i+3] {
				size = 3
				invalid = true
			}
		}
		if invalid {
			out.WriteRune(utf8.RuneError)
			i += size
			continue
		}
		out.Write(raw[i : i+size])
		i += size
	}
	return out.String()
}

// utf8Accept returns the accepted range of a UTF-8 sequence's second byte and
// its length. A length of 1 means the lead byte is invalid.
func utf8Accept(c byte) (lo, hi byte, size int) {
	switch {
	case c >= 0xc2 && c <= 0xdf:
		return 0x80, 0xbf, 2
	case c == 0xe0:
		return 0xa0, 0xbf, 3
	case c >= 0xe1 && c <= 0xec:
		return 0x80, 0xbf, 3
	case c == 0xed:
		return 0x80, 0x9f, 3
	case c >= 0xee && c <= 0xef:
		return 0x80, 0xbf, 3
	case c == 0xf0:
		return 0x90, 0xbf, 4
	case c >= 0xf1 && c <= 0xf3:
		return 0x80, 0xbf, 4
	case c == 0xf4:
		return 0x80, 0x8f, 4
	}
	return 0x80, 0xbf, 1
}

func allScriptFiles(files []string) bool {
	if len(files) == 0 {
		return false
	}
	for _, file := range files {
		if !scriptFile(file) {
			return false
		}
	}
	return true
}

func pythonLanguage(language string) bool {
	for _, part := range strings.Split(language, "+") {
		if part == "python" {
			return true
		}
	}
	return false
}

func isPythonFile(file string) bool {
	switch strings.ToLower(filepath.Ext(file)) {
	case ".py", ".pyi":
		return true
	}
	return false
}

func allPythonFiles(files []string) bool {
	if len(files) == 0 {
		return false
	}
	for _, file := range files {
		if !isPythonFile(file) {
			return false
		}
	}
	return true
}

func scriptLanguage(language string) bool {
	for _, part := range strings.Split(language, "+") {
		if part == "typescript" || part == "javascript" {
			return true
		}
	}
	return false
}

func scriptFile(file string) bool {
	switch strings.ToLower(filepath.Ext(file)) {
	case ".ts", ".tsx", ".jsx", ".js", ".mjs", ".cjs", ".mts", ".cts":
		return true
	}
	return false
}

// PendingLibraryExports names every public export the port does not answer
// yet: the exports of unwired units and the exports a wired unit kept in the
// original. The result is ordered by API unit and export.
func PendingLibraryExports(state State) ([]string, error) {
	api, err := state.APIUnits()
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, entry := range api {
		wired := libraryWiredFor(state, entry.Unit)
		for _, name := range entry.Exports {
			if wired == nil || containsString(wired.Kept, name) {
				out = append(out, entry.Unit+": "+name)
			}
		}
	}
	return out, nil
}

// LibRS renders the Rust front door's src/lib.rs: one public re-export of each
// wired unit's port, plus a comment naming the units that are not wired yet.
// Rewiring a unit changes only its re-export. PendingLibraryExports accounts
// separately for exports a wired unit kept in the original.
func LibRS(state State, lifted bool) (string, error) {
	api, err := state.APIUnits()
	if err != nil {
		return "", err
	}
	safeName := strings.NewReplacer("\r", " ", "\n", " ").Replace(state.Name)
	var out strings.Builder
	if lifted {
		fmt.Fprintf(&out, "//! `%s`'s public API in Rust. Written by `golang-anything front-door lift`: every unit is a plain\n", safeName)
		out.WriteString("//! Rust library here.\n")
	} else {
		fmt.Fprintf(&out, "//! `%s`'s public API in Rust. Generated by `golang-anything front-door wire` from golang-anything.json;\n", safeName)
		out.WriteString("//! it is rewritten on every wire until the lift.\n")
	}

	wired := make([]*WiredUnit, len(api))
	pending := []string{}
	for i, entry := range api {
		wired[i] = libraryWiredFor(state, entry.Unit)
		if wired[i] == nil {
			pending = append(pending, fmt.Sprintf("`%s`", entry.Unit))
		}
	}
	if len(pending) > 0 {
		out.WriteString("//!\n//! Still only in the original: ")
		out.WriteString(strings.Join(pending, ", "))
		out.WriteString(".\n")
	}
	out.WriteByte('\n')
	for i, entry := range api {
		if wired[i] == nil {
			continue
		}
		fmt.Fprintf(&out, "pub use %s::port as %s;\n", strings.ReplaceAll(wired[i].Crate, "-", "_"), entry.Module)
	}
	return out.String(), nil
}

func libraryWiredFor(state State, unit string) *WiredUnit {
	for i := range state.Units {
		if state.Units[i].Unit != nil && *state.Units[i].Unit == unit {
			return &state.Units[i]
		}
	}
	return nil
}
