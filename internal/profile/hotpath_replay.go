package profile

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// hotpathRounds bounds compile/fix rounds, as upstream ROUNDS does.
const hotpathRounds = 4

// hotpathKey identifies a generated or imported piece of the replay. A compiler error in
// src/main.rs drops the innermost piece containing its line; a fixed piece is never dropped.
type hotpathKeyKind uint8

const (
	hotpathKeyFixed hotpathKeyKind = iota
	hotpathKeyUse
	hotpathKeyFunction
	hotpathKeyClass
	hotpathKeyMethod
)

type hotpathKey struct {
	kind   hotpathKeyKind
	name   string
	method string
}

func hotpathFixed() hotpathKey       { return hotpathKey{kind: hotpathKeyFixed} }
func hotpathUseKey(i int) hotpathKey { return hotpathKey{kind: hotpathKeyUse, name: strconv.Itoa(i)} }
func hotpathFunctionKey(name string) hotpathKey {
	return hotpathKey{kind: hotpathKeyFunction, name: name}
}
func hotpathClassKey(name string) hotpathKey { return hotpathKey{kind: hotpathKeyClass, name: name} }
func hotpathMethodKey(class, method string) hotpathKey {
	return hotpathKey{kind: hotpathKeyMethod, name: class, method: method}
}

type hotpathPiece struct {
	start int
	end   int
	key   hotpathKey
}

// hotpathMain is generated src/main.rs plus the inclusive line range each generated arm owns.
type hotpathMain struct {
	text   string
	pieces []hotpathPiece
}

func hotpathRustLineCount(text string) int {
	if text == "" {
		return 0
	}
	n := strings.Count(text, "\n")
	if !strings.HasSuffix(text, "\n") {
		n++
	}
	return n
}

func (m *hotpathMain) push(text string, key hotpathKey) {
	if text == "" {
		return
	}
	start := hotpathRustLineCount(m.text) + 1
	m.text += text
	end := hotpathRustLineCount(m.text)
	m.pieces = append(m.pieces, hotpathPiece{start: start, end: end, key: key})
}

// pieceAt returns the innermost piece holding a one-based line, matching upstream piece_at.
func (m hotpathMain) pieceAt(line int) (hotpathKey, bool) {
	best := hotpathPiece{}
	found := false
	for _, piece := range m.pieces {
		if line < piece.start || line > piece.end {
			continue
		}
		if !found || piece.end-piece.start < best.end-best.start {
			best = piece
			found = true
		}
	}
	return best.key, found
}

// hotpathReplayMain mirrors upstream replay_main: lib.rs's selected modules, port.rs's imports
// and one match arm per synchronous function, constructor and method. Each non-fixed arm can be
// dropped after a compile error without changing the port source.
func hotpathReplayMain(api hotpathPort, modules, uses []string, dropped map[hotpathKey]string, python bool) hotpathMain {
	main := hotpathMain{}
	var head strings.Builder
	head.WriteString("#![allow(warnings)]\n\n")
	for _, module := range modules {
		head.WriteString(module)
	}
	main.push(head.String(), hotpathFixed())
	for i, use := range uses {
		if _, ok := dropped[hotpathUseKey(i)]; !ok {
			main.push(use, hotpathUseKey(i))
		}
	}
	main.push("use crate::port::*;\n", hotpathFixed())
	main.push(fmt.Sprintf("const RA_PYTHON_INPUTS: bool = %t;\n", python), hotpathFixed())
	main.push(hotpathReplayPrelude, hotpathFixed())

	for _, f := range api.Functions {
		if f.Async {
			continue
		}
		key := hotpathFunctionKey(f.RustName)
		if _, ok := dropped[key]; ok {
			continue
		}
		decode, call := hotpathCallArgs(f, "Ran::Undecoded", "            ", python)
		arm := fmt.Sprintf(
			"        (Some(%s), _) => {\n            let args = case[\"args\"].as_array().map(Vec::as_slice).unwrap_or(none);\n%s            let _ = std::hint::black_box(port::%s(%s));\n            Ran::Yes\n        }\n",
			hotpathReplayPattern(f.JSName, f.RustName), decode, f.RustName, call,
		)
		main.push(arm, key)
	}

	for _, class := range api.Classes {
		key := hotpathClassKey(class.RustName)
		if _, ok := dropped[key]; ok || class.Constructor.Async {
			continue
		}
		decode, call := hotpathCallArgs(class.Constructor, "Ran::Undecoded", "            ", python)
		construct := fmt.Sprintf("            let mut o = port::%s::new(%s);\n", class.RustName, call)
		if class.Constructor.Fallible {
			construct = fmt.Sprintf(
				"            let Ok(mut o) = port::%s::new(%s) else {\n                return Ran::Yes;\n            };\n",
				class.RustName, call,
			)
		}
		head := fmt.Sprintf(
			"        (None, Some(%s)) => {\n            let args = case[\"ctor\"].as_array().map(Vec::as_slice).unwrap_or(none);\n%s%s            for call in case[\"calls\"].as_array().map(Vec::as_slice).unwrap_or(none) {\n                let args = call[\"args\"].as_array().map(Vec::as_slice).unwrap_or(none);\n                match call[\"method\"].as_str() {\n",
			hotpathRustString(class.JSName), decode, construct,
		)
		main.push(head, key)
		for _, method := range class.Methods {
			mkey := hotpathMethodKey(class.RustName, method.RustName)
			if method.Async {
				continue
			}
			if _, ok := dropped[mkey]; ok {
				continue
			}
			decode, call := hotpathCallArgs(method, "Ran::Undecoded", "                        ", python)
			arm := fmt.Sprintf(
				"                    Some(%s) => {\n%s                        let _ = std::hint::black_box(o.%s(%s));\n                    }\n",
				hotpathReplayPattern(method.JSName, method.RustName), decode, method.RustName, call,
			)
			main.push(arm, mkey)
		}
		main.push(
			"                    _ => return Ran::Unknown,\n                }\n            }\n            Ran::Yes\n        }\n",
			key,
		)
	}
	main.push("        _ => Ran::Unknown,\n    }\n}\n", hotpathFixed())
	return main
}

// hotpathRustString quotes a name as a Rust string literal. JSON's \uXXXX escapes are not Rust.
func hotpathRustString(text string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range text {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 || r == 0x7f {
				fmt.Fprintf(&b, `\u{%x}`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// hotpathReplayPattern is the match arm's name alternation with Rust string escapes. JSON's
// \uXXXX spelling is not a Rust literal, and JS names need not be ASCII.
func hotpathReplayPattern(jsName, rustName string) string {
	names := []string{hotpathRustString(jsName)}
	rust := strings.TrimPrefix(rustName, "r#")
	if rust != jsName {
		names = append(names, hotpathRustString(rust))
	}
	return strings.Join(names, " | ")
}

// hotpathCallArgs emits the decoders from one case's args and the port call's argument list.
// Borrowed parameters are decoded into owned locals and then lent. A stdout: &mut String is not
// a recorded argument and starts empty. The python flag selects pyconv's direct/custom decision.
func hotpathCallArgs(f hotpathPortFn, undecoded, indent string, python bool) (string, string) {
	var decode strings.Builder
	call := make([]string, 0, len(f.Params))
	at := 0
	for i, param := range f.Params {
		ty := strings.TrimSpace(param.Type)
		binding := strings.TrimSpace(strings.TrimPrefix(ty, "&mut "))
		reader := "arg"
		if python && hotpathWire(binding) == hotpathWireJSON && !hotpathPythonDirect(binding) {
			reader = "python_custom_arg"
		}
		if inner, ok := strings.CutPrefix(ty, "&mut "); ok {
			inner = hotpathWithoutLifetime(inner)
			if param.Name == "stdout" && inner == "String" {
				fmt.Fprintf(&decode, "%slet mut p%d = String::new();\n", indent, i)
			} else {
				fmt.Fprintf(&decode, "%slet Some(mut p%d) = %s::<%s>(args, %d) else { return %s; };\n",
					indent, i, reader, hotpathOwned(inner), at, undecoded)
				at++
			}
			call = append(call, fmt.Sprintf("&mut p%d", i))
			continue
		}
		if inner, ok := strings.CutPrefix(ty, "&"); ok {
			fmt.Fprintf(&decode, "%slet Some(p%d) = %s::<%s>(args, %d) else { return %s; };\n",
				indent, i, reader, hotpathOwned(hotpathWithoutLifetime(inner)), at, undecoded)
			at++
			call = append(call, fmt.Sprintf("&p%d", i))
			continue
		}
		if inner, ok := strings.CutPrefix(ty, "Option<&"); ok {
			if inner, ok = strings.CutSuffix(inner, ">"); ok && !strings.HasPrefix(inner, "mut ") {
				inner = hotpathWithoutLifetime(inner)
				fmt.Fprintf(&decode, "%slet Some(p%d) = %s::<Option<%s>>(args, %d) else { return %s; };\n",
					indent, i, reader, hotpathOwned(inner), at, undecoded)
				at++
				lend := "as_ref"
				if inner == "str" || strings.HasPrefix(inner, "[") {
					lend = "as_deref"
				}
				call = append(call, fmt.Sprintf("p%d.%s()", i, lend))
				continue
			}
		}
		fmt.Fprintf(&decode, "%slet Some(p%d) = %s::<%s>(args, %d) else { return %s; };\n",
			indent, i, reader, ty, at, undecoded)
		at++
		call = append(call, fmt.Sprintf("p%d", i))
	}
	return decode.String(), strings.Join(call, ", ")
}

// hotpathBuildState is the mutable part of the bounded compile/fix loop: the generated main,
// measured lines per src/ file, dropped arms, and functions that lost measurement.
type hotpathBuildState struct {
	Main       hotpathMain
	Measured   map[string][]int
	Dropped    map[hotpathKey]string
	Unmeasured []HotpathLeft
}

// hotpathApplyBuildErrors consumes one failed cargo build. A main.rs error drops the innermost
// arm at its primary line. A measured-source error removes the attribute at the last measured
// line at or before it, rewrites that file and records why it was left unmeasured. It returns
// whether anything changed so the caller can stop a non-progressing loop.
func (s *hotpathBuildState) hotpathApplyBuildErrors(shadow string, main hotpathMain, errors []hotpathBuildError) (bool, error) {
	if s.Measured == nil {
		s.Measured = map[string][]int{}
	}
	if s.Dropped == nil {
		s.Dropped = map[hotpathKey]string{}
	}
	progress := false
	type culprit struct {
		file string
		line int
	}
	culprits := map[culprit]string{}
	for _, e := range errors {
		if e.file == "src/main.rs" {
			key, ok := main.pieceAt(e.line)
			if ok && key.kind != hotpathKeyFixed {
				if _, already := s.Dropped[key]; !already {
					s.Dropped[key] = e.message
					progress = true
				}
			}
			continue
		}
		at, ok := hotpathMeasuredLineForError(s.Measured[e.file], e.line)
		if !ok || e.file == "" || e.line < 1 {
			continue
		}
		key := culprit{file: e.file, line: at}
		if _, seen := culprits[key]; !seen {
			culprits[key] = e.message
		}
	}
	ordered := make([]culprit, 0, len(culprits))
	for key := range culprits {
		ordered = append(ordered, key)
	}
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].file != ordered[j].file {
			return ordered[i].file < ordered[j].file
		}
		return ordered[i].line < ordered[j].line
	})
	for _, item := range ordered {
		lines := s.Measured[item.file]
		kept := lines[:0]
		for _, line := range lines {
			if line != item.line {
				kept = append(kept, line)
			}
		}
		s.Measured[item.file] = kept

		path := filepath.Join(shadow, filepath.FromSlash(item.file))
		source, err := os.ReadFile(path)
		if err != nil {
			return progress, fmt.Errorf("reading measured hotpath source %s: %w", path, err)
		}
		text, name := uninstrumentHotpathSource(string(source), item.line)
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			return progress, fmt.Errorf("rewriting measured hotpath source %s: %w", path, err)
		}
		s.Unmeasured = append(s.Unmeasured, HotpathLeft{
			Name: fmt.Sprintf("%s:%d %s", item.file, item.line, name),
			Why:  culprits[item],
		})
		progress = true
	}
	return progress, nil
}

// hotpathBuildReplay generates main.rs, builds with the supplied builder and applies compiler
// errors for at most hotpathRounds. The builder is injected so tests do not need cargo.
func hotpathBuildReplay(
	shadow, target string,
	api hotpathPort,
	modules, uses []string,
	python bool,
	measured map[string][]int,
	build func(shadow, target string) ([]hotpathBuildError, error),
) (hotpathBuildState, error) {
	state := hotpathBuildState{
		Measured:   map[string][]int{},
		Dropped:    map[hotpathKey]string{},
		Unmeasured: []HotpathLeft{},
	}
	for file, lines := range measured {
		state.Measured[file] = append([]int(nil), lines...)
	}
	for round := 0; ; round++ {
		main := hotpathReplayMain(api, modules, uses, state.Dropped, python)
		state.Main = main
		path := filepath.Join(shadow, "src", "main.rs")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return state, err
		}
		if err := os.WriteFile(path, []byte(main.text), 0o644); err != nil {
			return state, fmt.Errorf("writing %s: %w", path, err)
		}
		errors, err := build(shadow, target)
		if err != nil {
			return state, err
		}
		if len(errors) == 0 {
			return state, nil
		}
		progress, err := state.hotpathApplyBuildErrors(shadow, main, errors)
		if err != nil {
			return state, err
		}
		if !progress || round+1 == hotpathRounds {
			return state, fmt.Errorf("building the hotpath replay in %s failed:\n%s",
				shadow, strings.TrimRightFunc(errors[0].rendered, unicode.IsSpace))
		}
	}
}

// hotpathCommandEnv replaces named variables in the inherited environment. Rust's Command::env
// would replace inherited values rather than add a second assignment.
func hotpathCommandEnv(env []string, overrides map[string]string) []string {
	out := make([]string, 0, len(env)+len(overrides))
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		if _, replaced := overrides[name]; !replaced {
			out = append(out, entry)
		}
	}
	names := make([]string, 0, len(overrides))
	for name := range overrides {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		out = append(out, name+"="+overrides[name])
	}
	return out
}

func hotpathErrorTail(stderr []byte, lines int) string {
	all := strings.Split(strings.TrimRight(string(stderr), "\r\n"), "\n")
	if len(all) > lines {
		all = all[len(all)-lines:]
	}
	return strings.Join(all, "\n")
}

// Per-stage bounds for a hotpath run. A caller can cancel sooner through RunHotpathContext;
// these defaults keep an unattended run finite even when cargo or the replay hangs.
const (
	hotpathBuildTimeout  = 10 * time.Minute
	hotpathReplayTimeout = 5 * time.Minute
)

// hotpathCargoBuild runs cargo in release mode and extracts rustc errors. A failed build with
// no parseable compiler error returns an error carrying the stderr tail.
func hotpathCargoBuild(shadow, target string) ([]hotpathBuildError, error) {
	return hotpathCargoBuildContext(context.Background(), shadow, target)
}

// hotpathCargoBuildContext is hotpathCargoBuild bounded by ctx and the stage timeout. Cancelling
// ctx kills cargo's process group.
func hotpathCargoBuildContext(ctx context.Context, shadow, target string) ([]hotpathBuildError, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, hotpathBuildTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "cargo", "build", "--release", "--message-format=json",
		"--manifest-path", filepath.Join(shadow, "Cargo.toml"))
	hotpathPrepareCommand(cmd)
	cmd.Env = hotpathCommandEnv(os.Environ(), map[string]string{"CARGO_TARGET_DIR": target})
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("building the hotpath replay in %s: %w", shadow, ctx.Err())
	}
	if runErr == nil {
		return nil, nil
	}
	if _, exited := runErr.(*exec.ExitError); !exited {
		return nil, fmt.Errorf("running cargo for %s: %w", shadow, runErr)
	}
	errors := parseHotpathBuildErrors(stdout.Bytes(), filepath.Join(shadow, "Cargo.toml"))
	if len(errors) == 0 {
		return nil, fmt.Errorf("building the hotpath replay in %s failed (%v):\n%s",
			shadow, runErr, strings.TrimRightFunc(hotpathErrorTail(stderr.Bytes(), 25), unicode.IsSpace))
	}
	return errors, nil
}

// hotpathRunReplay executes the built replay with hotpath's JSON output enabled and parses both
// files it leaves in shadow. crateDir is the original crate; ident is the shadow package's
// underscore name, which hotpath puts in front of every symbol.
func hotpathRunReplay(shadow, binary, cases, crateDir, ident string) (HotpathReport, error) {
	return hotpathRunReplayContext(context.Background(), shadow, binary, cases, crateDir, ident)
}

// hotpathRunReplayContext is hotpathRunReplay bounded by ctx and the replay stage timeout.
func hotpathRunReplayContext(ctx context.Context, shadow, binary, cases, crateDir, ident string) (HotpathReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, hotpathReplayTimeout)
	defer cancel()
	reportPath := filepath.Join(shadow, "hotpath.json")
	summaryPath := filepath.Join(shadow, "replay.json")
	cmd := exec.CommandContext(ctx, binary, cases, summaryPath)
	hotpathPrepareCommand(cmd)
	cmd.Dir = shadow
	cmd.Env = hotpathCommandEnv(os.Environ(), map[string]string{
		"HOTPATH_OUTPUT_FORMAT":   "json",
		"HOTPATH_OUTPUT_PATH":     reportPath,
		"HOTPATH_FUNCTIONS_LIMIT": "0",
	})
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return HotpathReport{}, fmt.Errorf("the hotpath replay in %s: %w", shadow, ctx.Err())
		}
		return HotpathReport{}, fmt.Errorf("the hotpath replay failed (%v):\n%s",
			err, strings.TrimRightFunc(stderr.String(), unicode.IsSpace))
	}
	hotpathJSON, err := os.ReadFile(reportPath)
	if err != nil {
		return HotpathReport{}, fmt.Errorf("reading %s: %w", reportPath, err)
	}
	replayJSON, err := os.ReadFile(summaryPath)
	if err != nil {
		return HotpathReport{}, fmt.Errorf("reading %s: %w", summaryPath, err)
	}
	return ParseHotpath(HotpathOptions{CrateDir: crateDir, CrateIdent: ident}, hotpathJSON, replayJSON)
}
