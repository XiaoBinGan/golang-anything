package recording

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestLocalTimeReadsFindsReadsInImportsAndDeduplicatesLines(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "src/main.ts"),
		"import { parse } from './dep'\n"+
			"export function local(d: Date) {\n"+
			"  return d.getHours() + d.getHours()\n"+
			"}\n")
	writeTestFile(t, filepath.Join(root, "src/dep.ts"),
		"export function parse(s: string) {\n"+
			"  return Date.parse(s) + new Date(s).getTime()\n"+
			"}\n")
	writeTestFile(t, filepath.Join(root, "src/unused.ts"),
		"export const unused = (s: string) => new Date(s).getHours()\n")

	manifest := VerifyManifest{
		Root:               root,
		Unit:               "src/main.ts",
		InspectionManifest: InspectionManifest{Language: LangTS},
	}
	want := []string{"src/dep.ts:2", "src/main.ts:3"}
	if got := LocalTimeReads(manifest); !reflect.DeepEqual(got, want) {
		t.Fatalf("LocalTimeReads = %#v, want %#v", got, want)
	}
}

func TestLocalTimeReadsUsesManifestFilesAndIsTypeScriptOnly(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "extra/time.ts"),
		"export const read = (s: string) => new Date(s).getHours()\n")
	writeTestFile(t, filepath.Join(root, "lib.go"),
		"func read(s string) int { return newDate(s).getHours() }\n")

	typescript := VerifyManifest{
		Root:               root,
		Unit:               "missing.ts",
		Files:              []string{"extra/time.ts"},
		InspectionManifest: InspectionManifest{Language: LangTS},
	}
	if got, want := LocalTimeReads(typescript), []string{"extra/time.ts:1"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("LocalTimeReads with Files = %#v, want %#v", got, want)
	}

	goManifest := VerifyManifest{
		Root:               root,
		Unit:               "missing.go",
		Files:              []string{"lib.go"},
		InspectionManifest: InspectionManifest{Language: LangGo},
	}
	if got := LocalTimeReads(goManifest); got != nil {
		t.Fatalf("LocalTimeReads for Go = %#v, want nil", got)
	}
}

func TestOneZoneNoteNamesTheRecordedZone(t *testing.T) {
	root := t.TempDir()
	crate := t.TempDir()
	manifest := VerifyManifest{
		Root:               root,
		Unit:               "lib.ts",
		InspectionManifest: InspectionManifest{Language: LangTS},
	}
	writeTestFile(t, filepath.Join(root, "lib.ts"), "export function f() { return 1 }\n")
	if note, ok := OneZoneNote(crate, manifest); ok || note != "" {
		t.Fatalf("OneZoneNote without a date read = %q, %v; want no note", note, ok)
	}

	writeTestFile(t, filepath.Join(root, "lib.ts"),
		"export function f(x: number) {\n  return new Date(x).getHours()\n}\n")
	writeTestFile(t, filepath.Join(crate, RecordedFromFile),
		`{"time_zone":{"TZ":"America/St_Johns"}}`)
	reads := LocalTimeReads(manifest)
	if want := []string{"lib.ts:2"}; !reflect.DeepEqual(reads, want) {
		t.Fatalf("LocalTimeReads = %#v, want %#v", reads, want)
	}
	note, ok := OneZoneNote(crate, manifest)
	if !ok {
		t.Fatal("OneZoneNote reported no note for a unit that reads local time")
	}
	for _, want := range []string{
		"the unit reads local time (lib.ts:2) and every recorded case ran in one time zone (`TZ=America/St_Johns`)",
		"`America/St_Johns`",
		"`America/Santiago`",
	} {
		if !strings.Contains(note, want) {
			t.Errorf("OneZoneNote = %q, want it to contain %q", note, want)
		}
	}
	if strings.Contains(note, " and 1 more") {
		t.Errorf("OneZoneNote counts one read as more than one: %q", note)
	}
}

func TestOneZoneNoteCountsMoreReadsAndNamesAnUnrecordedZone(t *testing.T) {
	root := t.TempDir()
	crate := t.TempDir()
	writeTestFile(t, filepath.Join(root, "dep.ts"),
		"export const dep = (s: string) => new Date(s).getHours()\n")
	writeTestFile(t, filepath.Join(root, "lib.ts"),
		"export const local = (d: Date) => d.getHours()\n")
	manifest := VerifyManifest{
		Root:               root,
		Unit:               "lib.ts",
		Files:              []string{"dep.ts", "lib.ts"},
		InspectionManifest: InspectionManifest{Language: LangTS},
	}

	note, ok := OneZoneNote(crate, manifest)
	if !ok {
		t.Fatal("OneZoneNote reported no note for two date reads")
	}
	for _, want := range []string{
		"the unit reads local time (dep.ts:1 and 1 more)",
		"one time zone (a zone the recording does not name)",
	} {
		if !strings.Contains(note, want) {
			t.Errorf("OneZoneNote = %q, want it to contain %q", note, want)
		}
	}

	writeTestFile(t, filepath.Join(crate, RecordedFromFile), `{"time_zone":null}`)
	note, ok = OneZoneNote(crate, manifest)
	if !ok || !strings.Contains(note, "(a zone the recording does not name)") {
		t.Fatalf("OneZoneNote with a null time_zone = %q, %v", note, ok)
	}
}
