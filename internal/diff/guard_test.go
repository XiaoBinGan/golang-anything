package diff

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheatGuardReportsSpawnAndReading(t *testing.T) {
	dir := t.TempDir()
	src := `package port

import "os/exec"

var _ = "cases.jsonl"

func look() {
	_, _ = exec.Command("node", "orig.js").Run()
}
`
	if err := os.WriteFile(filepath.Join(dir, "port.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(CheatGuard(dir), "\n")
	for _, want := range []string{"imports os/exec", "reads the recording"} {
		if !strings.Contains(got, want) {
			t.Errorf("CheatGuard did not report %q:\n%s", want, got)
		}
	}
}

func TestCheatGuardAllowsTheDriverAndACleanPort(t *testing.T) {
	dir := t.TempDir()
	port := `package port

func f(x string) string { return x }
`
	if err := os.WriteFile(filepath.Join(dir, "port.go"), []byte(port), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := filepath.Join(dir, "cmd", "driver")
	if err := os.MkdirAll(cmd, 0o755); err != nil {
		t.Fatal(err)
	}
	driver := `package main

import "os/exec"

var _ = "cases.jsonl"
func main() { _ = exec.Command("node", "x").Run() }
`
	if err := os.WriteFile(filepath.Join(cmd, "main.go"), []byte(driver), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := CheatGuard(dir); len(got) != 0 {
		t.Errorf("CheatGuard flagged a clean port or the generated cmd driver: %v", got)
	}
}

func TestCheatGuardScansAnswerWireAndWasmFiles(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"answer.go", "wire.go", "wasm_support.go"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("package port\nvar _ = \"cases.jsonl\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := strings.Join(CheatGuard(dir), "\n")
	for _, name := range []string{"answer.go reads the recording", "wire.go reads the recording", "wasm_support.go reads the recording"} {
		if !strings.Contains(got, name) {
			t.Errorf("CheatGuard did not scan generated port file %q:\n%s", name, got)
		}
	}
}

func TestCheatGuardScansPortSubpackages(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "internal", "cheat")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "cheat.go"), []byte("package cheat\nimport \"os/exec\"\nfunc Run() { _ = exec.Command(\"node\", \"orig.js\").Run() }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "port.go"), []byte("package port\nfunc F() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(CheatGuard(dir), "\n")
	if !strings.Contains(got, "internal/cheat/cheat.go imports os/exec") {
		t.Errorf("subpackage cheat was not reported: %s", got)
	}
	// Generated command drivers remain allowed.
	cmdDir := filepath.Join(dir, "cmd", "portctl")
	if err := os.MkdirAll(cmdDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cmdDir, "main.go"), []byte("package main\nimport \"os/exec\"\nfunc main() { _ = exec.Command(\"x\") }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got = strings.Join(CheatGuard(dir), "\n")
	if strings.Contains(got, "cmd/portctl") {
		t.Errorf("generated cmd driver was flagged: %s", got)
	}
	if !strings.Contains(got, "internal/cheat/cheat.go imports os/exec") {
		t.Errorf("subpackage finding vanished after adding generated files: %s", got)
	}
}

func TestCheatGuardRejectsEmbedLinknameAndRuntimeFileReads(t *testing.T) {
	dir := t.TempDir()
	src := `package port

import (
	_ "embed"
	"os"
)

//go:embed cases.jsonl
var hidden string
//go:linkname secret runtime.secret
func secret()
//go:cgo_import_dynamic libc_system system "/usr/lib/libSystem.B.dylib"

func load() ([]byte, error) { return os.ReadFile("cases" + ".jsonl") }
`
	if err := os.WriteFile(filepath.Join(dir, "cheat.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(CheatGuard(dir), "\n")
	for _, want := range []string{"//go:embed", "//go:linkname", "uses a //go:cgo_* directive", "calls os.ReadFile"} {
		if !strings.Contains(got, want) {
			t.Errorf("CheatGuard did not report %q:\n%s", want, got)
		}
	}
}

func TestCheatGuardResolvesAliasedImports(t *testing.T) {
	dir := t.TempDir()
	src := `package port

import (
	o "os"
	s "syscall"
	f "io/ioutil"
)

func load() { _, _ = o.ReadFile("x"); _, _ = f.ReadFile("y"); _ = s.Exec("x", nil, nil) }
`
	if err := os.WriteFile(filepath.Join(dir, "alias.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(CheatGuard(dir), "\n")
	for _, want := range []string{"calls os.ReadFile", "calls ioutil.ReadFile", "calls syscall.Exec"} {
		if !strings.Contains(got, want) {
			t.Errorf("CheatGuard did not report %q through an alias:\n%s", want, got)
		}
	}
	dot := filepath.Join(dir, "dot.go")
	if err := os.WriteFile(dot, []byte("package port\nimport . \"os\"\nfunc f() { _, _ = ReadFile(\"x\") }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got = strings.Join(CheatGuard(dir), "\n")
	if !strings.Contains(got, "dot-imports os") {
		t.Errorf("CheatGuard did not reject a dot import of os:\n%s", got)
	}
}

func TestCheatGuardRejectsNetworkImportsAndEnvironmentReads(t *testing.T) {
	dir := t.TempDir()
	src := `package port

import (
	"net/http"
	"os"
	"syscall"
)

func look() {
	_, _ = http.Get("http://127.0.0.1:8080/")
	_ = os.Getenv("ORIGINAL_URL")
	_ = os.ExpandEnv("$ORIGINAL_URL")
	_, _ = syscall.Getenv("ORIGINAL_URL")
	_ = syscall.Environ()
	_ = syscall.Setenv("ORIGINAL_URL", "x")
	_ = syscall.Unsetenv("ORIGINAL_URL")
}
`
	if err := os.WriteFile(filepath.Join(dir, "net.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(CheatGuard(dir), "\n")
	for _, want := range []string{"imports net/http (a port must not call the network)", "calls os.Getenv (a port must not read the environment)", "calls os.ExpandEnv (a port must not read the environment)", "calls syscall.Getenv (a port must not read the environment)", "calls syscall.Environ (a port must not read the environment)", "calls syscall.Setenv (a port must not change the environment)", "calls syscall.Unsetenv (a port must not change the environment)"} {
		if !strings.Contains(got, want) {
			t.Errorf("CheatGuard did not report %q:\n%s", want, got)
		}
	}
}

func TestCheatGuardRejectsCgoImports(t *testing.T) {
	dir := t.TempDir()
	src := `package port

/*
#include <stdlib.h>
*/
import "C"

func look() { C.system(C.CString("node orig.js")) }
`
	if err := os.WriteFile(filepath.Join(dir, "cgo.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(CheatGuard(dir), "\n")
	if !strings.Contains(got, "imports C (cgo: a port must not call native code)") {
		t.Errorf("CheatGuard did not reject cgo:\n%s", got)
	}
}

func TestCheatGuardRejectsSyscallOpenAndXSys(t *testing.T) {
	dir := t.TempDir()
	src := `package port

import (
	"syscall"
	"golang.org/x/sys/unix"
)

func load() {
	_, _ = syscall.Open("cases.jsonl", syscall.O_RDONLY, 0)
	_, _, _ = syscall.Syscall(0, 0, 0, 0)
	_, _ = syscall.Socket(2, 1, 0)
	_, _ = unix.Read(0, nil)
}
`
	if err := os.WriteFile(filepath.Join(dir, "syscall_cheat.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(CheatGuard(dir), "\n")
	for _, want := range []string{
		"calls syscall.Open (a port must not call native syscalls)",
		"calls syscall.Syscall (a port must not call native syscalls)",
		"calls syscall.Socket (a port must not call native syscalls)",
		"imports golang.org/x/sys/unix (a port must not call native syscalls)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("CheatGuard did not report %q:\n%s", want, got)
		}
	}
}

func TestCheatGuardRejectsFSHelpers(t *testing.T) {
	dir := t.TempDir()
	src := `package port

import (
	"io/fs"
	"os"
)

func load() { _, _ = fs.ReadFile(os.DirFS("."), "cases" + ".jsonl") }
`
	if err := os.WriteFile(filepath.Join(dir, "fs.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(CheatGuard(dir), "\n")
	for _, want := range []string{"calls os.DirFS", "calls fs.ReadFile"} {
		if !strings.Contains(got, want) {
			t.Errorf("CheatGuard did not report %q:\n%s", want, got)
		}
	}
}

func TestCheatGuardRejectsAssemblyAndSysoFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "native_amd64.s"), []byte("TEXT ·noop(SB), NOSPLIT, $0-0\nRET\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "blob.syso"), []byte("binary"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(CheatGuard(dir), "\n")
	for _, want := range []string{
		"native_amd64.s is a native assembly/object file (a port must be pure Go)",
		"blob.syso is a native assembly/object file (a port must be pure Go)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("CheatGuard did not report %q:\n%s", want, got)
		}
	}
}

func TestCheatGuardRejectsOpenRoot(t *testing.T) {
	dir := t.TempDir()
	src := `package port

import "os"

func load() { _, _ = os.OpenRoot(".") }
`
	if err := os.WriteFile(filepath.Join(dir, "root.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(CheatGuard(dir), "\n"); !strings.Contains(got, "calls os.OpenRoot (a port must not read files at run time)") {
		t.Errorf("CheatGuard did not reject os.OpenRoot:\n%s", got)
	}
}

func TestCheatGuardRejectsExternalModuleImports(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(`{"crate":"example.com/mod/go-ports/u"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	src := `package port

import "example.com/mod/helper"

var _ = helper.X
`
	if err := os.WriteFile(filepath.Join(dir, "port.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(CheatGuard(dir), "\n")
	if !strings.Contains(got, "imports example.com/mod/helper (a port may only use the standard library or its own crate)") {
		t.Errorf("CheatGuard did not reject external helper module:\n%s", got)
	}
	// A local replacement module whose import path has no dot was treated as a standard library package
	// when only the first path segment was checked.
	if err := os.WriteFile(filepath.Join(dir, "port.go"), []byte("package port\nimport \"helper\"\nvar _ = helper.X\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got = strings.Join(CheatGuard(dir), "\n")
	if !strings.Contains(got, "imports helper (a port may only use the standard library or its own crate)") {
		t.Errorf("CheatGuard did not reject a dotless replacement module:\n%s", got)
	}
	own := `package port

import u "example.com/mod/go-ports/u/sub"

var _ = u.X
`
	if err := os.WriteFile(filepath.Join(dir, "port.go"), []byte(own), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(CheatGuard(dir), "\n"); strings.Contains(got, "external") || strings.Contains(got, "may only use") {
		t.Errorf("CheatGuard flagged its own crate import:\n%s", got)
	}
}
