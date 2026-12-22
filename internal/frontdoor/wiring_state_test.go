package frontdoor

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestScaffoldWritesFrontDoorState(t *testing.T) {
	dir := repo(t)
	res, err := Scaffold(Options{Repo: dir, Name: "prog"})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(res.Dir, StateFile)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("new front door has no state file: %v", err)
	}
	if !bytes.HasSuffix(raw, []byte("\n")) {
		t.Error("state file has no final newline")
	}
	if strings.Contains(string(raw), `"kind"`) {
		t.Errorf("a cli kind must be omitted, as upstream's default does:\n%s", raw)
	}
	state, err := loadStateDir(res.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if state.Schema != StateSchema || state.Name != "prog" {
		t.Errorf("state identity = %+v", state)
	}
	if state.Kind != AppCLI {
		t.Errorf("new front door kind = %q, want cli", state.Kind)
	}
	if state.Lifted {
		t.Error("a new front door must not be lifted")
	}
	want := []string{"", "--count a b", "--version"}
	if !reflect.DeepEqual(state.Commands, want) {
		t.Errorf("state commands = %q, want %q", state.Commands, want)
	}
	if state.Units == nil || len(state.Units) != 0 {
		t.Errorf("new front door units = %#v, want an empty list", state.Units)
	}
	if got, err := LoadState(dir); err != nil || got.Name != "prog" {
		t.Errorf("the state in go-app is not the one LoadState reads: %+v, %v", got, err)
	}
	found := false
	for _, name := range res.Files {
		if name == StateFile {
			found = true
		}
	}
	if !found {
		t.Errorf("outcome files %v do not list %s", res.Files, StateFile)
	}
}

func TestScaffoldStateFollowsACustomOutDirectory(t *testing.T) {
	dir := repo(t)
	out := filepath.Join(dir, "door")
	res, err := Scaffold(Options{Repo: dir, Name: "prog", Out: out})
	if err != nil {
		t.Fatal(err)
	}
	state, present, err := loadOptionalState(out)
	if err != nil {
		t.Fatal(err)
	}
	if !present || state.Name != "prog" {
		t.Errorf("custom out state = %+v, present=%v", state, present)
	}
	if _, err := os.Stat(filepath.Join(dir, AppDir, StateFile)); !os.IsNotExist(err) {
		t.Errorf("custom out must not write a second state into go-app: %v", err)
	}
	if res.Dir != out {
		t.Errorf("front door dir = %q, want %q", res.Dir, out)
	}
}

func TestWireUpdatesFrontDoorState(t *testing.T) {
	dir := repo(t)
	res, err := Scaffold(Options{Repo: dir, Name: "prog"})
	if err != nil {
		t.Fatal(err)
	}
	const portModule = "example.com/prog/go-app/portstore"
	if _, err := Wire(res.Dir, "--version", "runVersion", "example.com/prog/version", portModule, "echo"); err != nil {
		t.Fatal(err)
	}
	state, err := loadStateDir(res.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Units) != 1 {
		t.Fatalf("units after one wire = %+v", state.Units)
	}
	got := state.Units[0]
	want := WiredUnit{
		Name:     "runVersion",
		Crate:    "example.com/prog/version",
		Path:     portModule,
		Commands: []string{"--version"},
		Switch:   KillSwitch("example.com/prog/version"),
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("wired unit:\n got %+v\nwant %+v", got, want)
	}
	// The same handler answers a second command: one unit, both commands.
	if _, err := Wire(res.Dir, "--count a b", "runVersion", "example.com/prog/version", portModule, "echo"); err != nil {
		t.Fatal(err)
	}
	// A different handler is a second unit, and the first entry keeps its place.
	if _, err := Wire(res.Dir, "", "run", "example.com/prog/root", portModule, "echo"); err != nil {
		t.Fatal(err)
	}
	state, err = loadStateDir(res.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Units) != 2 {
		t.Fatalf("units after three wires = %+v", state.Units)
	}
	if want := []string{"--version", "--count a b"}; !reflect.DeepEqual(state.Units[0].Commands, want) {
		t.Errorf("merged commands = %q, want %q", state.Units[0].Commands, want)
	}
	if state.Units[1].Name != "run" || !reflect.DeepEqual(state.Units[1].Commands, []string{""}) {
		t.Errorf("second unit = %+v", state.Units[1])
	}
	if state.Lifted {
		t.Error("wiring must leave lifted false")
	}
}

func TestWireAndLiftKeepLegacyDoorWithoutStateWorking(t *testing.T) {
	dir := repo(t)
	res, err := Scaffold(Options{Repo: dir, Name: "prog"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(res.Dir, StateFile)); err != nil {
		t.Fatal(err)
	}
	if _, err := Wire(res.Dir, "--version", "runVersion", "", "example.com/prog/go-app/portstore", "echo"); err != nil {
		t.Fatalf("legacy door wire: %v", err)
	}
	if _, err := os.Stat(filepath.Join(res.Dir, StateFile)); !os.IsNotExist(err) {
		t.Errorf("wire created state for a legacy door: %v", err)
	}
	for _, c := range res.Commands {
		if c.Key == "--version" {
			continue
		}
		if _, err := Wire(res.Dir, c.Key, "runCommand", "", "example.com/prog/go-app/portstore", "echo"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Lift(res.Dir); err != nil {
		t.Fatalf("legacy door lift: %v", err)
	}
	if _, err := Lift(res.Dir); err != nil {
		t.Fatalf("second legacy lift: %v", err)
	}
	if _, err := os.Stat(filepath.Join(res.Dir, StateFile)); !os.IsNotExist(err) {
		t.Errorf("lift created state for a legacy door: %v", err)
	}
	main, err := os.ReadFile(filepath.Join(res.Dir, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(main), "lifted: every recorded command runs in Go") {
		t.Error("legacy door was not lifted")
	}
}

func TestLiftRecordsItselfAndBlocksFurtherWiring(t *testing.T) {
	dir := repo(t)
	res, err := Scaffold(Options{Repo: dir, Name: "prog"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range res.Commands {
		if _, err := Wire(res.Dir, c.Key, "runCommand", "", "example.com/prog/go-app/portstore", "echo"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Lift(res.Dir); err != nil {
		t.Fatal(err)
	}
	state, err := loadStateDir(res.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if !state.Lifted {
		t.Error("lift must set lifted in the state file")
	}
	if len(state.Units) != 1 || len(state.Units[0].Commands) != len(res.Commands) {
		t.Errorf("lift changed the wired units: %+v", state.Units)
	}
	// A second lift is still a successful no-op, and leaves the record lifted.
	if _, err := Lift(res.Dir); err != nil {
		t.Errorf("second lift: %v", err)
	}
	state, err = loadStateDir(res.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if !state.Lifted {
		t.Error("second lift cleared lifted")
	}
	commandsPath := filepath.Join(res.Dir, "commands.go")
	before, err := os.ReadFile(commandsPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Wire(res.Dir, "--version", "runVersion", "", "example.com/prog/go-app/portstore", "echo"); err == nil {
		t.Fatal("wiring a lifted door must be refused")
	} else if !strings.Contains(err.Error(), "lifted") {
		t.Errorf("wiring a lifted door error = %q", err)
	}
	after, err := os.ReadFile(commandsPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Error("a refused wire modified commands.go")
	}
}

func TestRefusedLiftLeavesStateUnlifted(t *testing.T) {
	dir := repo(t)
	res, err := Scaffold(Options{Repo: dir, Name: "prog"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Wire(res.Dir, "--version", "runVersion", "", "example.com/prog/go-app/portstore", "echo"); err != nil {
		t.Fatal(err)
	}
	if _, err := Lift(res.Dir); err == nil {
		t.Fatal("a partial lift must refuse")
	}
	state, err := loadStateDir(res.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if state.Lifted {
		t.Error("a refused lift set lifted")
	}
	main, err := os.ReadFile(filepath.Join(res.Dir, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(main), "lifted: every recorded command runs in Go") {
		t.Error("a refused lift changed main.go")
	}
}

func TestMalformedStateStopsWireAndLiftBeforeTheyWrite(t *testing.T) {
	dir := repo(t)
	res, err := Scaffold(Options{Repo: dir, Name: "prog"})
	if err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(res.Dir, StateFile)
	if err := os.WriteFile(statePath, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	commandsPath := filepath.Join(res.Dir, "commands.go")
	beforeCommands, err := os.ReadFile(commandsPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Wire(res.Dir, "--version", "runVersion", "", "example.com/prog/go-app/portstore", "echo"); err == nil {
		t.Fatal("wire with malformed state must fail")
	} else if !strings.Contains(err.Error(), "parsing "+statePath) {
		t.Errorf("wire error = %q", err)
	}
	afterCommands, err := os.ReadFile(commandsPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(beforeCommands, afterCommands) {
		t.Error("wire with malformed state modified commands.go")
	}
	// Wire every command by hand so lift gets past its wiring check and reaches the state.
	text := strings.ReplaceAll(string(afterCommands), `handler: ""`, `handler: "runCommand"`)
	if err := os.WriteFile(commandsPath, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	mainPath := filepath.Join(res.Dir, "main.go")
	beforeMain, err := os.ReadFile(mainPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Lift(res.Dir); err == nil {
		t.Fatal("lift with malformed state must fail")
	} else if !strings.Contains(err.Error(), "parsing "+statePath) {
		t.Errorf("lift error = %q", err)
	}
	afterMain, err := os.ReadFile(mainPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(beforeMain, afterMain) {
		t.Error("lift with malformed state modified main.go")
	}
	raw, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "{not json" {
		t.Error("malformed state was replaced")
	}
}

func TestWireRefusesANonCLIState(t *testing.T) {
	dir := repo(t)
	res, err := Scaffold(Options{Repo: dir, Name: "prog"})
	if err != nil {
		t.Fatal(err)
	}
	state, err := loadStateDir(res.Dir)
	if err != nil {
		t.Fatal(err)
	}
	state.Kind = AppHTTP
	if err := saveStateDir(res.Dir, state); err != nil {
		t.Fatal(err)
	}
	if _, err := Wire(res.Dir, "--version", "runVersion", "", "example.com/prog/go-app/portstore", "echo"); err == nil {
		t.Fatal("wire on an http state must be refused")
	} else if !strings.Contains(err.Error(), "http") {
		t.Errorf("non-cli wire error = %q", err)
	}
	if _, err := Lift(res.Dir); err == nil {
		t.Fatal("lift before wiring must still refuse")
	}
	got, err := loadStateDir(res.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != AppHTTP {
		t.Errorf("refused wire changed kind to %q", got.Kind)
	}
}
