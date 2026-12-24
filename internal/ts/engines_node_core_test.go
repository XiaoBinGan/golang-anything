package ts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func engineFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestNodeEngineRangesReadAsNPM(t *testing.T) {
	version, ok := ParseVersion("v22.23.5")
	if !ok {
		t.Fatal("parse")
	}
	cases := []struct {
		spec string
		want bool
	}{
		{">= 24.16.0", false},
		{">=24.16.0", false},
		{">=24.16", false},
		{"^18 || >=20", true},
		{">=22 <23", true},
		{"^22.0.0", true},
		{"22.23.5", true},
		{"22", true},
		{"*", true},
		{"", true},
		{">=22.23.1-rc.1", true},
		{"^22.23.1-rc.1", true},
		{">22.23.1-rc.1", true},
		{"<=22.23.1-rc.1", false},
		{"22.23.1-rc.1", false},
		{"20 - 22.23.1-rc.1", false},
	}
	for _, tc := range cases {
		got, readable := Satisfies(version, tc.spec)
		if !readable || got != tc.want {
			t.Errorf("%s in %q = %v, %v; want %v, true", "v22.23.5", tc.spec, got, readable, tc.want)
		}
	}

	more := []struct {
		version string
		spec    string
		want    bool
	}{
		{"v24.16.0", ">= 24.16.0", true},
		{"v25.0.0", ">=24.16.0", true},
		{"v19.1.0", "^18 || >=20", false},
		{"v18.20.1", "^18 || >=20", true},
		{"v24.15.0", "^18 || >=20", true},
		{"v21.9.9", ">=18.0.0 <22", true},
		{"v22.0.0", ">=18.0.0 <22", false},
		{"v20.11.1", "20.x", true},
		{"v21.0.0", "20.x", false},
		{"v20.1.9", "~20.1", true},
		{"v20.2.0", "~20.1", false},
		{"v24.15.0", "24", true},
		{"v25.0.0", "24", false},
		{"v24.16.1", "v24.16.0", false},
		{"v24.16.3", "24.16", true},
		{"v2.3.9", "1.2.3 - 2.3", true},
		{"v2.4.0", "1.2.3 - 2.3", false},
		{"v2.3.4", "1.2.3 - 2.3.4", true},
		{"v20.9.0", ">20", false},
		{"v21.0.0", ">20", true},
		{"v20.9.0", "<=20", true},
		{"v21.0.0", "<=20", false},
		{"v0.2.9", "^0.2.3", true},
		{"v0.3.0", "^0.2.3", false},
		{"v0.0.4", "^0.0.3", false},
		{"v22.23.5", "^22.6.0", true},
		{"v23.0.0", "^22.6.0", false},
		{"v18.5.0", ">18", false},
		{"v19.1.0", ">18", true},
		{"v19.1.0", ">18.0.0", true},
		{"v24.1.0", "v24.1.0", true},
		{"v24.1.1", "24.1.0", false},
		{"v22.23.1", "22.23.1+build-x", true},
		{"v22.23.1", ">22.23.1+build-x", false},
		{"v24.16.0", ">= 24.16.0", true},
		{"v21.9.9", ">=18.0.0 <22", true},
		{"v22.0.0", ">=18.0.0 <22", false},
		{"v20.11.1", "20.x", true},
		{"v21.0.0", "20.x", false},
		{"v20.1.9", "~20.1", true},
		{"v20.2.0", "~20.1", false},
	}
	for _, tc := range more {
		v, ok := ParseVersion(tc.version)
		if !ok {
			t.Fatalf("parse %q", tc.version)
		}
		got, readable := Satisfies(v, tc.spec)
		if !readable || got != tc.want {
			t.Errorf("%s in %q = %v, %v; want %v, true", tc.version, tc.spec, got, readable, tc.want)
		}
	}
}

func TestNodeEngineHyphenRangesAllowWhitespace(t *testing.T) {
	cases := []struct {
		spec string
		want bool
		read bool
	}{
		{"1.2.3  -  2.3.4", true, true},
		{"1.2.3\t-\t2.3.4", true, true},
		{"1.2.3 - x.x", true, true},
		{"1.2.3\t-\t*", true, true},
		{"1.2.3\t-\tX", true, true},
		{"1.2.3\t-\t-", false, false},
		{"1.2.3\t-\t-bogus", false, false},
		{"-bogus\t-\t999", false, false},
		{"1.2.3\t-\t--", false, false},
		{"1.2.3\t-\t-1", false, false},
		{"1.2.3\t-\t2.x.bad", false, false},
		{"1.2.3\t-\t2.x.4.5", false, false},
		{"1.2.3 - 2.3.4 <3", false, false},
		{"-", false, false},
		{"-rc.1", false, false},
		{"v", false, false},
		{">", false, false},
		{">=20 <", false, false},
		{"20 -", false, false},
		{"2.x.bad", false, false},
		{"lts/iron", false, false},
		{"node", false, false},
	}
	v, _ := ParseVersion("v2.3.4")
	for _, tc := range cases {
		got, readable := Satisfies(v, tc.spec)
		if got != tc.want || readable != tc.read {
			t.Errorf("%q => %v, %v; want %v, %v", tc.spec, got, readable, tc.want, tc.read)
		}
	}
	if got, readable := Satisfies(v, "1.2.3 - 2.3"); !readable || !got {
		t.Errorf("v2.3.4 in upper bound 2.3 = %v, %v", got, readable)
	}
	v20, _ := ParseVersion("20.0.0")
	if got, readable := Satisfies(v20, "1.2.3\t-\t*"); !readable || !got {
		t.Errorf("20.0.0 with wildcard upper bound = %v, %v", got, readable)
	}
}

func TestNodeEngineVersionComponentsAndOverflow(t *testing.T) {
	if _, ok := ParseVersion("v22.1.0.4"); ok {
		t.Error("ParseVersion accepted four components")
	}
	if _, ok := ParseVersion("18446744073709551616.0.0"); ok {
		t.Error("ParseVersion accepted a component larger than uint64")
	}
	v, _ := ParseVersion("v22.1.0")
	for _, tc := range []struct {
		spec string
		want bool
		read bool
	}{
		{">=22.1.0.4", false, false},
		{"22.x.x.x", false, false},
		{"22.x.x", true, true},
		{"22.x.4", true, true},
		{"22.x.bad", false, false},
		{"22.x.", false, false},
	} {
		got, readable := Satisfies(v, tc.spec)
		if got != tc.want || readable != tc.read {
			t.Errorf("%q => %v, %v; want %v, %v", tc.spec, got, readable, tc.want, tc.read)
		}
	}

	max := "18446744073709551615"
	cases := []struct {
		version, spec string
		want          bool
	}{
		{max + ".0.0", ">" + max, false},
		{"22.23.1", ">" + max, false},
		{max + ".0.0", ">=" + max, true},
		{max + ".0.0", max, true},
		{"1." + max + ".0", ">1." + max, false},
		{"2.0.0", ">1." + max, true},
		{"1." + max + ".9", "<=1." + max, true},
		{"2.0.0", "<=1." + max, false},
		{"1." + max + ".0", "~1." + max + ".0", true},
		{"2.0.0", "~1." + max + ".0", false},
		{"0." + max + ".0", "^0." + max, true},
		{"1.0.0", "^0." + max, false},
		{"1." + max + ".9", "1." + max + " - 1." + max, true},
		{"2.0.0", "1." + max + " - 1." + max, false},
		{max + "." + max + "." + max, "<=" + max, true},
	}
	for _, tc := range cases {
		version, ok := ParseVersion(tc.version)
		if !ok {
			t.Fatalf("parse %q", tc.version)
		}
		got, readable := Satisfies(version, tc.spec)
		if !readable || got != tc.want {
			t.Errorf("%s in %q = %v, %v; want %v, true", tc.version, tc.spec, got, readable, tc.want)
		}
	}
	bad, _ := ParseVersion("18446744073709551615.0.0")
	if got, readable := Satisfies(bad, ">18446744073709551616"); readable {
		t.Errorf("overflowing range read as %v", got)
	}
}

func TestRequirementsReadNearestFileOfEachKind(t *testing.T) {
	root := t.TempDir()
	inner := filepath.Join(root, "packages", "a")
	engineFile(t, filepath.Join(root, "package.json"), `{"engines":{"node":">= 24.16.0"}}`)
	engineFile(t, filepath.Join(inner, "package.json"), `{"name":"a"}`)
	engineFile(t, filepath.Join(root, ".nvmrc"), "# pinned\nv24.16.0\n")
	engineFile(t, filepath.Join(root, "mise.toml"), "[tools]\nnode = \"22\"\n")
	engineFile(t, filepath.Join(root, ".tool-versions"), "python 3.12\nnodejs 24.1.0 # from asdf\n")

	found := Requirements(inner)
	got := make([]string, 0, len(found))
	for _, r := range found {
		got = append(got, r.Source+"="+r.Spec)
	}
	want := []string{
		"engines.node=>= 24.16.0",
		".nvmrc=v24.16.0",
		"mise.toml=22",
		".tool-versions=24.1.0",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("requirements = %q; want %q", got, want)
	}
	if found[0].File != filepath.Join(root, "package.json") {
		t.Errorf("file = %q", found[0].File)
	}
	if ok, readable := found[0].MetBy("v24.16.0"); !readable || !ok {
		t.Errorf("engines.node met by v24.16.0 = %v, %v", ok, readable)
	}
	if ok, readable := found[0].MetBy("v22.23.5"); !readable || ok {
		t.Errorf("engines.node met by v22.23.5 = %v, %v", ok, readable)
	}
	if _, readable := found[0].MetBy("not a version"); readable {
		t.Error("unreadable runtime version reported readable")
	}
}

func TestRequirementsNearestPinsAndToolVersionsFallbacks(t *testing.T) {
	root := t.TempDir()
	inner := filepath.Join(root, "packages", "a")
	engineFile(t, filepath.Join(root, "package.json"), `{"engines":{"node":">=20"}}`)
	engineFile(t, filepath.Join(inner, "package.json"), `{"name":"a"}`)
	engineFile(t, filepath.Join(root, ".tool-versions"), "python 3.12\nnodejs 22.1.0 24.1.0 # two\n")

	outer := Requirements(inner)
	if len(outer) != 2 {
		t.Fatalf("outer requirements = %+v", outer)
	}
	tv := outer[1]
	if tv.File != filepath.Join(root, ".tool-versions") || tv.Source != ".tool-versions" || tv.Spec != "22.1.0 || 24.1.0" {
		t.Fatalf("outer tool-versions = %+v", tv)
	}
	if ok, readable := tv.MetBy("v24.1.0"); !readable || !ok {
		t.Errorf("v24.1.0 met fallback = %v, %v", ok, readable)
	}
	if ok, readable := tv.MetBy("v20.1.0"); !readable || ok {
		t.Errorf("v20.1.0 met fallback = %v, %v", ok, readable)
	}

	// A nearer package.json that does pin Node still wins over the outer pin.
	engineFile(t, filepath.Join(inner, "package.json"), `{"engines":{"node":"22"}}`)
	engineFile(t, filepath.Join(inner, ".tool-versions"), "nodejs 20.1.0 system\n")
	near := Requirements(inner)
	if len(near) != 2 {
		t.Fatalf("near requirements = %+v", near)
	}
	if near[0].File != filepath.Join(inner, "package.json") || near[0].Spec != "22" {
		t.Errorf("nearest engines.node = %+v", near[0])
	}
	if near[1].File != filepath.Join(inner, ".tool-versions") || near[1].Spec != "20.1.0 || system" {
		t.Errorf("nearest tool-versions = %+v", near[1])
	}
	if ok, readable := near[1].MetBy("v18.0.0"); !readable || !ok {
		t.Errorf("system fallback accepts any Node: %v, %v", ok, readable)
	}
}

func TestNodeEngineFilesReadMiseFormsAndBOM(t *testing.T) {
	root := t.TempDir()
	cases := []struct {
		name string
		text string
		want string
		ok   bool
	}{
		{"mise.toml", "[tools]\nnode = \"24\"\n", "24", true},
		{"mise.toml", "[tools]\nnode = [\"22\", \"20\"]\n", "22", true},
		{"mise.toml", "[tools]\nnode = { version = \"24.1\" }\n", "24.1", true},
		{"mise.toml", "[tools]\nnode = [{ version = \"18\" }]\n", "18", true},
		{"mise.toml", "[tools.node]\nversion = \"23\"\n", "23", true},
		{"mise.toml", "[tools]\npython = \"3\"\n", "", false},
		{"mise.toml", "\ufeff[tools]\nnode = \"24\"\n", "24", true},
		{"mise.toml", "[tools]\nnode = []\n", "", false},
	}
	for _, tc := range cases {
		got, ok := miseNode(tc.text)
		if got != tc.want || ok != tc.ok {
			t.Errorf("miseNode(%q) = %q, %v; want %q, %v", tc.text, got, ok, tc.want, tc.ok)
		}
	}
	if _, ok := enginesNode(`{"engines":{"node":null}}`); ok {
		t.Error("null engines.node was read as a requirement")
	}
	if _, ok := enginesNode(`{"engines":{"node":20}}`); ok {
		t.Error("numeric engines.node was read as a requirement")
	}

	engineFile(t, filepath.Join(root, ".nvmrc"), "\ufeffv18.0.0\n")
	engineFile(t, filepath.Join(root, ".tool-versions"), "\ufeffnodejs 20.1.0\n")
	engineFile(t, filepath.Join(root, "mise.toml"), "\ufeff[tools]\nnode = \"22.0.0\"\n")
	found := Requirements(root)
	got := make([]string, 0, len(found))
	for _, r := range found {
		got = append(got, r.Source+"="+r.Spec)
	}
	want := []string{".nvmrc=v18.0.0", "mise.toml=22.0.0", ".tool-versions=20.1.0"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("BOM requirements = %q; want %q", got, want)
	}
}

func TestToolVersionsFallbacksThroughMismatches(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, ".tool-versions")
	engineFile(t, file, "nodejs 22.1.0 24.1.0 # no system fallback\n")
	if got := Mismatches(root, "v22.1.0"); len(got) != 0 {
		t.Errorf("primary fallback: %v", got)
	}
	if got := Mismatches(root, "v24.1.0"); len(got) != 0 {
		t.Errorf("secondary fallback: %v", got)
	}
	if got := Mismatches(root, "v20.1.0"); len(got) != 1 || !strings.Contains(got[0], "`22.1.0 || 24.1.0`") {
		t.Errorf("unmatched fallback: %v", got)
	}

	engineFile(t, file, "nodejs 22.1.0 system\n")
	if got := Mismatches(root, "v20.1.0"); len(got) != 0 {
		t.Errorf("system fallback: %v", got)
	}

	for _, pins := range []string{"22.1.0 ref:main", "ref:main 22.1.0", "22.1.0 latest", "lts/* 22.1.0"} {
		engineFile(t, file, "nodejs "+pins+"\n")
		if got := Mismatches(root, "v22.1.0"); len(got) != 0 {
			t.Errorf("%s matching: %v", pins, got)
		}
		if got := Mismatches(root, "v20.1.0"); len(got) != 1 || !strings.Contains(got[0], "which this check cannot read") {
			t.Errorf("%s unmatched: %v", pins, got)
		}
	}
	for _, alias := range []string{"latest", "lts/*", "node"} {
		engineFile(t, file, "nodejs "+alias+"\n")
		if got := Mismatches(root, "v22.1.0"); len(got) != 0 {
			t.Errorf("%s alias: %v", alias, got)
		}
	}
	engineFile(t, file, "nodejs ref:main\n")
	if got := Mismatches(root, "v22.1.0"); len(got) != 1 || !strings.Contains(got[0], "which this check cannot read") {
		t.Errorf("unknown-only pins: %v", got)
	}
}

func TestEnginesNodeTabRangesAndMiseTablesThroughMismatches(t *testing.T) {
	root := t.TempDir()
	engineFile(t, filepath.Join(root, "package.json"), `{"engines":{"node":"20\t-\t24"}}`)
	if got := Mismatches(root, "v22.23.1"); len(got) != 0 {
		t.Errorf("tabbed range inside: %v", got)
	}
	if got := Mismatches(root, "v18.1.0"); len(got) != 1 || !strings.Contains(got[0], "`20\t-\t24`") {
		t.Errorf("tabbed range outside: %v", got)
	}
	if err := os.Remove(filepath.Join(root, "package.json")); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"[tools.node]\nversion = \"18\"\n", "[tools]\nnode = [{ version = \"18\" }]\n"} {
		engineFile(t, filepath.Join(root, "mise.toml"), text)
		if got := Mismatches(root, "v22.23.1"); len(got) != 1 || !strings.Contains(got[0], "asks for `18`") {
			t.Errorf("mise %q: %v", text, got)
		}
	}
}
