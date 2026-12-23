package recording

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/pin"
)

func TestZoneOfUsesTZPinMachineLinkAndCopiedFile(t *testing.T) {
	dir := t.TempDir()
	none := filepath.Join(dir, "none")
	kolkata := "Asia/Kolkata"
	if got, want := zoneOf(false, &kolkata, none), map[string]any{"TZ": "Asia/Kolkata"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("zone with TZ = %#v, want %#v", got, want)
	}
	if got, want := zoneOf(true, &kolkata, none), map[string]any{"TZ": "UTC", "pinned": true}; !reflect.DeepEqual(got, want) {
		t.Fatalf("pinned zone = %#v, want %#v", got, want)
	}
	if runtime.GOOS == "windows" {
		if got, want := zoneOf(false, nil, none), map[string]any{"TZ": nil}; !reflect.DeepEqual(got, want) {
			t.Fatalf("Windows zone = %#v, want %#v", got, want)
		}
		return
	}

	link := filepath.Join(dir, "link")
	if err := os.Symlink("/usr/share/zoneinfo/Europe/Berlin", link); err != nil {
		t.Fatalf("symlink localtime: %v", err)
	}
	if got, want := zoneOf(false, nil, link), map[string]any{"TZ": nil, "localtime": "Europe/Berlin"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("machine zone = %#v, want %#v", got, want)
	}
	empty := ""
	if got, want := zoneOf(false, &empty, link), map[string]any{"TZ": ""}; !reflect.DeepEqual(got, want) {
		t.Fatalf("empty TZ read the machine zone: %#v, want %#v", got, want)
	}
	copied := filepath.Join(dir, "copy")
	if err := os.WriteFile(copied, []byte("TZif2 copied"), 0o644); err != nil {
		t.Fatalf("write copied zone file: %v", err)
	}
	wantCopy := map[string]any{"TZ": nil, "localtime": "sha256:" + sha256Digest([]byte("TZif2 copied"))}
	if got := zoneOf(false, nil, copied); !reflect.DeepEqual(got, wantCopy) {
		t.Fatalf("copied zone file = %#v, want %#v", got, wantCopy)
	}
	if got, want := zoneOf(false, nil, none), map[string]any{"TZ": nil, "localtime": nil}; !reflect.DeepEqual(got, want) {
		t.Fatalf("missing localtime = %#v, want %#v", got, want)
	}
}

func TestTimeZonePinnedBeatsTheEnvironment(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TZ", "Asia/Kolkata")
	if err := pin.Save(dir, pin.Pin{NowMS: 1, Seed: 1}); err != nil {
		t.Fatalf("pin.Save: %v", err)
	}
	want := map[string]any{"TZ": "UTC", "pinned": true}
	if got := TimeZone(dir); !reflect.DeepEqual(got, want) {
		t.Fatalf("pinned TimeZone = %#v, want %#v", got, want)
	}
}

func TestZoneNoteRecognisesEquivalentUTCAndNamesDifferences(t *testing.T) {
	dir := "/repo/rust/a-rs"
	utc := map[string]any{"time_zone": map[string]any{"TZ": "UTC"}}
	if note, ok := zoneNote(utc, map[string]any{"TZ": "UTC"}, dir); ok || note != "" {
		t.Fatalf("same zone produced a note: %q", note)
	}
	pinned := map[string]any{"time_zone": map[string]any{"TZ": "UTC", "pinned": true}}
	if note, ok := zoneNote(pinned, map[string]any{"TZ": "UTC"}, dir); ok || note != "" {
		t.Fatalf("pinned UTC produced a note: %q", note)
	}
	note, ok := zoneNote(utc, map[string]any{"TZ": "Asia/Kolkata"}, dir)
	if !ok || !strings.Contains(note, "made in `TZ=UTC` and this run is in `TZ=Asia/Kolkata`") ||
		!strings.Contains(note, "run with `TZ` set to `UTC`") ||
		!strings.Contains(note, "`rust-anything record /repo/rust/a-rs`") {
		t.Fatalf("UTC to Kolkata note = %q, %v", note, ok)
	}

	berlin := map[string]any{"time_zone": map[string]any{"TZ": nil, "localtime": "Europe/Berlin"}}
	machine := func(zone string) map[string]any { return map[string]any{"TZ": nil, "localtime": zone} }
	if note, ok := zoneNote(berlin, machine("Europe/Berlin"), dir); ok || note != "" {
		t.Fatalf("same machine zone produced a note: %q", note)
	}
	note, ok = zoneNote(berlin, machine("Etc/UTC"), dir)
	if !ok || !strings.Contains(note, "made in `Europe/Berlin` (/etc/localtime), `TZ` unset and this run is in `Etc/UTC` (/etc/localtime), `TZ` unset") ||
		!strings.Contains(note, "`TZ` set to `Europe/Berlin`") {
		t.Fatalf("Berlin to Etc/UTC note = %q, %v", note, ok)
	}
	if note, ok := zoneNote(utc, machine("Etc/UTC"), dir); ok || note != "" {
		t.Fatalf("UTC and Etc/UTC were treated as different zones: %q", note)
	}
	colon := map[string]any{"time_zone": map[string]any{"TZ": ":Etc/UTC"}}
	if note, ok := zoneNote(colon, machine("UTC"), dir); ok || note != "" {
		t.Fatalf("colon-prefixed UTC was treated as a different zone: %q", note)
	}
	for _, other := range []string{"GMT", "Zulu"} {
		if note, ok := zoneNote(utc, map[string]any{"TZ": other}, dir); !ok {
			t.Fatalf("%s was treated as the same zone: %q", other, note)
		}
	}

	noFile := map[string]any{"TZ": nil, "localtime": nil}
	if note, ok := zoneNote(utc, noFile, dir); ok || note != "" {
		t.Fatalf("UTC and a machine with no zone file were treated as different: %q", note)
	}
	empty := map[string]any{"time_zone": map[string]any{"TZ": ""}}
	note, ok = zoneNote(empty, machine("Etc/UTC"), dir)
	if !ok || !strings.Contains(note, "made in `TZ` set but empty and this run is in") ||
		!strings.Contains(note, "run with `TZ` set but empty to compare like with like") {
		t.Fatalf("empty TZ note = %q, %v", note, ok)
	}
	copied := map[string]any{"time_zone": map[string]any{"TZ": nil, "localtime": "sha256:0123456789abcdef"}}
	note, ok = zoneNote(copied, map[string]any{"TZ": "UTC"}, dir)
	if !ok || !strings.Contains(note, "a copied zone file (sha256 0123456789ab...)") || strings.Contains(note, "`TZ` set to") {
		t.Fatalf("copied zone note = %q, %v", note, ok)
	}
	note, ok = zoneNote(map[string]any{}, map[string]any{"TZ": "UTC"}, dir)
	if !ok || !strings.Contains(note, "does not say which time zone it was made in") ||
		!strings.Contains(note, "this run is in `TZ=UTC`") {
		t.Fatalf("older recording note = %q, %v", note, ok)
	}
	device := map[string]any{"time_zone": nil}
	if note, ok := zoneNote(device, map[string]any{"TZ": "UTC"}, dir); !ok ||
		!strings.Contains(note, "does not say which time zone the original ran in") {
		t.Fatalf("device recording note = %q, %v", note, ok)
	}
}

func TestVerifyNotesTimeZoneWithoutFailingTheRecording(t *testing.T) {
	_, crate, manifest, saved := newVerifyFixture(t, verifyCases)
	here := Verify(crate, manifest, VerifyOptions{})
	if !here.OK() || len(here.Notes) != 0 {
		t.Fatalf("fresh recording in the same zone = %#v", here)
	}
	savedZone := saved["time_zone"]

	saved["time_zone"] = map[string]any{"TZ": "Not/A_Zone"}
	writeSaved(t, crate, saved)
	elsewhere := Verify(crate, manifest, VerifyOptions{})
	if !elsewhere.OK() || !notesContain(elsewhere.Notes, "made in `TZ=Not/A_Zone` and this run is in") {
		t.Fatalf("elsewhere verdict = %#v, want an unfailed zone note", elsewhere)
	}

	delete(saved, "time_zone")
	writeSaved(t, crate, saved)
	older := Verify(crate, manifest, VerifyOptions{})
	if !older.OK() || !notesContain(older.Notes, "does not say which time zone it was made in") {
		t.Fatalf("older verdict = %#v, want an unfailed missing-zone note", older)
	}
	now := TimeZone(crate)
	if !reflect.DeepEqual(savedZone, now) {
		t.Fatalf("record saved zone %#v, current zone %#v", savedZone, now)
	}
}
