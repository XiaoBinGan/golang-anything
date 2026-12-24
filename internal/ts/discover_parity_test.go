package ts

import (
	"os"
	"path/filepath"
	"testing"
)

func writeDiscoverFile(t *testing.T, root, rel, body string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDiscoverFallsBackToStablePackageNames(t *testing.T) {
	root := t.TempDir()
	writeDiscoverFile(t, root, "package.json", `{"name":"   ","dependencies":{"zod":"^3"}}`)
	writeDiscoverFile(t, root, "src/index.ts", "export const f = (n: number): number => n + 1\n")
	writeDiscoverFile(t, root, "packages/lib/package.json", `{"peerDependencies":{"zod":"^3","react":"^18"},"optionalDependencies":{"chalk":"^5"},"devDependencies":{"vite":"^5"}}`)
	writeDiscoverFile(t, root, "packages/lib/index.ts", "export const g = (n: number): number => n * 2\n")

	ws, err := Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]string{}
	for _, pkg := range ws.Packages {
		names[pkg.Dir] = pkg.Name
	}
	if names[""] != "root" {
		t.Errorf("root package name = %q, want root", names[""])
	}
	if names["packages/lib"] != "packages/lib" {
		t.Errorf("nested package name = %q, want its workspace folder", names["packages/lib"])
	}
	for _, pkg := range ws.Packages {
		if pkg.Dir == "packages/lib" {
			want := []string{"chalk", "react", "zod"}
			if len(pkg.Deps) != len(want) {
				t.Fatalf("nested runtime deps = %v, want %v", pkg.Deps, want)
			}
			for i, dep := range want {
				if pkg.Deps[i] != dep {
					t.Fatalf("nested runtime deps = %v, want %v", pkg.Deps, want)
				}
			}
			if len(pkg.DevDeps) != 1 || pkg.DevDeps[0] != "vite" {
				t.Fatalf("nested dev deps = %v, want [vite]", pkg.DevDeps)
			}
		}
	}
}

func TestDiscoverSkipsInvalidNestedManifestsButKeepsSource(t *testing.T) {
	root := t.TempDir()
	writeDiscoverFile(t, root, "package.json", `{"name":"app"}`)
	writeDiscoverFile(t, root, "src/index.ts", "export const f = (n: number): number => n\n")
	writeDiscoverFile(t, root, "templates/app/package.json", `{
  "name": "<%= name %>",
  "private": <%= isPrivate %>
}`)
	writeDiscoverFile(t, root, "templates/app/index.ts", "export const template = (n: number): number => n\n")

	ws, err := Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(ws.Packages) != 1 || ws.Packages[0].Name != "app" {
		t.Fatalf("packages = %+v", ws.Packages)
	}
	if len(ws.Files) != 2 {
		t.Fatalf("source files = %+v, want both valid source files", ws.Files)
	}
}

func TestDiscoverSkipsAnUnreadableNestedFolder(t *testing.T) {
	root := t.TempDir()
	writeDiscoverFile(t, root, "package.json", `{"name":"app"}`)
	writeDiscoverFile(t, root, "src/index.ts", "export const f = (n: number): number => n\n")
	writeDiscoverFile(t, root, "secret/private.ts", "export const hidden = (n: number): number => n\n")
	secret := filepath.Join(root, "secret")
	if err := os.Chmod(secret, 0); err != nil {
		t.Skipf("chmod unsupported: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(secret, 0o755) })
	if entries, err := os.ReadDir(secret); err == nil && len(entries) > 0 {
		t.Skip("current user can read mode-000 folders")
	}

	ws, err := Discover(root)
	if err != nil {
		t.Fatalf("an unreadable nested folder aborted discovery: %v", err)
	}
	if len(ws.Files) != 1 || ws.Files[0].Path != "src/index.ts" {
		t.Fatalf("files = %+v, want only src/index.ts", ws.Files)
	}
}
