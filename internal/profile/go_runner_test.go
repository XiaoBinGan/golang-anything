package profile

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGoTestWorkloadRecognition(t *testing.T) {
	tests := []struct {
		name    string
		command []string
		want    bool
		wantErr bool
	}{
		{name: "test", command: []string{"go", "test", "./..."}, want: true},
		{name: "absolute go", command: []string{"/usr/local/go/bin/go", "test"}, want: true},
		{name: "build is not profiled", command: []string{"go", "build", "./..."}, want: true, wantErr: true},
		{name: "bare go", command: []string{"go"}, want: true, wantErr: true},
		{name: "other program", command: []string{"node", "test"}, want: false},
		{name: "test as an argument", command: []string{"python3", "go", "test"}, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := goTestWorkload(tt.command)
			if got != tt.want {
				t.Errorf("goTestWorkload(%q) = %v, want %v", tt.command, got, tt.want)
			}
			if (err != nil) != tt.wantErr {
				t.Fatalf("goTestWorkload(%q) error = %v, wantErr %v", tt.command, err, tt.wantErr)
			}
			if err != nil && !strings.Contains(err.Error(), "profile a benchmark or test") {
				t.Errorf("unhelpful error: %v", err)
			}
		})
	}
}

func TestRunRejectsGoWithoutTestBeforeInvokingNode(t *testing.T) {
	_, err := Run(Options{Repo: t.TempDir(), Command: []string{"go", "build", "./..."}})
	if err == nil {
		t.Fatal("profiling `go build` must be rejected")
	}
	if !strings.Contains(err.Error(), "profile a benchmark or test") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRunProfilesLiveGoTestWorkload(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not on PATH")
	}
	repo, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/profiled\n\ngo 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	source := `package profiled

import (
	"runtime"
	"testing"
	"time"
)

var burnSink uint64

//go:noinline
func burnFor(d time.Duration) uint64 {
	deadline := time.Now().Add(d)
	x := uint64(1)
	for time.Now().Before(deadline) {
		for i := 0; i < 10000; i++ {
			x = x*6364136223846793005 + 1442695040888963407
		}
	}
	return x
}

func TestBurn(t *testing.T) {
	burnSink = burnFor(400 * time.Millisecond)
	runtime.KeepAlive(burnSink)
}
`
	if err := os.WriteFile(filepath.Join(repo, "workload_test.go"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	command := []string{"go", "test", "-run", "^TestBurn$", "."}
	rep, err := Run(Options{Repo: repo, Command: command, Timeout: 2 * time.Minute, Top: 20})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Pprof == nil {
		t.Fatalf("live Go profile should describe its pprof samples: %+v", rep)
	}
	if rep.Pprof.SampleType != "cpu/nanoseconds" || rep.TotalMS <= 0 || rep.Samples == 0 {
		t.Errorf("unexpected pprof summary: %+v total_ms=%v samples=%d", rep.Pprof, rep.TotalMS, rep.Samples)
	}
	if filepath.Base(rep.Written) != "cpu.pprof" {
		t.Errorf("profile path = %q", rep.Written)
	}
	if _, err := os.Stat(rep.Written); err != nil {
		t.Errorf("kept profile is missing: %v", err)
	}
	var found *Hot
	for i := range rep.Hot {
		if rep.Hot[i].Function == "burnFor" {
			found = &rep.Hot[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("hot rows do not include the busy Go function: %+v", rep.Hot)
	}
	if found.File != "workload_test.go" || found.TotalMS <= 0 || found.SelfMS <= 0 {
		t.Errorf("busy function was not mapped to its source and time: %+v", *found)
	}
	if len(rep.Command) != len(command) || rep.Command[0] != "go" || rep.Command[1] != "test" {
		t.Errorf("report should keep the original workload command: %q", rep.Command)
	}
}
