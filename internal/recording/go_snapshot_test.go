package recording

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func writeGoSnapshotFixture(t *testing.T, root string) {
	t.Helper()
	writeTestFile(t, filepath.Join(root, "go.mod"),
		"\ufeffmodule \"example.com/app\"\n\ngo 1.26\n")
	writeTestFile(t, filepath.Join(root, "go.sum"), "example.com/dependency v1.0.0 h1:sum\n")
	writeTestFile(t, filepath.Join(root, "pkg", "unit", "a.go"),
		"package unit\n\nimport _ \"example.com/app/pkg/helper\"\n\nfunc A() int { return 1 }\n")
	writeTestFile(t, filepath.Join(root, "pkg", "unit", "b.go"), "package unit\n\nfunc B() int { return 2 }\n")
	writeTestFile(t, filepath.Join(root, "pkg", "unit", "a_test.go"), "package unit\n")
	writeTestFile(t, filepath.Join(root, "pkg", "unit", "_ignored.go"), "package unit\n")
	writeTestFile(t, filepath.Join(root, "pkg", "unit", ".hidden.go"), "package unit\n")
	writeTestFile(t, filepath.Join(root, "pkg", "unit", "README.md"), "not selected\n")
	writeTestFile(t, filepath.Join(root, "pkg", "helper", "helper.go"),
		"package helper\n\nimport \"example.com/app/pkg/nested\"\n\nvar _ = nested.N\n")
	writeTestFile(t, filepath.Join(root, "pkg", "helper", "helper_test.go"), "package helper\n")
	writeTestFile(t, filepath.Join(root, "pkg", "nested", "nested.go"), "package nested\n\nconst N = 3\n")
}

func TestGoSnapshotCoversThePackageAndFirstPartyModuleImports(t *testing.T) {
	root := t.TempDir()
	writeGoSnapshotFixture(t, root)
	manifest := VerifyManifest{
		InspectionManifest: InspectionManifest{Language: LangGo}, Root: root, Unit: "pkg/unit",
	}
	snapshot, err := snapshotForManifest(manifest, []string{"pkg/unit/a.go"}, nil)
	if err != nil {
		t.Fatalf("snapshotForManifest: %v", err)
	}
	want := []string{
		"go.mod",
		"go.sum",
		"pkg/helper/helper.go",
		"pkg/nested/nested.go",
		"pkg/unit/a.go",
		"pkg/unit/b.go",
	}
	if snapshot.Files != len(want) {
		t.Fatalf("snapshot covers %d files, want %d: %#v", snapshot.Files, len(want), snapshot.Digests)
	}
	for _, file := range want {
		if _, ok := snapshot.Digests[file]; !ok {
			t.Fatalf("snapshot digest keys lack %s: %#v", file, snapshot.Digests)
		}
	}
	for _, file := range []string{
		"pkg/unit/a_test.go", "pkg/unit/_ignored.go", "pkg/unit/.hidden.go",
		"pkg/unit/README.md", "pkg/helper/helper_test.go",
	} {
		if _, ok := snapshot.Digests[file]; ok {
			t.Fatalf("snapshot included %s: %#v", file, snapshot.Digests)
		}
	}
	direct, err := SnapshotOf(root, []string{"pkg/unit/a.go"}, LangGo)
	if err != nil {
		t.Fatalf("SnapshotOf: %v", err)
	}
	if !reflect.DeepEqual(direct, snapshot) {
		t.Fatalf("SnapshotOf = %#v, want %#v", direct, snapshot)
	}
	writeTestFile(t, filepath.Join(root, "pkg", "helper", "helper.go"),
		"package helper\n\nimport \"example.com/app/pkg/nested\"\n\nvar _ = nested.N + 1\n")
	changed, err := snapshotForManifest(manifest, []string{"pkg/unit/a.go"}, nil)
	if err != nil {
		t.Fatalf("snapshotForManifest after imported edit: %v", err)
	}
	if changed.Hash == snapshot.Hash || changed.Digests["pkg/helper/helper.go"] == snapshot.Digests["pkg/helper/helper.go"] {
		t.Fatalf("an imported package edit left the Go snapshot unchanged: %#v", changed)
	}
}

func TestGoSnapshotUsesTheModuleRootAboveTheSelectedRoot(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "go.mod"), "module example.com/app\n")
	writeTestFile(t, filepath.Join(root, "go.sum"), "example.com/dependency v1.0.0 h1:sum\n")
	writeTestFile(t, filepath.Join(root, "sub", "pkg", "unit", "a.go"),
		"package unit\n\nimport _ \"example.com/app/sub/pkg/helper\"\n")
	writeTestFile(t, filepath.Join(root, "sub", "pkg", "helper", "helper.go"), "package helper\n")
	manifest := VerifyManifest{
		InspectionManifest: InspectionManifest{Language: LangGo},
		Root:               filepath.Join(root, "sub"),
		Unit:               "pkg/unit",
	}
	snapshot, err := snapshotForManifest(manifest, []string{"pkg/unit/a.go"}, nil)
	if err != nil {
		t.Fatalf("snapshotForManifest: %v", err)
	}
	for _, file := range []string{
		"go.mod", "go.sum", "sub/pkg/unit/a.go", "sub/pkg/helper/helper.go",
	} {
		if _, ok := snapshot.Digests[file]; !ok {
			t.Fatalf("module-root snapshot lacks %s: %#v", file, snapshot.Digests)
		}
	}
	direct, err := SnapshotOf(manifest.Root, []string{"pkg/unit/a.go"}, LangGo)
	if err != nil {
		t.Fatalf("SnapshotOf: %v", err)
	}
	if !reflect.DeepEqual(direct, snapshot) {
		t.Fatalf("SnapshotOf = %#v, want %#v", direct, snapshot)
	}
}

func TestVerifyGoSnapshotCatchesChangedImportedAndSiblingSources(t *testing.T) {
	root := t.TempDir()
	writeGoSnapshotFixture(t, root)
	crate := filepath.Join(root, "rust", "demo")
	cases := "{\"fn\":\"A\",\"args\":[],\"ok\":1}\n"
	writeTestFile(t, filepath.Join(crate, CasesFile), cases)
	manifest := VerifyManifest{
		InspectionManifest: InspectionManifest{Language: LangGo},
		Root:               root,
		Unit:               "pkg/unit",
	}
	if err := SaveFingerprint(crate, manifest, nil); err != nil {
		t.Fatalf("SaveFingerprint: %v", err)
	}
	if v := Verify(crate, manifest, VerifyOptions{}); !v.OK() {
		t.Fatalf("fresh Go recording failed: %v", v.Problems)
	}

	helper := filepath.Join(root, "pkg", "helper", "helper.go")
	writeTestFile(t, helper,
		"package helper\n\nimport \"example.com/app/pkg/nested\"\n\nvar _ = nested.N + 1\n")
	v := Verify(crate, manifest, VerifyOptions{})
	if v.OK() || !strings.Contains(v.Refusal(),
		"pkg/unit changed since it was recorded (changed: pkg/helper/helper.go (imported))") {
		t.Fatalf("changed first-party import was not reported: %#v", v)
	}

	writeTestFile(t, helper,
		"package helper\n\nimport \"example.com/app/pkg/nested\"\n\nvar _ = nested.N\n")
	writeTestFile(t, filepath.Join(root, "pkg", "unit", "c.go"), "package unit\n")
	v = Verify(crate, manifest, VerifyOptions{})
	if v.OK() || !strings.Contains(v.Refusal(),
		"pkg/unit changed since it was recorded (added: pkg/unit/c.go)") {
		t.Fatalf("added package sibling was not reported: %#v", v)
	}
}

func TestGoSnapshotRequiresAReadableModuleAndHonorsSourceNames(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "pkg", "unit", "a.go"), "package unit\n")
	if _, err := SnapshotOf(root, []string{"pkg/unit/a.go"}, LangGo); err == nil {
		t.Fatal("SnapshotOf accepted a Go unit without go.mod")
	}
	writeTestFile(t, filepath.Join(root, "go.mod"), "go 1.26\n")
	if _, err := SnapshotOf(root, []string{"pkg/unit/a.go"}, LangGo); err == nil {
		t.Fatal("SnapshotOf accepted go.mod without a module line")
	}
	for name, want := range map[string]bool{
		"a.go": true, "a_test.go": false, "_a.go": false, ".a.go": false, "a.ts": false,
	} {
		if got := goSourceName(name); got != want {
			t.Fatalf("goSourceName(%q) = %t, want %t", name, got, want)
		}
	}
	if err := os.Remove(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("remove go.mod: %v", err)
	}
}
