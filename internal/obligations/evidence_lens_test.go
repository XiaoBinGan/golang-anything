package obligations

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func evidenceLensTestLedger() Ledger {
	return Ledger{
		Families: []FamilyReport{
			{Family: FamilyCommand, Completeness: Enumerated},
			{Family: FamilyFlag, Completeness: Enumerated},
			{Family: FamilyRoute, Completeness: Enumerated},
		},
		Obligations: []Obligation{
			{ID: "command:a#serve", Family: FamilyCommand, Name: "serve", Site: "cli.ts:1"},
			{ID: "flag:a#--port", Family: FamilyFlag, Name: "--port", Site: "cli.ts:2"},
			{ID: "route:a#GET /a", Family: FamilyRoute, Name: "GET /a", Site: "srv.ts:3"},
		},
	}
}

func evidenceLensTestReaders() evidenceSourceCaseReaders {
	return evidenceSourceCaseReaders{
		CLI: func(name, text string) (evidenceRecordedCase, error) {
			if text == "broken" {
				return evidenceRecordedCase{}, errors.New("broken case")
			}
			recorded := evidenceRecordedCase{
				Name:   name,
				Args:   []string{"serve", "--port", "0"},
				Status: evidenceRecordedStatus{kind: evidenceStatusCode, code: 0},
			}
			switch text {
			case "skipped":
				recorded.Status = evidenceRecordedStatus{kind: evidenceStatusSkipped}
			case "stdin":
				recorded.Stdin = evidenceRecordedStdin{kind: evidenceRecordedStdinFile, file: "stdin.txt"}
			}
			return recorded, nil
		},
		HTTP: func(name, text string) (evidenceRecordedRequest, error) {
			return evidenceRecordedRequest{
				Name:     name,
				Method:   "GET",
				Path:     "/a",
				FullPath: "/a",
				Status:   200,
			}, nil
		},
	}
}

func TestEvidenceLoadLensReadsSourcesAndAnswersRecordedQueries(t *testing.T) {
	root := evidenceTestRoot(t)
	evidenceWriteTestFile(t, filepath.Join(root, "rust", "app-cases", "ok.toml"), "ok")
	evidenceWriteTestFile(t, filepath.Join(root, "rust", "app-cases", "stdin.toml"), "stdin")
	evidenceWriteTestFile(t, filepath.Join(root, "rust", "app-cases", "skipped.toml"), "skipped")
	evidenceWriteTestFile(t, filepath.Join(root, "rust", "app-cases", "stdin.txt"), "abc")
	evidenceWriteTestFile(t, filepath.Join(root, "rust", "app-cases", "http", "h.toml"), "h")

	lens, err := evidenceLoadLens(root, evidenceLensTestLedger(), evidenceLensTestReaders())
	if err != nil {
		t.Fatalf("load lens: %v", err)
	}
	if lens.root != root {
		t.Fatalf("root = %q, want %q", lens.root, root)
	}
	if len(lens.sources.CLI) != 3 || len(lens.sources.HTTP) != 1 {
		t.Fatalf("sources = %#v", lens.sources)
	}
	if !reflect.DeepEqual(lens.sources.skipped(), []string{"cli:skipped"}) {
		t.Fatalf("skipped = %v", lens.sources.skipped())
	}

	args := []string{"serve", "--port", "0"}
	if !lens.cliRecorded(args, nil) {
		t.Fatal("recorded CLI case with matching args not found")
	}
	if lens.cliRecorded([]string{"serve", "--port", "1"}, nil) {
		t.Fatal("recorded CLI case matched different args")
	}
	stdin := evidenceDigestOf([]byte("abc"))
	if !lens.cliRecorded(args, &stdin) {
		t.Fatal("recorded CLI case with matching stdin digest not found")
	}
	wrong := evidenceDigestOf([]byte("abd"))
	if lens.cliRecorded(args, &wrong) {
		t.Fatal("recorded CLI case matched different stdin digest")
	}

	if !lens.httpRecorded("GET", "/a", nil) {
		t.Fatal("recorded HTTP case with matching request not found")
	}
	if lens.httpRecorded("GET", "/a?x=1", nil) {
		t.Fatal("recorded HTTP case matched a different full path")
	}
	if lens.httpRecorded("POST", "/a", nil) {
		t.Fatal("recorded HTTP case matched a different method")
	}
	body := evidenceDigestOf([]byte("x"))
	if lens.httpRecorded("GET", "/a", &body) {
		t.Fatal("recorded HTTP case with no body matched a wanted digest")
	}
}

func TestEvidenceLoadLensExplainsLinesNoCaseRecords(t *testing.T) {
	root := evidenceTestRoot(t)
	evidenceWriteTestFile(t, filepath.Join(root, "rust", "app-cases", "ok.toml"), "ok")
	lens, err := evidenceLoadLens(root, evidenceLensTestLedger(), evidenceLensTestReaders())
	if err != nil {
		t.Fatalf("load lens: %v", err)
	}
	if err := lens.cliExplained([]string{"serve", "--port", "1"}); err != nil {
		t.Fatalf("explained CLI line = %v", err)
	}
	if err := lens.cliExplained([]string{"serve", "--unknown"}); err == nil {
		t.Fatal("undeclared flag was explained")
	}
	route, err := lens.httpExplained("GET", "/a?x=1")
	if err != nil || route != "route:a#GET /a" {
		t.Fatalf("explained HTTP = %q, %v", route, err)
	}
	if _, err := lens.httpExplained("GET", "/b"); err == nil {
		t.Fatalf("unexplained HTTP = %v", err)
	}
}

func TestEvidenceLoadLensRefusesMissingRootAndBrokenCase(t *testing.T) {
	root := evidenceTestRoot(t)
	missing := filepath.Join(root, "missing")
	if _, err := evidenceLoadLens(missing, evidenceLensTestLedger(), evidenceLensTestReaders()); err == nil ||
		!strings.Contains(err.Error(), "finding "+missing) {
		t.Fatalf("missing root error = %v", err)
	}
	evidenceWriteTestFile(t, filepath.Join(root, "rust", "app-cases", "broken.toml"), "broken")
	if _, err := evidenceLoadLens(root, evidenceLensTestLedger(), evidenceLensTestReaders()); err == nil ||
		!strings.Contains(err.Error(), "reading rust/app-cases/broken.toml: broken case") {
		t.Fatalf("broken case error = %v", err)
	}
}

func TestEvidenceLoadLensFollowsASymlinkedRoot(t *testing.T) {
	root := evidenceTestRoot(t)
	evidenceWriteTestFile(t, filepath.Join(root, "rust", "app-cases", "ok.toml"), "ok")
	link := filepath.Join(evidenceTestRoot(t), "link")
	if err := os.Symlink(root, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	lens, err := evidenceLoadLens(link, evidenceLensTestLedger(), evidenceLensTestReaders())
	if err != nil {
		t.Fatalf("load through link: %v", err)
	}
	if lens.root != root {
		t.Fatalf("canonical root = %q, want %q", lens.root, root)
	}
}
