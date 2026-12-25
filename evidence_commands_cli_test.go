package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEvidenceCommandsExposeInputAuditAndClassGraphs(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"golang-anything.json": `{"unit":"src/a.ts","exports":[{"name":"f","params":[{"name":"x","type":"number"}]}],"classes":[{"name":"Counter","methods":[{"name":"inc"},{"name":"get"}]}]}`,
		"cases.jsonl": `{"fn":"f","args":[1],"ok":2}` + "\n" +
			`{"class":"Counter","ctor":[0],"calls":[{"method":"inc","args":[1]},{"method":"get","args":[]}],"results":[{"ok":null},{"ok":1},{"ok":1}]}` + "\n",
		"coverage.json": `{"covered":1,"total":1,"percent":100,"measured":true}`,
		"port.go":       "package port\nfunc F(x int) int { return x * 2 }\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	out, errOut := runWith(t, "coverage", dir, "--json")
	if strings.TrimSpace(errOut) != "" {
		t.Fatalf("coverage stderr = %q", errOut)
	}
	var coverageOut struct {
		InputAudit *struct {
			Cases     int `json:"cases"`
			Functions []struct {
				Name       string `json:"name"`
				Parameters []any  `json:"parameters"`
			} `json:"functions"`
			Findings []map[string]any `json:"findings"`
		} `json:"input_audit"`
	}
	if err := json.Unmarshal([]byte(out), &coverageOut); err != nil {
		t.Fatalf("coverage JSON = %q: %v", out, err)
	}
	if coverageOut.InputAudit == nil || coverageOut.InputAudit.Cases != 2 || len(coverageOut.InputAudit.Functions) != 1 {
		t.Fatalf("coverage input audit = %+v", coverageOut.InputAudit)
	}

	out, errOut = runWith(t, "explore", "--classes", "--json", dir)
	if strings.TrimSpace(errOut) != "" {
		t.Fatalf("explore stderr = %q", errOut)
	}
	var graphs []struct {
		Class    string `json:"class"`
		States   []any  `json:"states"`
		Deepest  int    `json:"deepest"`
		ClassOut struct {
			Method string `json:"method"`
		} `json:"-"`
	}
	if err := json.Unmarshal([]byte(out), &graphs); err != nil {
		t.Fatalf("explore JSON = %q: %v", out, err)
	}
	if len(graphs) != 1 || graphs[0].Class != "Counter" || len(graphs[0].States) != 3 || graphs[0].Deepest != 2 {
		t.Fatalf("class graphs = %+v", graphs)
	}
	out, _ = runWith(t, "explore", "--classes", dir)
	if !strings.Contains(out, "inc[1] -> get[]") {
		t.Fatalf("explore text has no shortest sequence: %q", out)
	}

	out, errOut = runWith(t, "confidence", "--json", dir)
	if strings.TrimSpace(errOut) != "" {
		t.Fatalf("confidence stderr = %q", errOut)
	}
	var confidenceOut struct {
		Assessment string         `json:"assessment"`
		Replay     map[string]any `json:"replay"`
		Gate       map[string]any `json:"gate"`
		Mutation   map[string]any `json:"mutation"`
	}
	if err := json.Unmarshal([]byte(out), &confidenceOut); err != nil {
		t.Fatalf("confidence JSON = %q: %v", out, err)
	}
	if confidenceOut.Replay["status"] != "absent" || confidenceOut.Gate["status"] != "absent" || confidenceOut.Mutation["status"] != "absent" {
		t.Fatalf("confidence evidence = %+v", confidenceOut)
	}

	out, errOut = runWith(t, "next", "--json", dir)
	if strings.TrimSpace(errOut) != "" {
		t.Fatalf("next stderr = %q", errOut)
	}
	var nextOut map[string]any
	if err := json.Unmarshal([]byte(out), &nextOut); err != nil {
		t.Fatalf("next JSON = %q: %v", out, err)
	}
	if command, _ := nextOut["command"].(string); !strings.HasPrefix(command, "gate") {
		t.Fatalf("next = %+v, want gate", nextOut)
	}
}
