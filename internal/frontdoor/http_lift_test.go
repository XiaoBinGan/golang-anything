package frontdoor

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHTTPFrontDoorLiftRemovesOriginalAndKeepsWiredRoutes(t *testing.T) {
	repo := t.TempDir()
	original := buildTestOriginalServer(t, repo)
	out, err := ScaffoldHTTP(HTTPOptions{
		Repo:         repo,
		Run:          []string{original},
		Name:         "server",
		Original:     original,
		ReadyRequest: "GET /",
		ReadyTimeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := WireRoutes(out.Dir,
		[]string{"GET /users/{id}"},
		"apiHandler", "example.com/api", "example.com/api/portstore", "Answer"); err != nil {
		t.Fatal(err)
	}
	if ok, wired, total, err := CanLift(out.Dir); err != nil || ok || wired != 0 || total != 1 {
		t.Fatalf("CanLift with stub glue = ok %v, %d/%d, %v", ok, wired, total, err)
	}
	if _, err := Lift(out.Dir); err == nil || !strings.Contains(err.Error(), "generated glue") {
		t.Fatalf("lift with stub glue error = %v", err)
	}
	state, err := LoadState(repo)
	if err != nil || state.Lifted {
		t.Fatalf("refused lift changed state: %+v, %v", state, err)
	}
	glue := `package main

import (
	"fmt"
	"net/http"
)

func glue_apiHandler(w http.ResponseWriter, r *http.Request, route string, params map[string]string) {
	fmt.Fprintf(w, "go %s", params["id"])
}
`
	if err := os.WriteFile(filepath.Join(out.Dir, "unit_apiHandler.go"), []byte(glue), 0o644); err != nil {
		t.Fatal(err)
	}
	if ok, wired, total, err := CanLift(out.Dir); err != nil || !ok || wired != 1 || total != 1 {
		t.Fatalf("CanLift after implementing glue = ok %v, %d/%d, %v", ok, wired, total, err)
	}
	if _, err := Lift(out.Dir); err != nil {
		t.Fatalf("lift HTTP: %v", err)
	}
	mainGo, err := os.ReadFile(filepath.Join(out.Dir, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(mainGo), httpLiftedMarker) || strings.Contains(string(mainGo), "startOriginal(") {
		t.Fatalf("main.go was not lifted:\n%s", mainGo)
	}
	for _, gone := range []string{"original.go", "journal.go"} {
		if _, err := os.Stat(filepath.Join(out.Dir, gone)); !os.IsNotExist(err) {
			t.Errorf("lifted front door keeps %s: %v", gone, err)
		}
	}
	if _, err := os.Stat(filepath.Join(out.Dir, "dispatch.go")); err != nil {
		t.Errorf("lifted front door lost dispatch.go: %v", err)
	}
	state, err = LoadState(repo)
	if err != nil || !state.Lifted {
		t.Fatalf("lifted state = %+v, %v", state, err)
	}
	if _, err := Lift(out.Dir); err != nil {
		t.Fatalf("second lift: %v", err)
	}
	if _, _, err := WireRoutes(out.Dir, []string{"POST /save"}, "saveHandler", "example.com/save", "", ""); err == nil || !strings.Contains(err.Error(), "lifted") {
		t.Fatalf("wire after lift error = %v", err)
	}
	binary := buildGeneratedFrontDoor(t, out.Dir)
	base, output, cmd := launchHTTPFrontDoor(t, binary)
	defer stopHTTPFrontDoor(t, cmd)
	status, body, from := httpTestGet(t, base+"/users/42?q=1")
	if status != http.StatusOK || body != "go 42" || from != "" {
		t.Fatalf("lifted wired response = %d %q %q\n%s", status, body, from, output.String())
	}
	status, body, _ = httpTestGet(t, base+"/elsewhere")
	if status != http.StatusNotFound || strings.Contains(body, "original") {
		t.Fatalf("lifted fallback response = %d %q, want 404 without original\n%s", status, body, output.String())
	}
}
