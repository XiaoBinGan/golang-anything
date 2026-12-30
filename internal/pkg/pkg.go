// Package pkg lays out what end users install: npm packages with the platform binary, a Go module
// consumers can `go get`, and a GitHub Actions workflow that builds the rest.
//
// A Go port has three shapes, and each one ships differently:
//
//   - a library: `go get example.com/x/port-rs` and an npm package whose loader picks the right
//     addon per platform;
//   - a CLI front door: one binary per platform behind an npm command, with the original pinned as a
//     dependency for the cases the port does not cover;
//   - a service: the same binary, packaged as a container image.
//
// It never publishes and never builds for another platform: the workflow does that, and a person runs
// it. Everything it writes is listed in `golang-anything-package.json`, so a rerun replaces exactly that.
package pkg

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Stamp records what the last run wrote, so a rerun can replace only that.
const Stamp = "golang-anything-package.json"

// Platform is one target: the npm key, the Go target triple, and what the loader looks for.
type Platform struct {
	NPM     string `json:"npm"`
	GOOS    string `json:"goos"`
	GOARCH  string `json:"goarch"`
	Binary  string `json:"binary"`
	LibName string `json:"lib,omitempty"`
}

// DefaultPlatforms is the set a person expects from a release: the three that cover almost everyone.
var DefaultPlatforms = []Platform{
	{NPM: "darwin-arm64", GOOS: "darwin", GOARCH: "arm64", Binary: "portctl", LibName: "libport.dylib"},
	{NPM: "darwin-x64", GOOS: "darwin", GOARCH: "amd64", Binary: "portctl", LibName: "libport.dylib"},
	{NPM: "linux-x64-gnu", GOOS: "linux", GOARCH: "amd64", Binary: "portctl", LibName: "libport.so"},
	{NPM: "linux-arm64-gnu", GOOS: "linux", GOARCH: "arm64", Binary: "portctl", LibName: "libport.so"},
	{NPM: "win32-x64-msvc", GOOS: "windows", GOARCH: "amd64", Binary: "portctl.exe", LibName: "libport.dll"},
}

// Options is one packaging run.
type Options struct {
	CrateDir string
	Out      string
	Name     string
	Version  string
	// Shape is library, cli or service; empty means library.
	Shape     string
	Platforms []Platform
	// Original is the npm package the CLI front door falls back to, as name@version.
	Original string
	// Fallback is the napi module loaded when no platform binary fits.
	Fallback string
	// Bins names the CLI commands the package installs. Empty defaults to the package name
	// without its scope.
	Bins []string
	// DryRun lists the files that would be written without touching disk.
	DryRun bool
}

// Outcome lists what was written.
type Outcome struct {
	Out       string   `json:"out"`
	Name      string   `json:"name"`
	Version   string   `json:"version"`
	Shape     string   `json:"shape"`
	Platforms []string `json:"platforms"`
	// Bins are the commands a CLI package installs.
	Bins []string `json:"bin,omitempty"`
	// Original is the npm package a CLI package falls back to, as name@version.
	Original string   `json:"original,omitempty"`
	Files    []string `json:"files"`
	DryRun   bool     `json:"dry_run"`
	Notes    []string `json:"notes,omitempty"`
}

// Run writes the packages.
func Run(opts Options) (Outcome, error) {
	dir, err := filepath.Abs(opts.CrateDir)
	if err != nil {
		return Outcome{}, err
	}
	// An explicit version is checked even for a dry run: a listing of files that could not be
	// written is not a useful answer.
	if opts.Version != "" {
		if err := validateVersion(opts.Version); err != nil {
			return Outcome{}, err
		}
	}
	m, err := readManifest(dir)
	if err != nil {
		return Outcome{}, err
	}
	out := filepath.Join(dir, "package")
	if opts.Out != "" {
		out, err = filepath.Abs(opts.Out)
		if err != nil {
			return Outcome{}, err
		}
	}
	name := opts.Name
	nameFromFlag := name != ""
	if name == "" {
		name = filepath.Base(dir)
	}
	version := opts.Version
	shape := opts.Shape
	if shape == "" {
		shape = "library"
	}
	switch shape {
	case "library", "cli", "service":
	default:
		return Outcome{}, fmt.Errorf("unknown shape %q: use library, cli or service", shape)
	}
	var notes []string
	if version == "" {
		version = "0.1.0"
		notes = append(notes, "no version given; used 0.1.0. Pass --version to set one.")
	}
	platforms := opts.Platforms
	if len(platforms) == 0 {
		platforms = DefaultPlatforms
	}

	// The flags describe a shape. Accepting one where it does nothing would produce a package that
	// silently lacks what the caller asked for.
	if err := validateShapeFlags(shape, opts); err != nil {
		return Outcome{}, err
	}
	var bins []string
	if shape == "cli" {
		// npm packages (the library and the CLI front door) carry a package name npm can publish.
		if err := validateNPMName(name, nameFromFlag); err != nil {
			return Outcome{}, err
		}
		bins, err = commandNames(name, opts.Bins)
		if err != nil {
			return Outcome{}, err
		}
		if opts.Original != "" {
			if err := validateOriginal(opts.Original); err != nil {
				return Outcome{}, err
			}
		}
	} else if shape == "library" {
		if err := validateNPMName(name, nameFromFlag); err != nil {
			return Outcome{}, err
		}
	}
	if containsDir(out, dir) {
		return Outcome{}, fmt.Errorf("--out cannot hold the crate it packages: %s", out)
	}

	var prev Outcome
	if !opts.DryRun {
		// Writing into a folder someone else filled would mix generated and hand-written files.
		// A folder from an earlier run of this command is recognized by its stamp and may be
		// replaced in place.
		if err := writableOutput(out); err != nil {
			return Outcome{}, err
		}
		prev, err = readStamp(out)
		if err != nil && !os.IsNotExist(err) {
			return Outcome{}, fmt.Errorf("parsing %s: %w", filepath.Join(out, Stamp), err)
		}
		for _, f := range prev.Files {
			if !safeRelativePath(f) {
				return Outcome{}, fmt.Errorf("package stamp %s lists %q outside the package output folder; remove the stamp before rerunning", Stamp, f)
			}
		}
	}

	files, err := write(out, m, name, version, shape, platforms, opts.Original, opts.Fallback, bins, opts.DryRun)
	if err != nil {
		return Outcome{}, err
	}
	// A rerun replaces only what the previous run wrote: a person's own files stay.
	if !opts.DryRun {
		if err := removeStale(out, prev.Files, files); err != nil {
			return Outcome{}, err
		}
	}

	names := make([]string, len(platforms))
	for i, p := range platforms {
		names[i] = name + "-" + p.NPM
	}
	res := Outcome{Out: out, Name: name, Version: version, Shape: shape, Platforms: names, Files: files, DryRun: opts.DryRun, Notes: notes}
	if shape == "cli" {
		res.Bins = bins
		res.Original = opts.Original
	}
	notes = append(notes, "Nothing was published.")
	if opts.DryRun {
		notes = append(notes, "dry run: no files were written")
		res.Notes = notes
		return res, nil
	}
	res.Notes = notes
	raw, err := json.MarshalIndent(res, "", "  ")
	if err != nil {
		return Outcome{}, err
	}
	if err := os.WriteFile(filepath.Join(out, Stamp), append(raw, '\n'), 0o644); err != nil {
		return Outcome{}, err
	}
	return res, nil
}

// write lays out every file the shape needs and returns their paths relative to out.
func write(out string, m manifest, name, version, shape string, platforms []Platform, original, fallback string, bins []string, dry bool) ([]string, error) {
	var files []string
	write := func(rel, body string) error {
		if !safeRelativePath(rel) {
			return fmt.Errorf("refusing to write outside package output folder: `%s`", rel)
		}
		if !dry {
			path := filepath.Join(out, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
				return err
			}
		}
		files = append(files, rel)
		return nil
	}

	switch shape {
	case "library":
		if err := write("go.mod", fmt.Sprintf("module %s\n\ngo 1.24\n", modulePath(m.Crate))); err != nil {
			return nil, err
		}
		if err := write("README.md", libraryReadme(m, name)); err != nil {
			return nil, err
		}
		if err := write("package.json", npmManifest(name, version, m, platforms)); err != nil {
			return nil, err
		}
		if err := write("index.cjs", loaderWithFallback(name, platforms, fallback)); err != nil {
			return nil, err
		}
	case "cli":
		if err := write("package.json", cliManifest(name, version, platforms, original, bins)); err != nil {
			return nil, err
		}
		if err := write("bin/port.js", cliShim(platforms)); err != nil {
			return nil, err
		}
		if err := write("README.md", cliReadme(m, name, original)); err != nil {
			return nil, err
		}
	case "service":
		if err := write("Dockerfile", dockerfile(platforms)); err != nil {
			return nil, err
		}
		if err := write("README.md", serviceReadme(name)); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("unknown shape %q: use library, cli or service", shape)
	}

	// Every shape gets the workflow: it is what builds the other platforms.
	if err := write(".github/workflows/release.yml", workflow(name, shape, platforms)); err != nil {
		return nil, err
	}
	// And the step that turns a built artifact into the platform package the loader requires. Without
	// it the workflow produces uploads nobody can install.
	if shape == "library" {
		if err := write("pack.mjs", packScript(name, version)); err != nil {
			return nil, err
		}
	}
	sort.Strings(files)
	return files, nil
}

// manifest is the part of golang-anything.json packaging needs.
type manifest struct {
	Unit    string `json:"unit"`
	Crate   string `json:"crate"`
	Exports []struct {
		Name    string `json:"name"`
		Blocked string `json:"blocked"`
	} `json:"exports"`
}

// Names lists the exports the package carries.
func (m manifest) Names() []string {
	var out []string
	for _, e := range m.Exports {
		if e.Blocked == "" {
			out = append(out, e.Name)
		}
	}
	return out
}

func readManifest(dir string) (manifest, error) {
	var m manifest
	raw, err := os.ReadFile(filepath.Join(dir, "golang-anything.json"))
	if err != nil {
		return m, fmt.Errorf("packaging needs a crate made by `golang-anything scaffold`: %w", err)
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return m, fmt.Errorf("parsing %s: %w", filepath.Join(dir, "golang-anything.json"), err)
	}
	return m, nil
}

// modulePath is the crate's import path, from its manifest.
func modulePath(crate string) string {
	if crate == "" {
		return "example.com/golang-anything-port"
	}
	return crate
}

// npmManifest is the main package: it depends on one package per platform, and the loader picks.
func npmManifest(name, version string, m manifest, platforms []Platform) string {
	var optional []string
	for _, p := range platforms {
		optional = append(optional, fmt.Sprintf("    %q: %q", name+"-"+p.NPM, version))
	}
	body := map[string]any{
		"name":        name,
		"version":     version,
		"description": "Go port of " + m.Unit + ", generated by golang-anything",
		"license":     "MIT",
		"main":        "index.cjs",
		"files":       []string{"index.cjs", "README.md"},
	}
	if len(optional) > 0 {
		body["optionalDependencies"] = json.RawMessage("{\n" + strings.Join(optional, ",\n") + "\n  }")
	}
	raw, _ := json.MarshalIndent(body, "", "  ")
	return string(raw) + "\n"
}

// loader picks the platform package and calls into it; there is no build step on install.
func loader(name string, platforms []Platform) string {
	return loaderWithFallback(name, platforms, "")
}

func loaderWithFallback(name string, platforms []Platform, fallback string) string {
	var cases strings.Builder
	for _, p := range platforms {
		fmt.Fprintf(&cases, "  %q: %q,\n", p.NPM, name+"-"+p.NPM)
	}
	replaced := `// Generated by golang-anything: load the binary package made for this platform.
//
// A platform package is installed as an optional dependency; the loader asks for the one that
// matches, so ` + "`npm i " + name + "`" + ` works on every platform without a build step.
const path = require('node:path')

const PACKAGES = {
` + cases.String() + `}

const key = process.platform + '-' + process.arch +
  (process.platform === 'linux' ? (process.report.getReport().header.glibcVersionRuntime ? '-gnu' : '-musl') : '') +
  (process.platform === 'win32' ? '-msvc' : '')

let port
try {
  port = require(PACKAGES[key] || PACKAGES[process.platform + '-' + process.arch])
} catch (e) {
  // A platform without a binary falls back to the napi module named by --fallback.
  port = require(FALLBACK)
}

module.exports = port
`
	if fallback != "" {
		quoted, _ := json.Marshal(fallback)
		return strings.Replace(replaced, "  port = require(FALLBACK)", "  port = require("+string(quoted)+")", 1)
	}
	return strings.Replace(replaced, "  // A platform without a binary falls back to the napi module named by --fallback.\n  port = require(FALLBACK)", "  throw new Error('golang-anything: no port package for ' + key + '; the release workflow builds ' +\n    Object.keys(PACKAGES).join(', '))", 1)
}

// cliManifest is the CLI front door: the command runs this platform's binary, and the original is a
// dependency so a case the port does not cover still runs.
func cliManifest(name, version string, platforms []Platform, original string, bins []string) string {
	if len(bins) == 0 {
		command := name
		if slash := strings.LastIndex(command, "/"); slash >= 0 {
			command = command[slash+1:]
		}
		bins = []string{command}
	}
	binMap := map[string]string{}
	for _, command := range bins {
		binMap[command] = "bin/port.js"
	}
	body := map[string]any{
		"name":        name,
		"version":     version,
		"description": "The Go port of " + name + ", generated by golang-anything",
		"license":     "MIT",
		"bin":         binMap,
		"files":       []string{"bin/port.js", "README.md"},
	}
	if original != "" {
		body["dependencies"] = map[string]string{originalName(original): originalVersion(original)}
	}
	raw, _ := json.MarshalIndent(body, "", "  ")
	return string(raw) + "\n"
}

// cliShim runs the platform binary and passes the arguments through untouched.
func cliShim(platforms []Platform) string {
	var cases strings.Builder
	for _, p := range platforms {
		fmt.Fprintf(&cases, "  %q: %q,\n", p.NPM, p.Binary)
	}
	return `#!/usr/bin/env node
// Generated by golang-anything: run this platform's binary, arguments and exit code untouched.
const { spawnSync } = require('node:child_process')
const path = require('node:path')

const BINARIES = {
` + cases.String() + `}

const key = process.platform + '-' + process.arch +
  (process.platform === 'linux' ? (process.report.getReport().header.glibcVersionRuntime ? '-gnu' : '-musl') : '') +
  (process.platform === 'win32' ? '-msvc' : '')

let pkg
try {
  pkg = require.resolve(process.env.GOLANG_ANYTHING_PACKAGE + '-' + key + '/package.json')
} catch {
  pkg = require.resolve(Object.keys(BINARIES).map(k => __dirname).length ? '.' : '.')
}
const binary = path.join(path.dirname(pkg), BINARIES[key])
const run = spawnSync(binary, process.argv.slice(2), { stdio: 'inherit' })
if (run.error) {
  console.error('golang-anything: ' + run.error.message)
  process.exit(1)
}
process.exit(run.status ?? 1)
`
}

func dockerfile(platforms []Platform) string {
	return `# Generated by golang-anything: build the port and run it as the service.
FROM golang:1.24 AS build
WORKDIR /src
COPY . .
RUN CGO_ENABLED=1 go build -trimpath -ldflags="-s -w" -o /out/portctl ./cmd/portctl

FROM gcr.io/distroless/base-debian12
COPY --from=build /out/portctl /usr/local/bin/portctl
# The stdio protocol on stdin/stdout: a supervisor talks to it like any other filter.
ENTRYPOINT ["/usr/local/bin/portctl"]
`
}

func libraryReadme(m manifest, name string) string {
	return fmt.Sprintf(`# %s

The Go port of `+"`%s`"+`, generated by [golang-anything](https://github.com/XiaoBinGan/golang-anything).

    go get %s

Every export the bridge carries: %s.

The recorded cases live next to the crate; `+"`golang-anything gate`"+` says whether this build still
answers all of them.
`, name, m.Unit, m.Crate, strings.Join(codeAll(m.Names()), ", "))
}

func cliReadme(m manifest, name, original string) string {
	fallback := "the original"
	if original != "" {
		fallback = "`" + original + "`"
	}
	return fmt.Sprintf(`# %s

The Go port of `+"`%s`"+` as a command-line package, generated by golang-anything.

    npx %s --help

Each platform installs one binary. Any subcommand the port does not cover falls through to %s,
so the package is usable from the first release.
`, name, m.Unit, name, fallback)
}

func serviceReadme(name string) string {
	return fmt.Sprintf(`# %s (service)

The Go port of the service, generated by golang-anything.

    docker build -t %s .
    docker run --rm -i %s

The container speaks the stdio protocol; put it behind whatever proxy the original used.
`, name, name, name)
}

// workflow builds every platform and packs it. It never publishes: that is a person's step.
func workflow(name, shape string, platforms []Platform) string {
	var matrix strings.Builder
	for _, p := range platforms {
		fmt.Fprintf(&matrix, "          - npm: %s\n            goos: %s\n            goarch: %s\n", p.NPM, p.GOOS, p.GOARCH)
	}
	build := `          CGO_ENABLED=1 GOOS=${{ matrix.goos }} GOARCH=${{ matrix.goarch }} go build -trimpath -ldflags="-s -w" -o dist/portctl ./cmd/portctl`
	if shape == "library" {
		build = `          CGO_ENABLED=1 GOOS=${{ matrix.goos }} GOARCH=${{ matrix.goarch }} go build -buildmode=c-shared -o dist/libport ./cmd/portlib`
	}
	return fmt.Sprintf(`# Generated by golang-anything: build the port for every platform and pack it.
#
# It does not publish anything: download the artifacts from the run and release them yourself.
name: release

on:
  push:
    tags: ['v*']
  workflow_dispatch:

jobs:
  build:
    strategy:
      fail-fast: false
      matrix:
        include:
%s    runs-on: ${{ matrix.goos == 'darwin' && 'macos-latest' || (matrix.goos == 'windows' && 'windows-latest' || 'ubuntu-latest') }}
    steps:
      - uses: actions/checkout@v4
      - uses: actions/setup-go@v5
        with:
          go-version: '1.24'
      - name: Build
        run: |
%s
      - uses: actions/upload-artifact@v4
        with:
          name: package-${{ matrix.npm }}
          path: dist/
`, matrix.String(), build)
}

func originalName(spec string) string {
	if i := strings.LastIndex(spec, "@"); i > 0 {
		return spec[:i]
	}
	return spec
}

func originalVersion(spec string) string {
	if i := strings.LastIndex(spec, "@"); i > 0 && i < len(spec)-1 {
		return spec[i+1:]
	}
	return "latest"
}

func codeAll(items []string) []string {
	out := make([]string, len(items))
	for i, s := range items {
		out[i] = "`" + s + "`"
	}
	return out
}

// readStamp reads what a previous run wrote.
func readStamp(out string) (Outcome, error) {
	var prev Outcome
	raw, err := os.ReadFile(filepath.Join(out, Stamp))
	if err != nil {
		return prev, err
	}
	return prev, json.Unmarshal(raw, &prev)
}

// removeStale deletes the files the previous run wrote that this one did not, so a shape change does
// not leave a half-package behind.
func removeStale(out string, prev, now []string) error {
	keep := map[string]bool{}
	for _, f := range now {
		keep[f] = true
	}
	for _, f := range prev {
		if keep[f] {
			continue
		}
		if !safeRelativePath(f) {
			return fmt.Errorf("refusing to remove %q outside the package output folder", f)
		}
		if err := os.Remove(filepath.Join(out, filepath.FromSlash(f))); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// validateShapeFlags rejects a flag that belongs to another shape instead of ignoring it.
func validateShapeFlags(shape string, opts Options) error {
	if shape != "cli" {
		if len(opts.Bins) > 0 {
			return fmt.Errorf("--bin is for CLI packages; this is a %s package", shape)
		}
		if opts.Original != "" {
			return fmt.Errorf("--original is for CLI packages; this is a %s package", shape)
		}
	}
	if shape != "library" && opts.Fallback != "" {
		if shape == "cli" {
			return fmt.Errorf("--fallback is for library packages; a CLI package falls back to the original it depends on (--original)")
		}
		return fmt.Errorf("--fallback is for library packages; this is a %s package", shape)
	}
	return nil
}

// validNPMName is the name npm will publish: lowercase URL-safe ASCII, at most 214 characters,
// and for a scoped package exactly @scope/name with neither segment starting with `.` or `_`.
func validNPMName(name string) bool {
	scope, bare, scoped := "", name, strings.HasPrefix(name, "@")
	if scoped {
		rest := name[1:]
		if i := strings.IndexByte(rest, '/'); i >= 0 {
			scope, bare = rest[:i], rest[i+1:]
		} else {
			bare = ""
		}
	}
	segment := func(s string) bool {
		return s != "" && !strings.HasPrefix(s, ".") && !strings.HasPrefix(s, "_") && !strings.ContainsAny(s, "/@")
	}
	if !segment(bare) || (scoped && !segment(scope)) || len(name) > 214 {
		return false
	}
	for _, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || strings.ContainsRune("-._@/", c)) {
			return false
		}
	}
	return true
}

func validateNPMName(name string, fromFlag bool) error {
	if validNPMName(name) {
		return nil
	}
	if fromFlag {
		return fmt.Errorf("`--name %s` is not a valid npm package name (lowercase, URL-safe)", name)
	}
	return fmt.Errorf("`%s` is not a valid npm package name (lowercase, URL-safe); pass --name", name)
}

// validVersion accepts MAJOR.MINOR.PATCH with an optional -prerelease, as npm and PyPI do:
// no whitespace, no leading zeros in a number.
func validVersion(version string) bool {
	number := func(s string) bool {
		if s == "" {
			return false
		}
		for _, b := range []byte(s) {
			if b < '0' || b > '9' {
				return false
			}
		}
		return s == "0" || s[0] != '0'
	}
	core, pre := version, ""
	hasPre := false
	if i := strings.IndexByte(version, '-'); i >= 0 {
		core, pre, hasPre = version[:i], version[i+1:], true
	}
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return false
	}
	for _, p := range parts {
		if !number(p) {
			return false
		}
	}
	if !hasPre {
		return true
	}
	for _, id := range strings.Split(pre, ".") {
		if id == "" {
			return false
		}
		digits := true
		for _, b := range []byte(id) {
			if !(b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '-') {
				return false
			}
			if b < '0' || b > '9' {
				digits = false
			}
		}
		if digits && !number(id) {
			return false
		}
	}
	return true
}

func validateVersion(version string) error {
	if validVersion(version) {
		return nil
	}
	return fmt.Errorf("`--version %s` is not a valid package version (MAJOR.MINOR.PATCH, e.g. 1.2.0)", version)
}

// validCommandName is what npm's bin map accepts as a command.
func validCommandName(name string) bool {
	if name == "" {
		return false
	}
	for _, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || strings.ContainsRune("-._", c)) {
			return false
		}
	}
	return true
}

// commandNames defaults a CLI package's commands to the package name without its scope and
// rejects a name npm would not create a command for.
func commandNames(name string, requested []string) ([]string, error) {
	bins := requested
	if len(bins) == 0 {
		command := name
		if slash := strings.LastIndex(command, "/"); slash >= 0 {
			command = command[slash+1:]
		}
		bins = []string{command}
	}
	for _, bin := range bins {
		if !validCommandName(bin) {
			return nil, fmt.Errorf("`%s` is not a command name (lowercase letters, digits, `-`, `.` and `_`)", bin)
		}
	}
	return bins, nil
}

// validateOriginal checks the exact npm package a CLI package pins as its fallback.
func validateOriginal(spec string) error {
	i := strings.LastIndex(spec, "@")
	if i <= 0 || i == len(spec)-1 {
		return fmt.Errorf("--original takes <package>@<version>, not `%s`", spec)
	}
	name, version := spec[:i], spec[i+1:]
	if !validNPMName(name) {
		return fmt.Errorf("`%s` is not a valid npm package name (lowercase, URL-safe)", name)
	}
	core := version
	if plus := strings.IndexByte(version, '+'); plus >= 0 {
		build := version[plus+1:]
		ok := build != ""
		for _, id := range strings.Split(build, ".") {
			if id == "" {
				ok = false
				break
			}
			for _, b := range []byte(id) {
				if !(b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '-') {
					ok = false
				}
			}
		}
		if ok {
			core = version[:plus]
		} else {
			core = ""
		}
	}
	if !validVersion(core) {
		return fmt.Errorf("`%s` is not an exact version: the package pins the version it falls back to", version)
	}
	return nil
}

// safeRelativePath is a path the package may write or remove: slash-separated ordinary
// components only, never absolute and never reaching outside the output folder.
func safeRelativePath(path string) bool {
	if path == "" || strings.ContainsRune(path, '\x00') || strings.Contains(path, "\\") {
		return false
	}
	if strings.HasPrefix(path, "/") || filepath.IsAbs(path) || filepath.VolumeName(path) != "" {
		return false
	}
	for _, part := range strings.Split(path, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

// writableOutput permits a new or empty folder, or one a previous run stamped. A foreign
// non-empty folder is refused before anything in it is touched.
func writableOutput(out string) error {
	entries, err := os.ReadDir(out)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("reading %s: %w", out, err)
	}
	if len(entries) == 0 {
		return nil
	}
	if _, err := os.Stat(filepath.Join(out, Stamp)); err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("%s is not empty and was not written by `golang-anything package`; pass --out with an empty or new folder", out)
		}
		return err
	}
	return nil
}

// containsDir reports whether out is the crate folder or one of its parents. The package must
// never be laid out over the source it packages.
func containsDir(out, dir string) bool {
	rel, err := filepath.Rel(out, dir)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// packScript turns one built artifact into the platform package the loader requires:
//
//	node pack.mjs darwin-arm64 dist/            # writes mk-darwin-arm64/
//
// The workflow builds per platform and uploads; this is what a person runs on each artifact before
// publishing. It is a script of its own because packaging needs the artifact, and the artifact only
// exists after a build on that platform.
func packScript(name, version string) string {
	return fmt.Sprintf(`#!/usr/bin/env node
// Generated by golang-anything: assemble one platform package from a built artifact.
//
//   node pack.mjs <platform> <dist folder>
//
// Then publish the folder it writes. It never publishes anything itself.
import { mkdir, copyFile, writeFile, readdir } from 'node:fs/promises'
import { existsSync } from 'node:fs'
import path from 'node:path'

const [platform, dist] = process.argv.slice(2)
if (!platform || !dist) {
  console.error('usage: node pack.mjs <platform> <dist folder>')
  process.exit(2)
}
if (!existsSync(dist)) {
  console.error('no such folder: ' + dist)
  process.exit(2)
}

// One artifact per platform: the c-shared library, plus the addon that calls it.
const wanted = ['libport.dylib', 'libport.so', 'libport.dll', 'port.wasm', 'addon.node', 'index.cjs']
const present = (await readdir(dist)).filter(f => wanted.includes(f))
if (present.length === 0) {
  console.error('nothing to pack in ' + dist + ': expected one of ' + wanted.join(', '))
  process.exit(2)
}

const out = %q + '-' + platform
await mkdir(out, { recursive: true })
for (const file of present) await copyFile(path.join(dist, file), path.join(out, file))
await writeFile(path.join(out, 'package.json'), JSON.stringify({
  name: %q + '-' + platform,
  version: %q,
  description: 'The %s port of a library, built for ' + platform,
  license: 'MIT',
  main: present.includes('index.cjs') ? 'index.cjs' : undefined,
  files: present,
}, null, 2) + String.fromCharCode(10))
console.log('wrote ' + out + ' with ' + present.join(', '))
`, name, name, version, name)
}
