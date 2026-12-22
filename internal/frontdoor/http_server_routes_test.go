package frontdoor

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func saveHTTPState(t *testing.T, state State) string {
	t.Helper()
	dir := t.TempDir()
	if state.Schema == "" {
		state.Schema = StateSchema
	}
	if state.Name == "" {
		state.Name = "srv"
	}
	if state.Commands == nil {
		state.Commands = []string{}
	}
	if state.Units == nil {
		state.Units = []WiredUnit{}
	}
	if err := saveStateDir(dir, state); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestServerDispatchesWiredHTTPRoutesAndFallsBack(t *testing.T) {
	journalPath := filepath.Join(t.TempDir(), "journal.jsonl")
	dir := saveHTTPState(t, State{
		Kind: AppHTTP,
		Units: []WiredUnit{{
			Name:     "api",
			Crate:    "api",
			Path:     "example.com/api",
			Commands: []string{},
			Routes:   []string{"GET /users/{id}", "POST /save"},
			Switch:   KillSwitch("api"),
		}},
	})
	env := helperEnvironment(os.Environ(), originalHelperFlag+"=1", "HELPER_MODE=server")
	server, err := StartServer(context.Background(), ServerOptions{
		FrontDoor:    dir,
		Command:      originalHelperCommand(""),
		Env:          env,
		Listen:       "127.0.0.1:0",
		ReadyRequest: "GET /ready",
		ReadyTimeout: 5 * time.Second,
		ProbeTimeout: time.Second,
		Drain:        time.Second,
		JournalPath:  journalPath,
		Routes: []HTTPRoute{
			{
				Route: Route{Method: "GET", Path: "/users/{id}"},
				Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(http.StatusAccepted)
					_, _ = io.WriteString(w, "user "+PathParams(r)["id"])
				}),
			},
			{
				Route: Route{Method: "POST", Path: "/save"},
				Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(http.StatusTeapot)
					_, _ = io.WriteString(w, "saved")
				}),
			},
		},
	})
	if err != nil {
		t.Fatalf("StartServer: %v", err)
	}
	closed := false
	defer func() {
		if !closed {
			_ = server.Close()
		}
	}()

	client := &http.Client{Timeout: 5 * time.Second}
	get := func(method, path string) (int, string) {
		t.Helper()
		request, err := http.NewRequest(method, "http://"+server.Addr()+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		response, err := client.Do(request)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		return response.StatusCode, string(body)
	}

	if status, body := get(http.MethodGet, "/users/42"); status != http.StatusAccepted || body != "user 42" {
		t.Fatalf("wired GET /users/42 = %d %q, want 202 user 42", status, body)
	}
	if status, body := get(http.MethodPost, "/save"); status != http.StatusTeapot || body != "saved" {
		t.Fatalf("wired POST /save = %d %q, want 418 saved", status, body)
	}
	if status, body := get(http.MethodGet, "/ready"); status != http.StatusOK || body != "ready" {
		t.Fatalf("unwired GET /ready = %d %q, want 200 ready from original", status, body)
	}
	if status, _ := get(http.MethodDelete, "/users/42"); status != http.StatusNotFound {
		t.Fatalf("unwired DELETE /users/42 = %d, want original's 404", status)
	}

	journal, err := os.ReadFile(journalPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(journal), `"path":"/ready"`) {
		t.Errorf("journal missing fallback /ready: %s", journal)
	}
	if strings.Contains(string(journal), `"method":"GET","path":"/users/42"`) || strings.Contains(string(journal), "/save") {
		t.Errorf("journal recorded wired routes: %s", journal)
	}

	t.Setenv(KillSwitch("api"), "original")
	if status, _ := get(http.MethodGet, "/users/42"); status != http.StatusNotFound {
		t.Fatalf("switched GET /users/42 = %d, want original's 404", status)
	}

	if err := server.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	closed = true
}

func TestServerRefusesHTTPRouteOptionsThatDoNotMatchState(t *testing.T) {
	handler := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	httpState := State{
		Kind: AppHTTP,
		Units: []WiredUnit{{
			Name: "api", Crate: "api", Path: "example.com/api",
			Commands: []string{}, Routes: []string{"GET /users/{id}"}, Switch: KillSwitch("api"),
		}},
	}
	for _, tc := range []struct {
		name   string
		state  State
		routes []HTTPRoute
		want   string
	}{
		{
			"only an unwired handler",
			httpState,
			[]HTTPRoute{{Route: Route{Method: "GET", Path: "/other"}, Handler: handler}},
			"not wired",
		},
		{
			"unregistered route",
			httpState,
			[]HTTPRoute{{Route: Route{Method: "GET", Path: "/users/{id}"}, Handler: handler}, {Route: Route{Method: "GET", Path: "/other"}, Handler: handler}},
			"not wired",
		},
		{
			"wrong unit",
			httpState,
			[]HTTPRoute{{Route: Route{Method: "GET", Path: "/users/{id}"}, Handler: handler, Unit: "other"}},
			"wired to api",
		},
		{
			"nil handler",
			httpState,
			[]HTTPRoute{{Route: Route{Method: "GET", Path: "/users/{id}"}}},
			"no handler",
		},
		{
			"cli state with routes",
			State{Kind: AppCLI},
			[]HTTPRoute{{Route: Route{Method: "GET", Path: "/x"}, Handler: handler}},
			"HTTP routes apply only",
		},
		{
			"http state without wired routes",
			State{Kind: AppHTTP},
			[]HTTPRoute{{Route: Route{Method: "GET", Path: "/x"}, Handler: handler}},
			"no wired routes",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := saveHTTPState(t, tc.state)
			_, err := StartServer(context.Background(), ServerOptions{
				FrontDoor: dir,
				Command:   []string{"original-must-not-start"},
				Routes:    tc.routes,
			})
			if tc.want == "" {
				if err != nil {
					t.Fatalf("StartServer with the missing route should fail for a wired state, got %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("StartServer error = %v, want %q", err, tc.want)
			}
		})
	}

	// A state with two wired routes and only one handler must not start the original.
	two := httpState
	two.Units = append([]WiredUnit{}, httpState.Units...)
	two.Units[0].Routes = []string{"GET /users/{id}", "POST /save"}
	dir := saveHTTPState(t, two)
	_, err := StartServer(context.Background(), ServerOptions{
		FrontDoor: dir,
		Command:   []string{"original-must-not-start"},
		Routes:    []HTTPRoute{{Route: Route{Method: "GET", Path: "/users/{id}"}, Handler: handler}},
	})
	if err == nil || !strings.Contains(err.Error(), "without a handler") {
		t.Fatalf("partial handler error = %v, want missing handler error", err)
	}
}
