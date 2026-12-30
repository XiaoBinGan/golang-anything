package frontdoor

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/diff"
	"github.com/XiaoBinGan/golang-anything/internal/knownfailures"
)

func writeGateUnit(t *testing.T, dir, cases, driver string) {
	t.Helper()
	writeReplayUnit(t, dir, driver, cases)
	if err := os.WriteFile(filepath.Join(dir, "Cargo.toml"),
		[]byte("[package]\nname = \"text-go\"\nversion = \"0.1.0\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"),
		[]byte("{\"unit\":\"src/text.ts\",\"language\":\"typescript\"}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestUnsupportedShadowAdviceNamesTheLanguageAndNoShadow(t *testing.T) {
	for _, language := range []string{"php", "swift", "csharp", "powershell"} {
		advice := UnsupportedShadowAdvice(t.TempDir(), libraryUnitManifest{Language: language})
		label := strings.ToLower(language)
		if language == "csharp" {
			label = "c#"
		}
		if advice == "" || !strings.Contains(strings.ToLower(advice), label) {
			t.Errorf("%s advice = %q", language, advice)
		}
		if !strings.Contains(advice, "no shadow module") {
			t.Errorf("%s advice does not explain there is no shadow: %q", language, advice)
		}
	}
	for _, language := range []string{"typescript", "python", "go", ""} {
		if advice := UnsupportedShadowAdvice(t.TempDir(), libraryUnitManifest{Language: language}); advice != "" {
			t.Errorf("%s got unsupported advice %q", language, advice)
		}
	}
}

func TestWireLibraryCrateRefusesUnsupportedShadowLanguageWithoutWriting(t *testing.T) {
	repo := t.TempDir()
	writeLibrarySource(t, repo, "src/text.ts", "export function twice(x: number) { return x * 2 }\n")
	out, err := ScaffoldLibrary(LibraryFrontDoorOptions{Repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	unit := filepath.Join(repo, "text-go")
	if err := os.MkdirAll(unit, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(unit, "golang-anything.json"),
		[]byte("{\"unit\":\"src/text.ts\",\"language\":\"php\"}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stateBefore, _ := os.ReadFile(filepath.Join(out.Dir, StateFile))
	cargoBefore, _ := os.ReadFile(filepath.Join(out.Dir, "Cargo.toml"))
	if _, err := WireLibraryCrate(out.Dir, LibraryWireOptions{
		Unit: "src/text.ts", Crate: "text-go", Path: "../text-go",
	}, false); err == nil || !strings.HasPrefix(err.Error(), "`app wire` cannot wire a PHP library unit yet") ||
		!strings.Contains(err.Error(), "no shadow module") || !strings.Contains(err.Error(), "require ") {
		t.Fatalf("unsupported shadow error = %v", err)
	}
	stateAfter, _ := os.ReadFile(filepath.Join(out.Dir, StateFile))
	cargoAfter, _ := os.ReadFile(filepath.Join(out.Dir, "Cargo.toml"))
	if string(stateBefore) != string(stateAfter) || string(cargoBefore) != string(cargoAfter) {
		t.Fatal("a refused unsupported shadow wire changed the front door")
	}
}

func TestWireLibraryCrateGatePassesMatchingCasesAndReportsIt(t *testing.T) {
	repo := t.TempDir()
	writeLibrarySource(t, repo, "src/text.ts", "export function twice(x: number) { return x * 2 }\n")
	out, err := ScaffoldLibrary(LibraryFrontDoorOptions{Repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	unit := filepath.Join(repo, "text-go")
	writeGateUnit(t, unit, "{\"fn\":\"twice\",\"args\":[2],\"ok\":4}\n", copyDriver)
	wired, err := WireLibraryCrate(out.Dir, LibraryWireOptions{
		Unit: "src/text.ts", Crate: "text-go", Path: "../text-go",
	}, false)
	if err != nil {
		t.Fatalf("gated wire: %v", err)
	}
	if wired.Gate == nil || !*wired.Gate {
		t.Fatalf("gate = %v, want true", wired.Gate)
	}
}

func TestWireLibraryCrateGateRefusesMismatchAndMissingExportObligation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cases  string
		driver string
		want   string
	}{
		{"mismatch", "{\"fn\":\"twice\",\"args\":[2],\"ok\":4}\n", wrongDriver, "does not pass gate"},
		{"missing obligation", "{\"fn\":\"twice\",\"args\":[2],\"ok\":4}\n", copyDriver, "no recorded case for join"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := t.TempDir()
			writeLibrarySource(t, repo, "src/text.ts",
				"export function twice(x: number) { return x * 2 }\nexport function join(a: string, b: string) { return a + b }\n")
			out, err := ScaffoldLibrary(LibraryFrontDoorOptions{Repo: repo})
			if err != nil {
				t.Fatal(err)
			}
			unit := filepath.Join(repo, "text-go")
			writeGateUnit(t, unit, tc.cases, tc.driver)
			stateBefore, _ := os.ReadFile(filepath.Join(out.Dir, StateFile))
			cargoBefore, _ := os.ReadFile(filepath.Join(out.Dir, "Cargo.toml"))
			_, err = WireLibraryCrate(out.Dir, LibraryWireOptions{
				Unit: "src/text.ts", Crate: "text-go", Path: "../text-go",
			}, false)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("gate error = %v, want %q", err, tc.want)
			}
			stateAfter, _ := os.ReadFile(filepath.Join(out.Dir, StateFile))
			cargoAfter, _ := os.ReadFile(filepath.Join(out.Dir, "Cargo.toml"))
			if string(stateBefore) != string(stateAfter) || string(cargoBefore) != string(cargoAfter) {
				t.Fatal("a refused gate changed the front door")
			}
		})
	}
}

func TestWireLibraryCrateSkipGateBypassesMismatchingCases(t *testing.T) {
	repo := t.TempDir()
	writeLibrarySource(t, repo, "src/text.ts", "export function twice(x: number) { return x * 2 }\n")
	out, err := ScaffoldLibrary(LibraryFrontDoorOptions{Repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	unit := filepath.Join(repo, "text-go")
	writeGateUnit(t, unit, "{\"fn\":\"twice\",\"args\":[2],\"ok\":4}\n", wrongDriver)
	wired, err := WireLibraryCrate(out.Dir, LibraryWireOptions{
		Unit: "src/text.ts", Crate: "text-go", Path: "../text-go", SkipGate: true,
	}, false)
	if err != nil {
		t.Fatalf("skip-gate wire: %v", err)
	}
	if wired.Gate != nil {
		t.Fatalf("skipped gate = %v, want nil", *wired.Gate)
	}
}

func TestValidateLibraryCrateChecksTheCargoPackageName(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Cargo.toml"),
		[]byte("[package]\nname = \"other-go\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ValidateLibraryCrate(dir, "text-go"); err == nil ||
		!strings.Contains(err.Error(), "package \"other-go\", not \"text-go\"") {
		t.Fatalf("mismatched package error = %v", err)
	}
	if err := ValidateLibraryCrate(dir, "other-go"); err != nil {
		t.Fatalf("matching package: %v", err)
	}
}

func TestLibraryLiftBuildsReplaysAndRefusesFallback(t *testing.T) {
	repo := t.TempDir()
	writeLibrarySource(t, repo, "src/text.ts", "export function twice(x: number) { return x * 2 }\n")
	out, err := ScaffoldLibrary(LibraryFrontDoorOptions{Repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	unit := filepath.Join(repo, "text-go")
	writeGateUnit(t, unit, "{\"fn\":\"twice\",\"args\":[2],\"ok\":4}\n", copyDriver)
	if _, err := WireLibraryCrate(out.Dir, LibraryWireOptions{
		Unit: "src/text.ts", Crate: "text-go", Path: "../text-go",
	}, false); err != nil {
		t.Fatal(err)
	}
	fakeCargo(t, "exit 0")
	if _, err := Lift(out.Dir); err != nil {
		t.Fatalf("Lift with passing unit: %v", err)
	}
	state, err := LoadState(repo)
	if err != nil || !state.Lifted {
		t.Fatalf("lifted state = %+v, %v", state, err)
	}
}

func TestCheckFrontDoorBuildsAndReplaysACLIFrontDoor(t *testing.T) {
	repo := t.TempDir()
	writeLibrarySource(t, repo, "go.mod", "module checkfixture\n\ngo 1.24\n")
	writeLibrarySource(t, repo, "main.go", "package main\nimport \"fmt\"\nfunc main(){ fmt.Println(\"hello\") }\n")
	out := filepath.Join(repo, AppDir)
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "go.mod"), []byte("module example.com/checkfixture/go-app\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "main.go"), []byte("package main\nimport \"fmt\"\nfunc main(){ fmt.Println(\"hello\") }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	state := State{Schema: StateSchema, Name: "checkfixture", Commands: []string{}, Units: []WiredUnit{}, Kind: AppCLI}
	if err := saveStateDir(out, state); err != nil {
		t.Fatal(err)
	}
	casesDir := filepath.Join(repo, "golang-anything-cases")
	if err := os.MkdirAll(casesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cases := []map[string]any{{"name": "hello", "argv": []string{}, "stdout": "hello\n", "stderr": "", "exit": 0}}
	raw, _ := json.Marshal(cases)
	if err := os.WriteFile(filepath.Join(casesDir, "cases.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	checked, err := CheckFrontDoor(repo, out)
	if err != nil {
		t.Fatalf("CheckFrontDoor: %v", err)
	}
	if checked.Kind != AppCLI || checked.Cases != 1 || checked.Passed != 1 || len(checked.Failed) != 0 {
		t.Fatalf("check outcome = %+v", checked)
	}
	if _, err := os.Stat(checked.Binary); err != nil {
		t.Fatalf("checked binary missing: %v", err)
	}
}

func TestLibraryUnitGateHonorsKeptExports(t *testing.T) {
	repo := t.TempDir()
	writeLibrarySource(t, repo, "src/text.ts",
		"export function twice(x: number) { return x * 2 }\nexport function join(a: string, b: string) { return a + b }\n")
	out, err := ScaffoldLibrary(LibraryFrontDoorOptions{Repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	unit := filepath.Join(repo, "text-go")
	writeGateUnit(t, unit, "{\"fn\":\"twice\",\"args\":[2],\"ok\":4}\n", copyDriver)
	wired, err := WireLibraryCrate(out.Dir, LibraryWireOptions{
		Unit: "src/text.ts", Crate: "text-go", Path: "../text-go", Kept: []string{"join"},
	}, false)
	if err != nil {
		t.Fatalf("kept export should waive its case: %v", err)
	}
	if wired.Gate == nil || !*wired.Gate {
		t.Fatalf("gate = %v, want true", wired.Gate)
	}
	if !reflect.DeepEqual(wired.Kept, []string{"join"}) {
		t.Fatalf("kept = %v", wired.Kept)
	}
}

func TestServerServesWiredRoutesOfALiftedHTTPFrontDoorWithoutOriginal(t *testing.T) {
	dir := t.TempDir()
	state := State{
		Schema: StateSchema, Name: "srv", Commands: []string{}, Kind: AppHTTP, Lifted: true,
		Units: []WiredUnit{{
			Name: "api", Crate: "api", Path: "example.com/api", Commands: []string{},
			Routes: []string{"GET /ready"}, Switch: KillSwitch("api"),
		}},
	}
	if err := saveStateDir(dir, state); err != nil {
		t.Fatal(err)
	}
	route, err := ParseRoute("GET /ready")
	if err != nil {
		t.Fatal(err)
	}
	server, err := StartServer(context.Background(), ServerOptions{
		FrontDoor: dir,
		Routes: []HTTPRoute{{Route: route, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, "lifted route")
		})}},
	})
	if err != nil {
		t.Fatalf("StartServer lifted routes: %v", err)
	}
	defer server.Close()
	response, err := http.Get("http://" + server.Addr() + "/ready")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if response.StatusCode != http.StatusOK || string(body) != "lifted route" {
		t.Fatalf("lifted route response = %d %q", response.StatusCode, body)
	}
}

func TestServerLiftedHTTPWithoutHandlersStillRefuses(t *testing.T) {
	dir := t.TempDir()
	state := State{
		Schema: StateSchema, Name: "srv", Commands: []string{}, Kind: AppHTTP, Lifted: true,
		Units: []WiredUnit{{Name: "api", Crate: "api", Path: "example.com/api", Commands: []string{}, Routes: []string{"GET /ready"}}},
	}
	if err := saveStateDir(dir, state); err != nil {
		t.Fatal(err)
	}
	if _, err := StartServer(context.Background(), ServerOptions{FrontDoor: dir}); err == nil ||
		!strings.Contains(err.Error(), "lifted") {
		t.Fatalf("lifted without handlers error = %v", err)
	}
}

func TestLibraryUnitGateAcceptsListedKnownFailureAndRejectsFixedList(t *testing.T) {
	for _, tc := range []struct {
		name      string
		driver    string
		wantPass  bool
		knownArgs string
	}{
		{"listed failure passes", wrongDriver, true, `[2]`},
		{"listed failure that passes fails gate", copyDriver, false, `[2]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := t.TempDir()
			writeLibrarySource(t, repo, "src/text.ts", "export function twice(x: number) { return x * 2 }\n")
			out, err := ScaffoldLibrary(LibraryFrontDoorOptions{Repo: repo})
			if err != nil {
				t.Fatal(err)
			}
			unit := filepath.Join(repo, "text-go")
			writeGateUnit(t, unit, `{"fn":"twice","args":[2],"ok":4}`+"\n", tc.driver)
			if _, err := knownfailures.Write(unit, []knownfailures.Mismatch{{
				Fn: "twice", Args: []any{2},
			}}); err != nil {
				t.Fatal(err)
			}
			if tc.wantPass {
				d, err := diff.Run(diff.Options{CrateDir: unit})
				if err != nil || d.KnownFailing != 1 || len(d.Mismatch) != 0 {
					t.Fatalf("diff with a listed failure = %+v, %v", d, err)
				}
			}
			ran, failed, err := LibraryUnitGate(unit, []string{"twice"}, nil)
			if err != nil || !ran {
				t.Fatalf("LibraryUnitGate ran=%v err=%v", ran, err)
			}
			if tc.wantPass && len(failed) != 0 {
				t.Fatalf("gate failed a listed known failure: %v", failed)
			}
			if !tc.wantPass && len(failed) == 0 {
				t.Fatal("gate passed a listed known failure that now matches")
			}
			wired, err := WireLibraryCrate(out.Dir, LibraryWireOptions{
				Unit: "src/text.ts", Crate: "text-go", Path: "../text-go",
			}, false)
			if tc.wantPass {
				if err != nil {
					t.Fatalf("materialized wire with a listed known failure: %v", err)
				}
				if wired.Gate == nil || !*wired.Gate {
					t.Fatalf("wired gate = %v, want true", wired.Gate)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "does not pass gate") {
				t.Fatalf("wire error = %v, want gate refusal", err)
			}
		})
	}
}

func TestServerRefusesLibraryFrontDoor(t *testing.T) {
	repo := t.TempDir()
	writeLibrarySource(t, repo, "src/text.ts", "export function twice(x: number) { return x * 2 }\n")
	out, err := ScaffoldLibrary(LibraryFrontDoorOptions{Repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	_, err = StartServer(context.Background(), ServerOptions{
		FrontDoor: out.Dir, Command: []string{"sh", "-c", "exit 0"},
	})
	if err == nil || !strings.Contains(err.Error(), "is a library") ||
		!strings.Contains(err.Error(), "serve") {
		t.Fatalf("StartServer library error = %v", err)
	}
}
