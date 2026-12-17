package record

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCopyCSharpSiblingsKeepsFoldersAndSkipsOutputs(t *testing.T) {
	src := t.TempDir()
	for _, d := range []string{"Collections", "bin", "obj"} {
		if err := os.MkdirAll(filepath.Join(src, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range map[string]string{
		"Unit.cs":                 "class U {}",
		"Helper.cs":               "class H {}",
		"Collections/Repeated.cs": "class R {}",
		"bin/Generated.cs":        "class G {}",
		"obj/Generated2.cs":       "class G2 {}",
	} {
		if err := os.WriteFile(filepath.Join(src, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	dst := t.TempDir()
	if err := CopyCSharpSiblings(filepath.Join(src, "Unit.cs"), dst); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Sib/Helper.cs", "Sib/Collections/Repeated.cs"} {
		if _, err := os.Stat(filepath.Join(dst, want)); err != nil {
			t.Errorf("%s was not copied: %v", want, err)
		}
	}
	for _, unexpected := range []string{"Sib/Unit.cs", "Sib/bin/Generated.cs", "Sib/obj/Generated2.cs"} {
		if _, err := os.Stat(filepath.Join(dst, unexpected)); err == nil {
			t.Errorf("%s should not have been copied", unexpected)
		}
	}
}
