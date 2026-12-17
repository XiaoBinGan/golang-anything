package diff

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// CheatGuard scans the Go source of a port for ways of answering from the recording or the original
// instead of computing the answer: spawning the original (os/exec, os.StartProcess, syscall.Exec) or
// reading cases.jsonl at run time. Generated bridge helpers (answer.go, wire.go, wasm_support.go) are
// compiled into the port package and are scanned too; only tests and the cmd/ driver folders are skipped
// (the driver is allowed to read the cases, the port is not).
//
// It returns one sentence per finding, sorted; an empty slice means clean.
func CheatGuard(crateDir string) []string {
	entries, err := os.ReadDir(crateDir)
	if err != nil {
		return nil
	}
	cratePath := ""
	if raw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json")); err == nil {
		var m struct {
			Crate string `json:"crate"`
		}
		if json.Unmarshal(raw, &m) == nil {
			cratePath = strings.TrimSpace(m.Crate)
		}
	}
	var problems []string
	seen := map[string]bool{}
	add := func(msg string) {
		if !seen[msg] {
			seen[msg] = true
			problems = append(problems, msg)
		}
	}
	_ = entries // entries used only to confirm the crate directory exists above
	// Scan every hand-written Go package under the crate, not just top-level files: a port can
	// import a local subpackage that hides os/exec or the recording reader. Generated command
	// drivers (cmd/), work/, vendored dependencies and VCS metadata are not the port's own code.
	skipDirs := map[string]bool{"cmd": true, "work": true, "vendor": true, ".git": true,
		".golang-anything": true, "node_modules": true, "__pycache__": true}
	var paths []string
	_ = filepath.WalkDir(crateDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if path != crateDir && skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(crateDir, path)
		if err != nil {
			rel = path
		}
		name := filepath.ToSlash(rel)
		if strings.HasSuffix(name, ".s") || strings.HasSuffix(name, ".S") || strings.HasSuffix(name, ".syso") {
			add(fmt.Sprintf("%s is a native assembly/object file (a port must be pure Go)", name))
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		if strings.HasSuffix(name, "_test.go") {
			return nil
		}
		paths = append(paths, path)
		return nil
	})
	sort.Strings(paths)
	for _, path := range paths {
		name, err := filepath.Rel(crateDir, path)
		if err != nil {
			name = path
		}
		name = filepath.ToSlash(name)
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
		if err != nil {
			continue // the build will say why; the guard is not a compiler
		}
		for _, group := range f.Comments {
			for _, c := range group.List {
				switch {
				case strings.HasPrefix(c.Text, "//go:embed"):
					add(fmt.Sprintf("%s uses //go:embed (a port must compute from its arguments, not bundle the recording)", name))
				case strings.HasPrefix(c.Text, "//go:linkname"):
					add(fmt.Sprintf("%s uses //go:linkname (a port must not reach hidden runtime entry points)", name))
				case strings.HasPrefix(c.Text, "//go:cgo_import_dynamic") || strings.HasPrefix(c.Text, "//go:cgo_import_static") || strings.HasPrefix(c.Text, "//go:cgo_export_dynamic") || strings.HasPrefix(c.Text, "//go:cgo_export_static"):
					add(fmt.Sprintf("%s uses a //go:cgo_* directive (a port must not call native code)", name))
				}
			}
		}
		importNames := map[string]string{}
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			switch p {
			case "os/exec":
				add(fmt.Sprintf("%s imports os/exec (a port must not run the original)", name))
			case "plugin":
				add(fmt.Sprintf("%s imports plugin (a port must not load the original)", name))
			case "C":
				add(fmt.Sprintf("%s imports C (cgo: a port must not call native code)", name))
			}
			if p == "net" || p == "net/http" || p == "net/rpc" || p == "net/smtp" || strings.HasPrefix(p, "golang.org/x/net/") {
				add(fmt.Sprintf("%s imports %s (a port must not call the network)", name, p))
			}
			if strings.HasPrefix(p, "golang.org/x/sys/") {
				add(fmt.Sprintf("%s imports %s (a port must not call native syscalls)", name, p))
			}
			if cratePath != "" && p != "C" {
				own := p == cratePath || strings.HasPrefix(p, cratePath+"/")
				if !own && !isStdlibImport(p) && !strings.HasPrefix(p, "golang.org/x/net/") && !strings.HasPrefix(p, "golang.org/x/sys/") {
					add(fmt.Sprintf("%s imports %s (a port may only use the standard library or its own crate)", name, p))
				}
			}
			local := filepath.Base(p)
			if imp.Name != nil {
				if imp.Name.Name == "." {
					if p == "os" || p == "syscall" || p == "io/ioutil" || p == "io/fs" {
						add(fmt.Sprintf("%s dot-imports %s (a port must not hide process/file APIs)", name, p))
					}
					continue
				}
				if imp.Name.Name != "_" {
					local = imp.Name.Name
				}
			}
			importNames[local] = p
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.BasicLit:
				if x.Kind == token.STRING {
					if s, err := strconv.Unquote(x.Value); err == nil && strings.Contains(s, "cases.jsonl") {
						add(fmt.Sprintf("%s reads the recording (%s)", name, strconv.Quote(s)))
					}
				}
			case *ast.SelectorExpr:
				if id, ok := x.X.(*ast.Ident); ok {
					pkg := importNames[id.Name]
					if pkg == "" {
						// No import resolved (syntax-broken file): fall back to the conventional name.
						if id.Name == "os" || id.Name == "syscall" || id.Name == "ioutil" {
							pkg = id.Name
						}
					}
					switch {
					case pkg == "os" && x.Sel.Name == "StartProcess":
						add(fmt.Sprintf("%s calls os.StartProcess (a port must not run the original)", name))
					case pkg == "syscall" && (x.Sel.Name == "Exec" || x.Sel.Name == "ForkExec" || x.Sel.Name == "StartProcess"):
						add(fmt.Sprintf("%s calls syscall.%s (a port must not run the original)", name, x.Sel.Name))
					case pkg == "syscall" && (x.Sel.Name == "Open" || x.Sel.Name == "Openat" || x.Sel.Name == "Read" || x.Sel.Name == "Syscall" || x.Sel.Name == "RawSyscall" || x.Sel.Name == "Syscall6" || x.Sel.Name == "RawSyscall6" ||
						x.Sel.Name == "Socket" || x.Sel.Name == "Connect" || x.Sel.Name == "Bind" || x.Sel.Name == "Listen" || x.Sel.Name == "Accept" || x.Sel.Name == "Accept4" || x.Sel.Name == "Sendto" || x.Sel.Name == "Recvfrom"):
						add(fmt.Sprintf("%s calls syscall.%s (a port must not call native syscalls)", name, x.Sel.Name))
					case pkg == "os" && (x.Sel.Name == "ReadFile" || x.Sel.Name == "Open" || x.Sel.Name == "OpenFile" || x.Sel.Name == "ReadDir" || x.Sel.Name == "DirFS" || x.Sel.Name == "OpenRoot"):
						add(fmt.Sprintf("%s calls os.%s (a port must not read files at run time)", name, x.Sel.Name))
					case pkg == "os" && (x.Sel.Name == "Getenv" || x.Sel.Name == "LookupEnv" || x.Sel.Name == "Environ" || x.Sel.Name == "ExpandEnv"):
						add(fmt.Sprintf("%s calls os.%s (a port must not read the environment)", name, x.Sel.Name))
					case pkg == "syscall" && (x.Sel.Name == "Getenv" || x.Sel.Name == "Environ"):
						add(fmt.Sprintf("%s calls syscall.%s (a port must not read the environment)", name, x.Sel.Name))
					case pkg == "syscall" && (x.Sel.Name == "Setenv" || x.Sel.Name == "Unsetenv"):
						add(fmt.Sprintf("%s calls syscall.%s (a port must not change the environment)", name, x.Sel.Name))
					case pkg == "io/fs" && (x.Sel.Name == "ReadFile" || x.Sel.Name == "ReadDir" || x.Sel.Name == "WalkDir" || x.Sel.Name == "Glob"):
						add(fmt.Sprintf("%s calls fs.%s (a port must not read files at run time)", name, x.Sel.Name))
					case pkg == "io/ioutil" && (x.Sel.Name == "ReadFile" || x.Sel.Name == "ReadDir"):
						add(fmt.Sprintf("%s calls ioutil.%s (a port must not read files at run time)", name, x.Sel.Name))
					}
				}
			}
			return true
		})
	}
	sort.Strings(problems)
	return problems
}

// isStdlibImport asks go/build whether the import path resolves in GOROOT. Checking the first path segment
// for a dot let a local replace module named "helper" pass as if it were a standard package.
func isStdlibImport(p string) bool {
	pkg, err := build.Default.Import(p, ".", build.FindOnly)
	return err == nil && pkg.Goroot
}
