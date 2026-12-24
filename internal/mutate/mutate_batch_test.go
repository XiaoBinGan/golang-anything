package mutate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const mutationBatchPort = `package port

func double(n int) int { return 2 * n }

var Registry = map[string]func([]any) any{
	"double": func(args []any) any {
		n, _ := args[0].(float64)
		return float64(double(int(n)))
	},
}

type DoubleIndex struct{}

func (DoubleIndex) Run(items []any) []any {
	out := make([]any, len(items))
	for i, item := range items {
		if n, ok := item.(float64); ok {
			out[i] = n * 2
		}
	}
	return out
}
`

const mutationBatchDriver = `package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	port "example.com/mut"
)

func main() {
	in, err := os.Open(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer in.Close()
	out, err := os.Create(os.Args[2])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer out.Close()
	scan := bufio.NewScanner(in)
	scan.Buffer(make([]byte, 1<<20), 1<<20)
	enc := json.NewEncoder(out)
	for scan.Scan() {
		line := strings.TrimSpace(scan.Text())
		if line == "" {
			continue
		}
		var c struct {
			Fn   string ` + "`json:\"fn\"`" + `
			Args []any  ` + "`json:\"args\"`" + `
		}
		if err := json.Unmarshal([]byte(line), &c); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fn, ok := port.Registry[c.Fn]
		if !ok {
			_ = enc.Encode(map[string]any{"fn": c.Fn, "args": c.Args, "error": "not ported: " + c.Fn})
			continue
		}
		_ = enc.Encode(map[string]any{"fn": c.Fn, "args": c.Args, "ok": fn(c.Args)})
	}
	if err := scan.Err(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
`

// mutationBatchCrate builds a minimal crate with one recorded function and a
// custom DoubleIndex. The ordinary diff passes for the port function; the
// custom index has its own copy of the arithmetic, so a mutation can be
// invisible to diff while the batch replay detects it.
func mutationBatchCrate(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "crate")
	files := map[string]string{
		"go.mod": "module example.com/mut\n\ngo 1.24\n",
		"golang-anything.json": `{
  "schema": "golang-anything/port@1",
  "crate": "example.com/mut",
  "exports": [{"name": "double", "params": ["number"]}],
  "batches": [{"function": "double", "param": "values"}]
}`,
		"cases.jsonl":          `{"fn":"double","args":[2],"ok":4}` + "\n" + `{"fn":"double","args":[3],"ok":6}` + "\n",
		"answer.go":            "package port\n",
		"port.go":              mutationBatchPort,
		"cmd/godriver/main.go": mutationBatchDriver,
	}
	for name, body := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestMutationReplaysCustomBatchIndexes(t *testing.T) {
	dir := mutationBatchCrate(t)
	variants := t.TempDir()
	baseline := filepath.Join(variants, "baseline.go")
	mutated := filepath.Join(variants, "index-mutation.go")
	if err := os.WriteFile(baseline, []byte(mutationBatchPort), 0o644); err != nil {
		t.Fatal(err)
	}
	indexMutant := strings.Replace(mutationBatchPort, "out[i] = n * 2", "out[i] = n * 3", 1)
	if indexMutant == mutationBatchPort {
		t.Fatal("fixture did not contain the index's arithmetic to mutate")
	}
	if err := os.WriteFile(mutated, []byte(indexMutant), 0o644); err != nil {
		t.Fatal(err)
	}

	results, err := Run(dir, 1, []string{baseline, mutated})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("results = %#v, want two", results)
	}
	// Positive control: the unchanged port and index replay cleanly, so the
	// mutation is reported as surviving rather than as a replay failure.
	if results[0].Error != "" || results[0].Killed {
		t.Fatalf("baseline result = %#v, want an unbroken surviving trial", results[0])
	}
	// Negative control: diff still passes (the port function is unchanged),
	// but the custom index replay must reject the trial. Without the wiring
	// this mutant would silently survive with no error.
	if results[1].Killed {
		t.Fatalf("index-only mutation was reported killed by diff: %#v", results[1])
	}
	if results[1].Error != "custom batch replay failed or left out recorded calls" {
		t.Fatalf("index-only mutation error = %q, want the replay failure", results[1].Error)
	}
}
