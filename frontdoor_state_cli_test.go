package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/frontdoor"
)

func TestFrontDoorCLIKeepsTheStateFileInStep(t *testing.T) {
	repo := recordedFrontDoorRepo(t)
	if err := runApp([]string{"front-door", repo, "--name", "prog"}); err != nil {
		t.Fatalf("app front-door: %v", err)
	}
	dir := filepath.Join(repo, "go-app")
	state, err := frontdoor.LoadState(repo)
	if err != nil {
		t.Fatalf("new through the CLI wrote no state: %v", err)
	}
	if state.Name != "prog" || state.Kind != frontdoor.AppCLI || state.Lifted || len(state.Commands) != 3 {
		t.Errorf("state after new = %+v", state)
	}
	if err := runApp([]string{"wire", dir, "--command=--version", "--call", "runVersion"}); err != nil {
		t.Fatalf("app wire: %v", err)
	}
	state, err = frontdoor.LoadState(repo)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Units) != 1 || state.Units[0].Name != "runVersion" || len(state.Units[0].Commands) != 1 || state.Units[0].Commands[0] != "--version" {
		t.Errorf("state after wire = %+v", state)
	}
	if state.Units[0].Path != "example.com/prog/go-app/portstore" {
		t.Errorf("default port module not recorded: %+v", state.Units[0])
	}
	for _, key := range []string{"--count a b", ""} {
		if err := runApp([]string{"wire", dir, "--command=" + key, "--call", "runCommand"}); err != nil {
			t.Fatalf("app wire %q: %v", key, err)
		}
	}
	if err := runApp([]string{"lift", dir}); err != nil {
		t.Fatalf("app lift: %v", err)
	}
	state, err = frontdoor.LoadState(repo)
	if err != nil {
		t.Fatal(err)
	}
	if !state.Lifted {
		t.Error("state after CLI lift is not lifted")
	}
	if len(state.Units) != 3 {
		t.Errorf("state after CLI wires = %+v", state.Units)
	}
	for _, name := range []string{"runVersion", "runCountab", "run"} {
		found := false
		for _, u := range state.Units {
			if u.Name == name && len(u.Commands) == 1 {
				found = true
			}
		}
		if !found {
			t.Errorf("CLI wire did not record unit %q in %+v", name, state.Units)
		}
	}
	if err := runApp([]string{"wire", dir, "--command=--version", "--call", "runVersion"}); err == nil {
		t.Error("CLI wire on a lifted door succeeded")
	}
	raw, err := os.ReadFile(filepath.Join(dir, frontdoor.StateFile))
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) == 0 || raw[len(raw)-1] != '\n' {
		t.Error("CLI state file lost its final newline")
	}
}
