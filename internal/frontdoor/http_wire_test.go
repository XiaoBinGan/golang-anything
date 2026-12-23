package frontdoor

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestWireRoutesRegistersHTTPRoutesInState(t *testing.T) {
	dir := saveHTTPState(t, State{
		Kind:   AppHTTP,
		Routes: []string{"GET /recorded"},
	})
	path, requested, err := WireRoutes(dir,
		[]string{"get /users/{id}", "POST /save"},
		"apiHandler", "example.com/api", "example.com/api/portstore", "Answer")
	if err != nil {
		t.Fatalf("WireRoutes: %v", err)
	}
	if path != filepath.Join(dir, StateFile) {
		t.Fatalf("state path = %q, want %q", path, filepath.Join(dir, StateFile))
	}
	if got := []string{requested[0].Key(), requested[1].Key()}; !reflect.DeepEqual(got, []string{"GET /users/{id}", "POST /save"}) {
		t.Fatalf("normalized routes = %v", got)
	}
	state, err := loadStateDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Units) != 1 {
		t.Fatalf("units = %+v, want one", state.Units)
	}
	unit := state.Units[0]
	if unit.Name != "apiHandler" || unit.Crate != "example.com/api" || unit.Path != "example.com/api/portstore" ||
		unit.Switch != KillSwitch("example.com/api") {
		t.Fatalf("wired unit = %+v", unit)
	}
	if !reflect.DeepEqual(unit.Routes, []string{"GET /users/{id}", "POST /save"}) {
		t.Fatalf("wired routes = %v", unit.Routes)
	}
	if unit.Commands == nil || len(unit.Commands) != 0 {
		t.Fatalf("HTTP unit commands = %#v, want an empty list", unit.Commands)
	}
	if !reflect.DeepEqual(state.Routes, []string{"GET /recorded"}) {
		t.Fatalf("recorded routes changed: %v", state.Routes)
	}
	for _, name := range []string{"commands.go", "hooks_wired.go", "routes_wired.go", "original.go"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Errorf("route wiring created CLI file %s: %v", name, err)
		}
	}

	// The same handler can answer another method on the same path.
	if _, _, err := WireRoutes(dir, []string{"DELETE /users/{id}"}, "apiHandler", "example.com/api", "", ""); err != nil {
		t.Fatalf("second WireRoutes: %v", err)
	}
	// Wiring an existing route again is idempotent.
	if _, _, err := WireRoutes(dir, []string{"GET /users/{id}"}, "apiHandler", "", "", ""); err != nil {
		t.Fatalf("idempotent WireRoutes: %v", err)
	}
	state, err = loadStateDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := state.Units[0].Routes; !reflect.DeepEqual(got, []string{"GET /users/{id}", "POST /save", "DELETE /users/{id}"}) {
		t.Fatalf("routes after rewire = %v", got)
	}
	if state.Units[0].Crate != "example.com/api" || state.Units[0].Path != "example.com/api/portstore" ||
		state.Units[0].Switch != KillSwitch("example.com/api") {
		t.Fatalf("rewire dropped unit details: %+v", state.Units[0])
	}

	before, err := os.ReadFile(filepath.Join(dir, StateFile))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		route   string
		handler string
		want    string
	}{
		{"GET /users/{id}", "other", "overlaps"},
		{"GET /users/{name}", "other", "axum refuses"},
	} {
		if _, _, err := WireRoutes(dir, []string{tc.route}, tc.handler, "example.com/other", "", ""); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("WireRoutes %q to %s error = %v, want %q", tc.route, tc.handler, err, tc.want)
		}
		after, readErr := os.ReadFile(filepath.Join(dir, StateFile))
		if readErr != nil {
			t.Fatal(readErr)
		}
		if !bytes.Equal(before, after) {
			t.Fatalf("refused wire %q changed state", tc.route)
		}
	}
}

func TestWireRoutesRefusesNonHTTPAndBadInputs(t *testing.T) {
	cliRepo := repo(t)
	cli, err := Scaffold(Options{Repo: cliRepo, Name: "prog"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := WireRoutes(cli.Dir, []string{"GET /x"}, "handler", "", "", ""); err == nil || !strings.Contains(err.Error(), "http front doors") {
		t.Fatalf("WireRoutes on cli state = %v, want http front-door refusal", err)
	}

	liftedDir := saveHTTPState(t, State{Kind: AppHTTP, Lifted: true})
	if _, _, err := WireRoutes(liftedDir, []string{"GET /x"}, "handler", "", "", ""); err == nil || !strings.Contains(err.Error(), "lifted") {
		t.Fatalf("WireRoutes on lifted state = %v, want lifted refusal", err)
	}

	httpDir := saveHTTPState(t, State{Kind: AppHTTP})
	for _, tc := range []struct {
		name    string
		routes  []string
		handler string
		want    string
	}{
		{"empty routes", nil, "handler", "at least one route"},
		{"empty handler", []string{"GET /x"}, "", "handler name"},
		{"bad method", []string{"FETCH /x"}, "handler", "method"},
		{"bad path", []string{"GET x"}, "handler", "route `GET x`"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := WireRoutes(httpDir, tc.routes, tc.handler, "", "", ""); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("WireRoutes error = %v, want %q", err, tc.want)
			}
		})
	}

	if _, _, err := WireRoutes(t.TempDir(), []string{"GET /x"}, "handler", "", "", ""); err == nil {
		t.Fatal("WireRoutes without state must fail")
	}
}
