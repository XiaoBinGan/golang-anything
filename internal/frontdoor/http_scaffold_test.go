package frontdoor

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/app"
)

func buildGeneratedFrontDoor(t *testing.T, dir string) string {
	t.Helper()
	goBin := filepath.Join(runtime.GOROOT(), "bin", "go")
	if _, err := os.Stat(goBin); err != nil {
		goBin = "go"
	}
	binary := filepath.Join(t.TempDir(), "frontdoor")
	cmd := exec.Command(goBin, "build", "-o", binary, ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build generated front door: %v\n%s", err, out)
	}
	return binary
}

func TestScaffoldRecordedHTTPServerBuilds(t *testing.T) {
	repo := t.TempDir()
	casesDir := app.CasesDir(repo)
	if err := os.MkdirAll(casesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	config := app.NewConfig("server")
	config.Run = []string{"/bin/true"}
	config.HTTP = json.RawMessage(`{"ready_request":"GET /health","ready_secs":9}`)
	if err := config.Save(casesDir); err != nil {
		t.Fatal(err)
	}
	out, err := Scaffold(Options{Repo: repo})
	if err != nil {
		t.Fatalf("Scaffold HTTP: %v", err)
	}
	if out.Kind != AppHTTP || len(out.Routes) != 0 || len(out.Commands) != 0 {
		t.Fatalf("HTTP outcome = %+v", out)
	}
	state, err := LoadState(repo)
	if err != nil {
		t.Fatal(err)
	}
	if state.Kind != AppHTTP || len(state.Commands) != 0 || len(state.Routes) != 0 || len(state.Units) != 0 {
		t.Fatalf("HTTP state = %+v", state)
	}
	for _, gone := range []string{"commands.go", "hooks.go", "hooks_wired.go"} {
		if _, err := os.Stat(filepath.Join(out.Dir, gone)); !os.IsNotExist(err) {
			t.Errorf("HTTP scaffold wrote CLI file %s: %v", gone, err)
		}
	}
	mainGo, err := os.ReadFile(filepath.Join(out.Dir, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(mainGo), httpFrontDoorMarker) {
		t.Fatalf("main.go lacks HTTP marker:\n%s", mainGo)
	}
	original, err := os.ReadFile(filepath.Join(out.Dir, "original.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`readyRequest  = "GET /health"`, `readyTimeout  = 9 * time.Second`, `var originalCommand = []string{"/bin/true"}`} {
		if !strings.Contains(string(original), want) {
			t.Errorf("original.go missing %q", want)
		}
	}
	buildGeneratedFrontDoor(t, out.Dir)
}

func TestWireRoutesRewritesGeneratedHTTPGlue(t *testing.T) {
	repo := t.TempDir()
	out, err := ScaffoldHTTP(HTTPOptions{
		Repo:     repo,
		Run:      []string{"/bin/true"},
		Name:     "server",
		Original: "/bin/true",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := WireRoutes(out.Dir,
		[]string{"GET /users/{id}", "POST /save"},
		"apiHandler", "example.com/api", "example.com/api/portstore", "Answer"); err != nil {
		t.Fatalf("WireRoutes: %v", err)
	}
	gluePath := filepath.Join(out.Dir, "unit_apiHandler.go")
	glue, err := os.ReadFile(gluePath)
	if err != nil {
		t.Fatalf("generated glue: %v", err)
	}
	for _, want := range []string{
		`func glue_apiHandler(w http.ResponseWriter, r *http.Request, route string, params map[string]string)`,
		"example.com/api/portstore.Answer",
		"http.StatusNotImplemented",
	} {
		if !strings.Contains(string(glue), want) {
			t.Errorf("glue missing %q:\n%s", want, glue)
		}
	}
	const editMarker = "\n// kept across later wires\n"
	if err := os.WriteFile(gluePath, append(glue, []byte(editMarker)...), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := WireRoutes(out.Dir,
		[]string{"DELETE /users/{id}"}, "apiHandler", "example.com/api", "", ""); err != nil {
		t.Fatalf("second WireRoutes: %v", err)
	}
	glueAfter, err := os.ReadFile(gluePath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(glueAfter), editMarker) {
		t.Fatal("route wiring overwrote edited unit glue")
	}
	if _, _, err := WireRoutes(out.Dir, []string{"*"}, "apiHandler", "example.com/api", "", ""); err != nil {
		t.Fatalf("WireRoutes catch-all: %v", err)
	}
	routes, err := os.ReadFile(filepath.Join(out.Dir, httpWiringFile))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`key: "GET /users/{id}"`,
		`key: "POST /save"`,
		`key: "DELETE /users/{id}"`,
		`key: "*"`,
		`pattern: regexp.MustCompile("^users/([^/]+)$")`,
		`names: []string{"id"}`,
		`glue_apiHandler(w, r, "DELETE /users/{id}", PathParams(r))`,
		`glue_apiHandler(w, r, "*", PathParams(r))`,
	} {
		if !strings.Contains(string(routes), want) {
			t.Errorf("routes_wired.go missing %q:\n%s", want, routes)
		}
	}
	state, err := LoadState(repo)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Units) != 1 || len(state.Units[0].Routes) != 4 {
		t.Fatalf("state after four route wires = %+v", state.Units)
	}
	buildGeneratedFrontDoor(t, out.Dir)
}

func buildTestOriginalServer(t *testing.T, repo string) string {
	t.Helper()
	source := filepath.Join(repo, "original-server.go")
	body := `package main

import (
	"fmt"
	"net/http"
	"os"
	"strconv"
	"time"
)

func main() {
	if path := os.Getenv("GA_TEST_ORIGINAL_PORT_FILE"); path != "" {
		_ = os.WriteFile(path, []byte(os.Getenv("PORT")), 0o600)
	}
	if path := os.Getenv("GA_TEST_ORIGINAL_PID_FILE"); path != "" {
		_ = os.WriteFile(path, []byte(strconv.Itoa(os.Getpid())), 0o600)
	}
	http.HandleFunc("/headers", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-From", "original")
		fmt.Fprintf(w, "%s|%s|%s", r.Header.Get("X-Forwarded-For"), r.Header.Get("Forwarded"), r.Header.Get("X-Forwarded-Proto"))
	})
	http.HandleFunc("/stream", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-From", "original")
		w.Header().Set("Content-Length", "10")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("first"))
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		time.Sleep(800 * time.Millisecond)
		_, _ = w.Write([]byte("11111"))
	})
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-From", "original")
		fmt.Fprintf(w, "original %s %s", r.Method, r.URL.RequestURI())
	})
	if err := http.ListenAndServe("127.0.0.1:"+os.Getenv("PORT"), nil); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
`
	if err := os.WriteFile(source, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	goBin := filepath.Join(runtime.GOROOT(), "bin", "go")
	if _, err := os.Stat(goBin); err != nil {
		goBin = "go"
	}
	binary := filepath.Join(repo, "original-server")
	cmd := exec.Command(goBin, "build", "-o", binary, source)
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build original server: %v\n%s", err, out)
	}
	return binary
}

func freeHTTPTestPort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	return port
}

func frontDoorTestEnv(extra ...string) []string {
	env := make([]string, 0, len(os.Environ())+len(extra))
	for _, entry := range os.Environ() {
		if strings.HasPrefix(entry, "PORT=") || strings.HasPrefix(entry, "GOLANG_ANYTHING_") {
			continue
		}
		env = append(env, entry)
	}
	return append(env, extra...)
}

func stopHTTPFrontDoor(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	if cmd == nil || cmd.Process == nil || cmd.ProcessState != nil {
		return
	}
	_ = cmd.Process.Signal(os.Interrupt)
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		_ = cmd.Process.Kill()
		<-done
	}
}

func launchHTTPFrontDoor(t *testing.T, binary string, extraEnv ...string) (string, *bytes.Buffer, *exec.Cmd) {
	t.Helper()
	port := freeHTTPTestPort(t)
	cmd := exec.Command(binary)
	cmd.Env = frontDoorTestEnv(append([]string{"PORT=" + strconv.Itoa(port)}, extraEnv...)...)
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Start(); err != nil {
		t.Fatalf("start generated HTTP front door: %v", err)
	}
	base := "http://127.0.0.1:" + strconv.Itoa(port)
	client := &http.Client{Timeout: 500 * time.Millisecond}
	deadline := time.Now().Add(10 * time.Second)
	for {
		resp, err := client.Get(base + "/ready")
		if err == nil {
			_ = resp.Body.Close()
			return base, &output, cmd
		}
		if time.Now().After(deadline) {
			stopHTTPFrontDoor(t, cmd)
			t.Fatalf("generated HTTP front door did not start: %v\n%s", err, output.String())
		}
		time.Sleep(30 * time.Millisecond)
	}
}

func httpTestGet(t *testing.T, url string) (int, string, string) {
	t.Helper()
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(body), resp.Header.Get("X-From")
}

func TestGeneratedHTTPFrontDoorProxiesAndDispatchesWiredRoute(t *testing.T) {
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
	binary := buildGeneratedFrontDoor(t, out.Dir)
	fallbackLog := filepath.Join(t.TempDir(), "fallback.log")

	base, output, cmd := launchHTTPFrontDoor(t, binary, "GOLANG_ANYTHING_FALLBACK_LOG="+fallbackLog)
	status, body, from := httpTestGet(t, base+"/elsewhere?q=1")
	if status != http.StatusOK || body != "original GET /elsewhere?q=1" || from != "original" {
		stopHTTPFrontDoor(t, cmd)
		t.Fatalf("fallback response = %d %q %q\n%s", status, body, from, output.String())
	}
	status, body, _ = httpTestGet(t, base+"/users/42")
	if status != http.StatusNotImplemented || !strings.Contains(body, "glue") {
		stopHTTPFrontDoor(t, cmd)
		t.Fatalf("unfilled glue response = %d %q\n%s", status, body, output.String())
	}
	stopHTTPFrontDoor(t, cmd)

	glue := `package main

import (
	"fmt"
	"net/http"
)

func glue_apiHandler(w http.ResponseWriter, r *http.Request, route string, params map[string]string) {
	w.Header().Set("X-From", "go")
	fmt.Fprintf(w, "go %s %s %s", route, params["id"], r.URL.RawQuery)
}
`
	if err := os.WriteFile(filepath.Join(out.Dir, "unit_apiHandler.go"), []byte(glue), 0o644); err != nil {
		t.Fatal(err)
	}
	binary = buildGeneratedFrontDoor(t, out.Dir)
	base, output, cmd = launchHTTPFrontDoor(t, binary, "GOLANG_ANYTHING_FALLBACK_LOG="+fallbackLog)
	status, body, from = httpTestGet(t, base+"/users/42?q=1")
	if status != http.StatusOK || body != "go GET /users/{id} 42 q=1" || from != "go" {
		stopHTTPFrontDoor(t, cmd)
		t.Fatalf("wired route response = %d %q %q\n%s", status, body, from, output.String())
	}
	status, body, from = httpTestGet(t, base+"/users/a%2Fb?q=1")
	if status != http.StatusOK || body != "go GET /users/{id} a/b q=1" || from != "go" {
		stopHTTPFrontDoor(t, cmd)
		t.Fatalf("encoded-slash route response = %d %q %q\n%s", status, body, from, output.String())
	}
	status, body, from = httpTestGet(t, base+"/users/42/extra")
	if status != http.StatusOK || body != "original GET /users/42/extra" || from != "original" {
		stopHTTPFrontDoor(t, cmd)
		t.Fatalf("unmatched route response = %d %q %q\n%s", status, body, from, output.String())
	}
	stopHTTPFrontDoor(t, cmd)

	base, output, cmd = launchHTTPFrontDoor(t, binary,
		"GOLANG_ANYTHING_FALLBACK_LOG="+fallbackLog,
		KillSwitch("example.com/api")+"=original")
	status, body, from = httpTestGet(t, base+"/users/42")
	if status != http.StatusOK || body != "original GET /users/42" || from != "original" {
		stopHTTPFrontDoor(t, cmd)
		t.Fatalf("kill switch response = %d %q %q\n%s", status, body, from, output.String())
	}
	stopHTTPFrontDoor(t, cmd)

	logged, err := os.ReadFile(fallbackLog)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"GET /elsewhere?q=1", "GET /users/42/extra", "GET /users/42"} {
		if !strings.Contains(string(logged), line) {
			t.Errorf("fallback log missing %q:\n%s", line, logged)
		}
	}
	if strings.Contains(string(logged), "GET /users/42?q=1") {
		t.Errorf("wired request was logged as a fallback:\n%s", logged)
	}
}

func TestScaffoldHTTPRefusesRecordedFixedPortAndMissingFreshSnapshot(t *testing.T) {
	for _, tc := range []struct {
		name string
		http string
		want string
	}{
		{"fixed port", `{"port":3000}`, "port of its own"},
		{"fresh without snapshot", `{"fresh":["data"]}`, "record again to snapshot the fresh files"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := t.TempDir()
			casesDir := app.CasesDir(repo)
			if err := os.MkdirAll(casesDir, 0o755); err != nil {
				t.Fatal(err)
			}
			config := app.NewConfig("server")
			config.Run = []string{"/bin/true"}
			config.HTTP = json.RawMessage(tc.http)
			if err := config.Save(casesDir); err != nil {
				t.Fatal(err)
			}
			if _, err := Scaffold(Options{Repo: repo}); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Scaffold error = %v, want %q", err, tc.want)
			}
			if _, err := os.Stat(filepath.Join(repo, Dir)); !os.IsNotExist(err) {
				t.Fatalf("refused scaffold created %s: %v", Dir, err)
			}
		})
	}
}

func TestScaffoldHTTPRejectsBadRoutes(t *testing.T) {
	repo := t.TempDir()
	if _, err := ScaffoldHTTP(HTTPOptions{Repo: repo, Run: []string{"/bin/true"}, Routes: []string{"FETCH /x"}}); err == nil || !strings.Contains(err.Error(), "method") {
		t.Fatalf("bad route error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo, Dir)); !os.IsNotExist(err) {
		t.Fatalf("bad route scaffold created %s: %v", Dir, err)
	}
}

func TestScaffoldHTTPMaterializesRecordedFreshSnapshot(t *testing.T) {
	repo := t.TempDir()
	source := filepath.Join(repo, "fresh-server.go")
	body := `package main

import (
	"fmt"
	"net/http"
	"os"
)

func main() {
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		value, err := os.ReadFile("data/value.txt")
		if err != nil {
			value = []byte("missing:" + err.Error())
		}
		cwd, _ := os.Getwd()
		fmt.Fprintf(w, "%s|%s", value, cwd)
	})
	if err := http.ListenAndServe("127.0.0.1:"+os.Getenv("PORT"), nil); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
`
	if err := os.WriteFile(source, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	goBin := filepath.Join(runtime.GOROOT(), "bin", "go")
	if _, err := os.Stat(goBin); err != nil {
		goBin = "go"
	}
	original := filepath.Join(repo, "fresh-server")
	cmd := exec.Command(goBin, "build", "-o", original, source)
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build original server: %v\n%s", err, out)
	}
	casesDir := app.CasesDir(repo)
	if err := os.MkdirAll(casesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	config := app.NewConfig("server")
	config.Run = []string{original}
	config.HTTP = json.RawMessage(`{"fresh":["data"],"ready_request":"GET /"}`)
	if err := config.Save(casesDir); err != nil {
		t.Fatal(err)
	}
	snapshot := filepath.Join(casesDir, app.HTTPDir, "files", "data")
	if err := os.MkdirAll(snapshot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(snapshot, "value.txt"), []byte("fresh-value"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "data.txt"), []byte("repo-value"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := Scaffold(Options{Repo: repo})
	if err != nil {
		t.Fatalf("Scaffold with fresh: %v", err)
	}
	copied := filepath.Join(out.Dir, httpFreshDir, "data", "value.txt")
	raw, err := os.ReadFile(copied)
	if err != nil || string(raw) != "fresh-value" {
		t.Fatalf("generated fresh snapshot = %q, %v", raw, err)
	}
	found := false
	for _, file := range out.Files {
		if file == "fresh/data/value.txt" {
			found = true
		}
	}
	if !found {
		t.Fatalf("outcome files omit generated fresh snapshot: %v", out.Files)
	}
	binary := buildGeneratedFrontDoor(t, out.Dir)
	base, output, cmd := launchHTTPFrontDoor(t, binary)
	status, got, _ := httpTestGet(t, base+"/")
	stopHTTPFrontDoor(t, cmd)
	if status != http.StatusOK || !strings.HasPrefix(got, "fresh-value|") {
		t.Fatalf("fresh fallback = %d %q\n%s", status, got, output.String())
	}
	cwd := strings.TrimPrefix(got, "fresh-value|")
	if cwd == repo {
		t.Fatalf("original ran in the repository instead of a materialized snapshot: %q", cwd)
	}
}

func TestGeneratedHTTPFrontDoorWritesBoundedFallbackJournal(t *testing.T) {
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
	binary := buildGeneratedFrontDoor(t, out.Dir)
	journal := filepath.Join(t.TempDir(), "fallback.jsonl")
	base, output, cmd := launchHTTPFrontDoor(t, binary, FallbackJournalEnv+"="+journal)
	status, got, _ := httpTestGet(t, base+"/users/42?q=1")
	if status != http.StatusOK || got != "go 42" {
		stopHTTPFrontDoor(t, cmd)
		t.Fatalf("wired response = %d %q\n%s", status, got, output.String())
	}
	response, err := (&http.Client{Timeout: 5 * time.Second}).Post(base+"/save?q=1", "text/plain", strings.NewReader("hello"))
	if err != nil {
		stopHTTPFrontDoor(t, cmd)
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, response.Body)
	_ = response.Body.Close()
	stopHTTPFrontDoor(t, cmd)
	raw, err := os.ReadFile(journal)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	want := HTTPJournalLine("POST", "/save?q=1", []byte("hello"), http.StatusOK)
	found := false
	for _, line := range lines {
		if strings.Contains(line, `"path":"/users/42?q=1"`) {
			t.Fatalf("wired request reached the journal: %s", line)
		}
		if line == want {
			found = true
		}
	}
	if !found {
		t.Fatalf("journal lacks the fallback line %s:\n%s", want, raw)
	}
}

func writeRecordedHTTPRouteFile(t *testing.T, dir, name, doc string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScaffoldRecordedHTTPServerUsesFixtureRoutes(t *testing.T) {
	repo := t.TempDir()
	casesDir := app.CasesDir(repo)
	httpDir := filepath.Join(casesDir, app.HTTPDir)
	writeRecordedHTTPRouteFile(t, httpDir, "capture-0000000001.toml", `[request]
method = "POST"
path = "/items?draft=1"

[response]
status = 201
`)
	writeRecordedHTTPRouteFile(t, httpDir, "capture-0000000002.toml", `recorded_path = "/items/1?expand=1"

[request]
method = "GET"
path = "/items/{{id}}"

[response]
status = 200
`)
	writeRecordedHTTPRouteFile(t, httpDir, "capture-0000000003.toml", `recorded_path = "/items/1?expand=2"

[request]
method = "GET"
path = "/items/{{id}}"

[response]
status = 200
`)
	config := app.NewConfig("server")
	config.Run = []string{"/bin/true"}
	config.HTTP = json.RawMessage(`{"ready_request":"GET /health"}`)
	if err := config.Save(casesDir); err != nil {
		t.Fatal(err)
	}
	out, err := Scaffold(Options{Repo: repo})
	if err != nil {
		t.Fatalf("Scaffold HTTP: %v", err)
	}
	want := []string{"POST /items", "GET /items/1"}
	if len(out.Routes) != len(want) {
		t.Fatalf("routes = %v, want %v", out.Routes, want)
	}
	for i := range want {
		if out.Routes[i] != want[i] {
			t.Fatalf("routes = %v, want %v", out.Routes, want)
		}
	}
	state, err := LoadState(repo)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Routes) != len(want) {
		t.Fatalf("state routes = %v, want %v", state.Routes, want)
	}
	routesGo, err := os.ReadFile(filepath.Join(out.Dir, httpWiringFile))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(routesGo), "routeSpecs") {
		t.Fatalf("wired routes file lacks routeSpecs:\n%s", routesGo)
	}
}

func TestScaffoldRecordedHTTPServerReportsMalformedRouteFixture(t *testing.T) {
	repo := t.TempDir()
	casesDir := app.CasesDir(repo)
	httpDir := filepath.Join(casesDir, app.HTTPDir)
	writeRecordedHTTPRouteFile(t, httpDir, "broken.toml", "not a fixture\n")
	config := app.NewConfig("server")
	config.Run = []string{"/bin/true"}
	config.HTTP = json.RawMessage(`{"ready_request":"GET /health"}`)
	if err := config.Save(casesDir); err != nil {
		t.Fatal(err)
	}
	if _, err := Scaffold(Options{Repo: repo}); err == nil || !strings.Contains(err.Error(), "broken.toml") {
		t.Fatalf("malformed fixture error = %v", err)
	}
}

func TestGeneratedHTTPFrontDoorPreservesForwardingHeaders(t *testing.T) {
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
	binary := buildGeneratedFrontDoor(t, out.Dir)
	base, output, cmd := launchHTTPFrontDoor(t, binary)
	defer stopHTTPFrontDoor(t, cmd)

	request, err := http.NewRequest(http.MethodGet, base+"/headers", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("X-Forwarded-For", "203.0.113.9")
	request.Header.Set("Forwarded", "for=203.0.113.9")
	request.Header.Set("X-Forwarded-Proto", "https")
	response, err := (&http.Client{Timeout: 5 * time.Second}).Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(body), "203.0.113.9|for=203.0.113.9|https"; got != want {
		t.Fatalf("original received forwarding headers as %q, want %q\n%s", got, want, output.String())
	}
}

func TestGeneratedHTTPFrontDoorStreamsAnnouncedLengthResponses(t *testing.T) {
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
	binary := buildGeneratedFrontDoor(t, out.Dir)
	base, output, cmd := launchHTTPFrontDoor(t, binary)
	defer stopHTTPFrontDoor(t, cmd)

	client := &http.Client{Timeout: 5 * time.Second}
	response, err := client.Get(base + "/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	first := make([]byte, 5)
	done := make(chan error, 1)
	go func() {
		_, err := io.ReadFull(response.Body, first)
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
		if string(first) != "first" {
			t.Fatalf("first chunk = %q", first)
		}
	case <-time.After(600 * time.Millisecond):
		t.Fatalf("the first chunk did not arrive while the original still held the body\n%s", output.String())
	}
	rest, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if string(rest) != "11111" {
		t.Fatalf("rest of streamed body = %q", rest)
	}
}

func TestGeneratedHTTPFrontDoorStopsTheOriginalProcessTree(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the wrapper uses sh")
	}
	repo := t.TempDir()
	original := buildTestOriginalServer(t, repo)
	wrapper := filepath.Join(repo, "wrapper.sh")
	if err := os.WriteFile(wrapper, []byte("#!/bin/sh\n"+strconv.Quote(original)+"\necho done\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := ScaffoldHTTP(HTTPOptions{
		Repo:         repo,
		Run:          []string{"sh", wrapper},
		Name:         "server",
		Original:     wrapper,
		ReadyRequest: "GET /",
		ReadyTimeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	binary := buildGeneratedFrontDoor(t, out.Dir)
	portFile := filepath.Join(t.TempDir(), "port")
	pidFile := filepath.Join(t.TempDir(), "pid")
	base, output, cmd := launchHTTPFrontDoor(t, binary,
		"GA_TEST_ORIGINAL_PORT_FILE="+portFile,
		"GA_TEST_ORIGINAL_PID_FILE="+pidFile)
	defer stopHTTPFrontDoor(t, cmd)

	rawPort, err := os.ReadFile(portFile)
	if err != nil {
		t.Fatalf("original did not publish its port: %v\n%s", err, output.String())
	}
	rawPID, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("original did not publish its pid: %v\n%s", err, output.String())
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(rawPID)))
	if err != nil {
		t.Fatal(err)
	}
	address := net.JoinHostPort("127.0.0.1", strings.TrimSpace(string(rawPort)))
	dial := func() error {
		conn, err := net.DialTimeout("tcp", address, 200*time.Millisecond)
		if err == nil {
			_ = conn.Close()
		}
		return err
	}
	if err := dial(); err != nil {
		t.Fatalf("original grandchild is not listening before stop: %v", err)
	}
	if _, _, from := httpTestGet(t, base+"/"); from != "original" {
		t.Fatalf("front door did not reach the original\n%s", output.String())
	}
	stopHTTPFrontDoor(t, cmd)
	deadline := time.Now().Add(3 * time.Second)
	for {
		err := dial()
		if err != nil {
			break
		}
		if time.Now().After(deadline) {
			if process, findErr := os.FindProcess(pid); findErr == nil {
				_ = process.Kill()
			}
			t.Fatalf("the original grandchild still listens on %s after the front door stopped\n%s", address, output.String())
		}
		time.Sleep(50 * time.Millisecond)
	}
}
