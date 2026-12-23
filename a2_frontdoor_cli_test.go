package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/frontdoor"
	"github.com/XiaoBinGan/golang-anything/internal/usage"
)

// recordedFrontDoorRepo makes a repository with an app recording, which is what front-door new
// builds from.
func recordedFrontDoorRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	cases := filepath.Join(dir, "golang-anything-cases")
	if err := os.MkdirAll(cases, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `[
  {"name":"--version","argv":["--version"],"exit":0,"stdout":"prog 1.0\n"},
  {"name":"count","argv":["--count","a b"],"exit":0,"stdout":"1\n"},
  {"name":"no arguments","argv":[],"exit":2,"stderr":"prog: nothing to do\n"}
]`
	if err := os.WriteFile(filepath.Join(cases, "cases.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cases, "meta.json"),
		[]byte(`{"command":"/usr/local/bin/prog","runs":2}`), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// runFrontDoorCaptured invokes runFrontDoor with stdout/stderr redirected, without going
// through main's os.Exit path.
func runFrontDoorCaptured(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	oldOut, oldErr := os.Stdout, os.Stderr
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		outR.Close()
		outW.Close()
		t.Fatal(err)
	}
	os.Stdout, os.Stderr = outW, errW
	runErr := runFrontDoor(args)
	_ = outW.Close()
	_ = errW.Close()
	os.Stdout, os.Stderr = oldOut, oldErr
	out, _ := io.ReadAll(outR)
	errOut, _ := io.ReadAll(errR)
	_ = outR.Close()
	_ = errR.Close()
	return string(out), string(errOut), runErr
}

func TestAppFrontDoorAliasesShowHelp(t *testing.T) {
	for _, tc := range []struct {
		args     []string
		wantUse  string
		wantText string
	}{
		{[]string{"front-door", "--help"}, "usage: golang-anything app front-door", "--original"},
		{[]string{"wire", "-h"}, "usage: golang-anything app wire", "--call"},
		{[]string{"lift", "--help"}, "usage: golang-anything app lift <dir>", "<dir>"},
		{[]string{"drift", "--help"}, "usage: golang-anything app drift", "--binary"},
	} {
		out, errOut, err := runAppCaptured(t, tc.args...)
		if err != nil {
			t.Errorf("app %s help = %v, want nil", strings.Join(tc.args, " "), err)
			continue
		}
		if !strings.Contains(out, tc.wantUse) {
			t.Errorf("app %s help stdout = %q, want %q", strings.Join(tc.args, " "), out, tc.wantUse)
		}
		if !strings.Contains(out, tc.wantText) {
			t.Errorf("app %s help stdout = %q, want %q", strings.Join(tc.args, " "), out, tc.wantText)
		}
		if strings.TrimSpace(errOut) != "" {
			t.Errorf("app %s help wrote stderr: %q", strings.Join(tc.args, " "), errOut)
		}
	}
}

func TestFrontDoorSubcommandsShowHelp(t *testing.T) {
	for _, tc := range []struct {
		args     []string
		wantUse  string
		wantText string
	}{
		{[]string{"new", "--help"}, "usage: golang-anything front-door new", "--name"},
		{[]string{"wire", "-h"}, "usage: golang-anything front-door wire", "--command"},
		{[]string{"lift", "--help"}, "usage: golang-anything front-door lift <dir>", "<dir>"},
		{[]string{"drift", "--help"}, "usage: golang-anything front-door drift", "--binary"},
		{[]string{"--help"}, "golang-anything front-door new", "front-door drift"},
	} {
		out, errOut, err := runFrontDoorCaptured(t, tc.args...)
		if err != nil {
			t.Errorf("front-door %s help = %v, want nil", strings.Join(tc.args, " "), err)
			continue
		}
		if !strings.Contains(out, tc.wantUse) {
			t.Errorf("front-door %s help stdout = %q, want %q", strings.Join(tc.args, " "), out, tc.wantUse)
		}
		if !strings.Contains(out, tc.wantText) {
			t.Errorf("front-door %s help stdout = %q, want %q", strings.Join(tc.args, " "), out, tc.wantText)
		}
		if strings.TrimSpace(errOut) != "" {
			t.Errorf("front-door %s help wrote stderr: %q", strings.Join(tc.args, " "), errOut)
		}
	}
}

func TestAppFrontDoorAliasesCreateWireLiftAndDrift(t *testing.T) {
	repo := recordedFrontDoorRepo(t)
	out, errOut, err := runAppCaptured(t, "front-door", repo, "--name", "prog")
	if err != nil {
		t.Fatalf("app front-door failed: %v stderr=%q", err, errOut)
	}
	dir := filepath.Join(repo, "go-app")
	if !strings.Contains(out, "Front door for `/usr/local/bin/prog`") {
		t.Errorf("app front-door stdout = %q", out)
	}
	if _, err := os.Stat(filepath.Join(dir, "main.go")); err != nil {
		t.Fatalf("app front-door did not write main.go: %v", err)
	}

	// Every recorded command has to be wired before lift: a partial lift is refused.
	if err := runApp([]string{"lift", dir}); err == nil || !strings.Contains(err.Error(), "0 of 3 commands are wired") {
		t.Errorf("app lift before wiring = %v, want 0 of 3 wired", err)
	}
	for i, key := range []string{"--version", "--count a b", ""} {
		out, errOut, err := runAppCaptured(t, "wire", dir, "--command="+key, "--call", "fn"+string(rune('a'+i)))
		if err != nil {
			t.Fatalf("app wire %q failed: %v stderr=%q", key, err, errOut)
		}
		if !strings.Contains(out, "Wired") {
			t.Errorf("app wire %q stdout = %q", key, out)
		}
	}
	out, errOut, err = runAppCaptured(t, "lift", dir)
	if err != nil {
		t.Fatalf("app lift failed: %v stderr=%q", err, errOut)
	}
	if !strings.Contains(out, "Lifted:") {
		t.Errorf("app lift stdout = %q", out)
	}
	main, err := os.ReadFile(filepath.Join(dir, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(main), "os/exec") {
		t.Errorf("app lift left the fallback import behind:\n%s", main)
	}

	// A binary newer than every source file is current; --binary picks the file to compare.
	binary := filepath.Join(dir, "built-door")
	if err := os.WriteFile(binary, []byte("built"), 0o755); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(binary, future, future); err != nil {
		t.Fatal(err)
	}
	out, errOut, err = runAppCaptured(t, "drift", dir, "--binary", binary)
	if err != nil {
		t.Fatalf("app drift failed: %v stderr=%q", err, errOut)
	}
	if !strings.Contains(out, "front door is current: binary is current") {
		t.Errorf("app drift stdout = %q", out)
	}
}

func TestTopLevelFrontDoorStillWorks(t *testing.T) {
	repo := recordedFrontDoorRepo(t)
	dir := filepath.Join(repo, "door2")
	out, errOut, err := runFrontDoorCaptured(t, "new", repo, "--name", "prog2", "--out", dir)
	if err != nil {
		t.Fatalf("front-door new failed: %v stderr=%q", err, errOut)
	}
	if !strings.Contains(out, "Front door for `/usr/local/bin/prog`") {
		t.Errorf("front-door new stdout = %q", out)
	}
	out, errOut, err = runFrontDoorCaptured(t, "wire", dir, "--command", "--version", "--call", "fnVersion")
	if err != nil {
		t.Fatalf("front-door wire failed: %v stderr=%q", err, errOut)
	}
	if !strings.Contains(out, `Wired "--version"`) {
		t.Errorf("front-door wire stdout = %q", out)
	}
	out, errOut, err = runFrontDoorCaptured(t, "drift", dir)
	if err != nil {
		t.Fatalf("front-door drift failed: %v stderr=%q", err, errOut)
	}
	if !strings.Contains(out, "front door is stale: binary is missing") {
		t.Errorf("front-door drift stdout = %q", out)
	}
	if err := runFrontDoor([]string{"lift", dir}); err == nil || !strings.Contains(err.Error(), "1 of 3 commands are wired") {
		t.Errorf("front-door lift with one of three wired = %v", err)
	}
}

func TestFrontDoorSubcommandsRejectInapplicableFlags(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func() error
		want []string
	}{
		{"app front-door rejects wire flag", func() error {
			return runApp([]string{"front-door", "--command", "--version", "repo"})
		}, []string{"app front-door does not accept --command", "belongs to front-door wire"}},
		{"app front-door rejects drift flag after positional", func() error {
			return runApp([]string{"front-door", "repo", "--binary", "door"})
		}, []string{"app front-door does not accept --binary"}},
		{"app front-door rejects unknown flag after positional", func() error {
			return runApp([]string{"front-door", "repo", "--json"})
		}, []string{"app front-door does not accept --json"}},
		{"app wire rejects new flag", func() error {
			return runApp([]string{"wire", "--original", "prog", "dir", "--command", "x", "--call", "y"})
		}, []string{"app wire does not accept --original", "belongs to front-door new"}},
		{"app lift rejects drift flag", func() error {
			return runApp([]string{"lift", "--binary", "door", "dir"})
		}, []string{"app lift does not accept --binary"}},
		{"app drift rejects wire flag", func() error {
			return runApp([]string{"drift", "--call", "f", "dir"})
		}, []string{"app drift does not accept --call"}},
		{"top-level new rejects drift flag", func() error {
			return runFrontDoor([]string{"new", "--binary", "door", "repo"})
		}, []string{"front-door new does not accept --binary"}},
		{"top-level wire rejects new flag", func() error {
			return runFrontDoor([]string{"wire", "--out", "dir", "door"})
		}, []string{"front-door wire does not accept --out"}},
		{"top-level lift rejects wire flag", func() error {
			return runFrontDoor([]string{"lift", "--command", "x", "door"})
		}, []string{"front-door lift does not accept --command"}},
		{"top-level drift rejects new flag", func() error {
			return runFrontDoor([]string{"drift", "--name", "x", "door"})
		}, []string{"front-door drift does not accept --name"}},
	} {
		err := tc.run()
		if err == nil {
			t.Errorf("%s: succeeded, want an explicit error", tc.name)
			continue
		}
		for _, want := range tc.want {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: error = %q, want %q", tc.name, err, want)
			}
		}
	}
}

func TestFrontDoorAliasesKeepHelpValueAndArgErrors(t *testing.T) {
	if err := runApp([]string{"front-door"}); err == nil ||
		!strings.Contains(err.Error(), "app front-door takes one repository root") {
		t.Errorf("app front-door without repo = %v", err)
	}
	if err := runApp([]string{"front-door", "repo", "extra"}); err == nil ||
		!strings.Contains(err.Error(), "app front-door takes one repository root") {
		t.Errorf("app front-door with two repos = %v", err)
	}
	if err := runApp([]string{"wire", "door"}); err == nil ||
		!strings.Contains(err.Error(), "app wire needs --command and --call") {
		t.Errorf("app wire without flags = %v", err)
	}
	if err := runApp([]string{"drive", "door"}); err == nil ||
		!strings.Contains(err.Error(), "not \"drive\"") {
		t.Errorf("app unknown subcommand = %v", err)
	}
	if err := runApp([]string{"lift"}); err == nil ||
		!strings.Contains(err.Error(), "app lift takes one front door folder") {
		t.Errorf("app lift without dir = %v", err)
	}
	if err := runApp([]string{"drift", "a", "b"}); err == nil ||
		!strings.Contains(err.Error(), "app drift takes one front door folder") {
		t.Errorf("app drift with two dirs = %v", err)
	}
	// A flag value that looks like help is a value, not a request for help.
	repo := recordedFrontDoorRepo(t)
	dir := filepath.Join(repo, "door")
	if _, _, err := runFrontDoorCaptured(t, "new", repo, "--out", dir); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runFrontDoorCaptured(t, "wire", dir, "--command", "--version", "--call", "fn"); err != nil {
		t.Errorf("wire with a flag-shaped --command value: %v", err)
	}
	if err := runFrontDoor([]string{}); err == nil ||
		!strings.Contains(err.Error(), "front-door takes `new`, `wire`, `lift` or `drift`") {
		t.Errorf("front-door without subcommand = %v", err)
	}
	if err := runFrontDoor([]string{"nope"}); err == nil ||
		!strings.Contains(err.Error(), "not \"nope\"") {
		t.Errorf("front-door unknown subcommand = %v", err)
	}
}

func TestUsageDescribesTheAppFrontDoorAliases(t *testing.T) {
	for _, want := range []string{
		"app front-door [--original CMD] [--name NAME] [--out DIR] <repo>",
		"app wire <dir> --command CMD --call FN [--port MODULE]",
		"app lift <dir>",
		"app drift <dir> [--binary FILE]",
		"front-door new <repo>",
		"front-door wire <repo> --command CMD --call FN",
		"front-door lift <repo>",
		"front-door drift <dir> [--binary FILE]",
	} {
		if !strings.Contains(usage.Text, want) {
			t.Errorf("usage missing %q", want)
		}
	}
}

// httpFrontDoorRepo scaffolds a front door and turns its state into the shape an
// HTTP recording produces, so the route flags can be exercised before the HTTP
// scaffold is ported.
func httpFrontDoorRepo(t *testing.T) string {
	t.Helper()
	repo := recordedFrontDoorRepo(t)
	dir := filepath.Join(repo, "go-app")
	if _, _, err := runFrontDoorCaptured(t, "new", repo, "--name", "prog"); err != nil {
		t.Fatalf("front-door new: %v", err)
	}
	state, err := frontdoor.LoadState(repo)
	if err != nil {
		t.Fatal(err)
	}
	state.Kind = frontdoor.AppHTTP
	state.Routes = []string{"GET /recorded"}
	state.Units = []frontdoor.WiredUnit{}
	if err := frontdoor.SaveState(repo, state); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestFrontDoorWireRouteRegistersHTTPRoutesAndKeepsCommandMode(t *testing.T) {
	dir := httpFrontDoorRepo(t)
	out, errOut, err := runFrontDoorCaptured(t, "wire", dir,
		"--route", "GET /users/{id}", "--route", "POST /save", "--call", "handleAPI")
	if err != nil {
		t.Fatalf("front-door wire --route failed: %v stderr=%q", err, errOut)
	}
	if !strings.Contains(out, "Wired 2 routes") || !strings.Contains(out, "handleAPI") {
		t.Errorf("front-door wire --route stdout = %q", out)
	}
	repo := filepath.Dir(dir)
	state, err := frontdoor.LoadState(repo)
	if err != nil {
		t.Fatal(err)
	}
	if state.Kind != frontdoor.AppHTTP || len(state.Units) != 1 {
		t.Fatalf("state after route wire = %+v", state)
	}
	unit := state.Units[0]
	if unit.Name != handlerName("GET /users/{id}") || unit.Path != "example.com/prog/go-app/portstore" {
		t.Fatalf("wired route unit = %+v", unit)
	}
	if got := strings.Join(unit.Routes, ", "); got != "GET /users/{id}, POST /save" {
		t.Fatalf("wired routes = %q", got)
	}
	if len(unit.Commands) != 0 {
		t.Fatalf("route wire filled commands: %v", unit.Commands)
	}

	// A second handler cannot take a route that overlaps the first.
	before, err := os.ReadFile(filepath.Join(dir, frontdoor.StateFile))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := runFrontDoorCaptured(t, "wire", dir, "--route", "GET /users/{name}", "--call", "other"); err == nil || !strings.Contains(err.Error(), "axum refuses") {
		t.Fatalf("conflicting route wire = %v, want parameter conflict", err)
	}
	after, err := os.ReadFile(filepath.Join(dir, frontdoor.StateFile))
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("a refused route wire changed the state")
	}

	cliRepo := recordedFrontDoorRepo(t)
	cliDir := filepath.Join(cliRepo, "go-app")
	if _, _, err := runFrontDoorCaptured(t, "new", cliRepo, "--name", "cli"); err != nil {
		t.Fatalf("front-door new for CLI state: %v", err)
	}
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"both flags", []string{"wire", dir, "--command", "--version", "--route", "GET /x", "--call", "fn"}, "not both"},
		{"route needs call", []string{"wire", dir, "--route", "GET /x"}, "needs --route and --call"},
		{"route on cli state", []string{"wire", cliDir, "--route", "GET /x", "--call", "fn"}, "http front doors"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := runFrontDoorCaptured(t, tc.args...)
			if err == nil {
				t.Fatalf("%s succeeded, want an error", tc.name)
			}
			if tc.want != "" && !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("%s error = %v, want %q", tc.name, err, tc.want)
			}
		})
	}

	out, _, err = runFrontDoorCaptured(t, "wire", "--help")
	if err != nil {
		t.Fatalf("wire --help: %v", err)
	}
	if !strings.Contains(out, "--route") || !strings.Contains(out, "--call") || !strings.Contains(out, "--command") {
		t.Errorf("wire --help missing flags: %q", out)
	}
}

// libraryFrontDoorRepo writes a library front door state with two public API
// units, the shape upstream's library scaffold saves.
func libraryFrontDoorRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	state := frontdoor.State{
		Schema:   frontdoor.StateSchema,
		Name:     "lib",
		Commands: []string{},
		Units:    []frontdoor.WiredUnit{},
		Kind:     frontdoor.AppLibrary,
		API: []json.RawMessage{
			json.RawMessage(`{"unit":"src/textkit/","module":"textkit","exports":["split","join"],"future":{"kept":true}}`),
			json.RawMessage(`{"unit":"src/net","module":"net","exports":["get"]}`),
		},
	}
	dir := filepath.Join(repo, frontdoor.Dir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := frontdoor.SaveState(repo, state); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestFrontDoorWireLibraryUnitAndRewire(t *testing.T) {
	dir := libraryFrontDoorRepo(t)
	out, errOut, err := runFrontDoorCaptured(t, "wire", dir,
		"--unit", "src/textkit", "--crate", "textkit-go", "--port", "../textkit-go",
		"--shadow", "../textkit-shadow", "--keep", "render", "--keep", "parse")
	if err != nil {
		t.Fatalf("front-door wire --unit failed: %v stderr=%q", err, errOut)
	}
	for _, want := range []string{
		`Wired library unit "src/textkit/" as "textkit"`,
		"GOLANG_ANYTHING_UNIT_TEXTKIT_GO=original",
		"Shadow: ../textkit-shadow",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("front-door wire --unit stdout = %q, want %q", out, want)
		}
	}

	state, err := frontdoor.LoadState(filepath.Dir(dir))
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Units) != 1 {
		t.Fatalf("wired library units = %+v", state.Units)
	}
	unit := state.Units[0]
	if unit.Name != "textkit" || unit.Crate != "textkit-go" || unit.Path != "../textkit-go" {
		t.Fatalf("wired library unit = %+v", unit)
	}
	if unit.Unit == nil || *unit.Unit != "src/textkit/" {
		t.Fatalf("wired library unit id = %v, want stored API spelling", unit.Unit)
	}
	if unit.Switch != frontdoor.KillSwitch("textkit-go") {
		t.Fatalf("wired library switch = %q", unit.Switch)
	}
	if unit.Shadow == nil || *unit.Shadow != "../textkit-shadow" || strings.Join(unit.Kept, ",") != "render,parse" {
		t.Fatalf("wired library optional fields = shadow %v kept %v", unit.Shadow, unit.Kept)
	}
	if len(unit.Commands) != 0 || len(unit.Routes) != 0 {
		t.Fatalf("library wire filled commands/routes: %+v", unit)
	}
	if len(state.API) != 2 {
		t.Fatalf("library wire changed the public API: %q", state.API)
	}

	// The app alias shares the same implementation. A trailing slash selects the same
	// stored API unit, and omitted crate, path and kept values survive the rewire.
	out, errOut, err = runAppCaptured(t, "wire", dir, "--unit", "src/textkit/",
		"--shadow", "../new-shadow", "--port", "../new-port")
	if err != nil {
		t.Fatalf("app wire --unit rewire failed: %v stderr=%q", err, errOut)
	}
	if !strings.Contains(out, `Wired library unit "src/textkit/"`) || !strings.Contains(out, "Shadow: ../new-shadow") {
		t.Errorf("app wire --unit stdout = %q", out)
	}
	state, err = frontdoor.LoadState(filepath.Dir(dir))
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Units) != 1 {
		t.Fatalf("rewire duplicated the library unit: %+v", state.Units)
	}
	unit = state.Units[0]
	if unit.Name != "textkit" || unit.Crate != "textkit-go" || unit.Path != "../new-port" {
		t.Fatalf("rewired library unit = %+v", unit)
	}
	if unit.Shadow == nil || *unit.Shadow != "../new-shadow" || strings.Join(unit.Kept, ",") != "render,parse" {
		t.Fatalf("rewire lost optional fields: shadow %v kept %v", unit.Shadow, unit.Kept)
	}
}

func TestFrontDoorWireLibraryRefusesInvalidModeAndLeavesStateUntouched(t *testing.T) {
	dir := libraryFrontDoorRepo(t)
	cliRepo := t.TempDir()
	cliDir := filepath.Join(cliRepo, frontdoor.Dir)
	if err := os.MkdirAll(cliDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := frontdoor.SaveState(cliRepo, frontdoor.State{
		Schema: frontdoor.StateSchema, Name: "cli", Commands: []string{},
		Units: []frontdoor.WiredUnit{}, Kind: frontdoor.AppCLI,
	}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		dir  string
		args []string
		want string
	}{
		{"unit with command", dir, []string{"wire", dir, "--unit", "src/textkit", "--command", "--version", "--crate", "c", "--port", "p"}, "takes --unit or --command/--route, not both"},
		{"unit with route", dir, []string{"wire", dir, "--unit", "src/textkit", "--route", "GET /x", "--crate", "c", "--port", "p"}, "takes --unit or --command/--route, not both"},
		{"unit with call", dir, []string{"wire", dir, "--unit", "src/textkit", "--crate", "c", "--port", "p", "--call", "fn"}, "--unit takes no --call"},
		{"library flag in command mode", dir, []string{"wire", dir, "--command", "--version", "--call", "fn", "--crate", "c"}, "--crate applies only to --unit library wiring"},
		{"new wiring without crate", dir, []string{"wire", dir, "--unit", "src/textkit", "--port", "p"}, "name the unit crate"},
		{"new wiring without port", dir, []string{"wire", dir, "--unit", "src/textkit", "--crate", "c"}, "name the port path"},
		{"unknown API unit", dir, []string{"wire", dir, "--unit", "src/missing", "--crate", "c", "--port", "p"}, "not part of the public API"},
		{"non-library state", cliDir, []string{"wire", cliDir, "--unit", "src/textkit", "--crate", "c", "--port", "p"}, "library wire only wires library front doors"},
		{"missing folder", dir, []string{"wire", "--unit", "src/textkit"}, "needs --unit and one front door folder"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			statePath := filepath.Join(tc.dir, frontdoor.StateFile)
			if tc.name == "missing folder" {
				statePath = filepath.Join(dir, frontdoor.StateFile)
			}
			before, err := os.ReadFile(statePath)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := runFrontDoorCaptured(t, tc.args...); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("%s error = %v, want it to contain %q", tc.name, err, tc.want)
			}
			after, err := os.ReadFile(statePath)
			if err != nil {
				t.Fatal(err)
			}
			if string(before) != string(after) {
				t.Fatalf("%s modified the state:\nbefore:\n%s\nafter:\n%s", tc.name, before, after)
			}
		})
	}
}

func TestFrontDoorWireHelpDocumentsLibraryUnitFlags(t *testing.T) {
	out, errOut, err := runFrontDoorCaptured(t, "wire", "--help")
	if err != nil {
		t.Fatalf("front-door wire --help: %v stderr=%q", err, errOut)
	}
	for _, flag := range []string{"--unit", "--crate", "--port", "--shadow", "--keep", "--command", "--route", "--call"} {
		if !strings.Contains(out, flag) {
			t.Errorf("wire --help = %q, want flag %s", out, flag)
		}
	}
	if !strings.Contains(usage.Text, "front-door wire <repo> --unit UNIT") {
		t.Errorf("usage missing library wire synopsis")
	}
}

func TestFrontDoorNewReportsRecordedHTTPServer(t *testing.T) {
	repo := t.TempDir()
	cases := filepath.Join(repo, "golang-anything-cases")
	if err := os.MkdirAll(cases, 0o755); err != nil {
		t.Fatal(err)
	}
	config := `{"schema":"golang-anything/app-cases@1","name":"server","run":["/bin/true"],"timeout_secs":30,"http":{"ready_request":"GET /health"}}`
	if err := os.WriteFile(filepath.Join(cases, "golang-anything.json"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	out, errOut, err := runFrontDoorCaptured(t, "new", repo)
	if err != nil {
		t.Fatalf("front-door new for HTTP: %v stderr=%q", err, errOut)
	}
	if !strings.Contains(out, "HTTP front door") || !strings.Contains(out, "--route") {
		t.Fatalf("HTTP new output = %q", out)
	}
	state, err := frontdoor.LoadState(repo)
	if err != nil {
		t.Fatal(err)
	}
	if state.Kind != frontdoor.AppHTTP || len(state.Commands) != 0 {
		t.Fatalf("HTTP state after CLI new = %+v", state)
	}
	if _, err := os.Stat(filepath.Join(repo, "go-app", "original.go")); err != nil {
		t.Fatalf("CLI new did not write the HTTP runtime: %v", err)
	}
}
