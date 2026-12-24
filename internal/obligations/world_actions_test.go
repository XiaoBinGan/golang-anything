package obligations

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWaiveWritesADRBeforeDecisionAndLiftsOnlyThatID(t *testing.T) {
	root := t.TempDir()
	writeEvidenceFixture(t, root, "script.py", "print('x')\n")
	writeEvidenceFixture(t, root, SourceFile, "lang = \"python\"\nentry = [\"script.py\"]\ncommands = [\"serve\"]\n")
	ledger, err := Build(root)
	if err != nil {
		t.Fatal(err)
	}
	id := "command:script.py#serve"
	found := false
	for _, o := range ledger.Obligations {
		if o.ID == id {
			found = true
		}
	}
	if !found {
		t.Fatalf("fixture has no %s: %+v", id, ledger.Obligations)
	}
	done, err := WaiveObligations(root, []string{id}, "the command is a thin wrapper over the library")
	if err != nil {
		t.Fatal(err)
	}
	if len(done.Items) != 1 || done.Items[0] != id || done.ADR == "" {
		t.Fatalf("waive = %+v", done)
	}
	adr, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(ADRFile)))
	if err != nil || !strings.Contains(string(adr), "## "+done.ADR+": Waive 1 obligation") || !strings.Contains(string(adr), "`"+id+"`") {
		t.Fatalf("ADR = %s, %v", adr, err)
	}
	decisions, err := ReadDecisions(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(decisions.Waives) != 1 || decisions.Waives[0].ADR != done.ADR || len(decisions.Waives[0].Items) != 1 || decisions.Waives[0].Items[0] != id {
		t.Fatalf("decisions = %+v", decisions.Waives)
	}
	standing, err := StandingFor(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(standing.Waived) != 1 || standing.Waived[0].ID != id || standing.Waived[0].ADR != done.ADR {
		t.Fatalf("standing waived = %+v", standing.Waived)
	}
	// A second waive of the same id refuses and writes no second ADR entry.
	before, _ := os.ReadFile(filepath.Join(root, filepath.FromSlash(ADRFile)))
	if _, err := WaiveObligations(root, []string{id}, "again"); err == nil {
		t.Fatal("second waive was accepted")
	}
	after, _ := os.ReadFile(filepath.Join(root, filepath.FromSlash(ADRFile)))
	if string(before) != string(after) {
		t.Fatal("a refused waive changed the ADR journal")
	}
}

func TestAttestWritesStateFingerprintAndCheckRefusesEmptyFolder(t *testing.T) {
	root := t.TempDir()
	writeEvidenceFixture(t, root, "script.py", "print('x')\n")
	writeEvidenceFixture(t, root, SourceFile, "lang = \"python\"\nentry = [\"script.py\"]\ncommands = [\"serve\"]\n")
	done, err := AttestObligations(root, []Family{FamilyCommand}, "the dispatch table is generated at build time")
	if err != nil {
		t.Fatal(err)
	}
	if done.ADR == "" || len(done.Families) != 1 || done.Families[0] != FamilyCommand {
		t.Fatalf("attest = %+v", done)
	}
	decisions, err := ReadDecisions(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(decisions.Attests) != 1 || decisions.Attests[0].Family != FamilyCommand || decisions.Attests[0].Fingerprint == "" {
		t.Fatalf("attestations = %+v", decisions.Attests)
	}
	if _, err := AttestObligations(root, []Family{FamilyCommand}, "again"); err == nil {
		t.Fatal("a stale-identical attestation was accepted twice")
	}
	empty := t.TempDir()
	if _, err := CheckFor(empty); err == nil || !strings.Contains(err.Error(), "nothing to check") {
		t.Fatalf("empty check error = %v", err)
	}
}

func TestRunFallbacksReportsStoresAndWritesInputs(t *testing.T) {
	root := t.TempDir()
	writeEvidenceFixture(t, root, "script.py", "print('x')\n")
	writeEvidenceFixture(t, root, "go-app/golang-anything.json", `{"kind":"cli"}`)
	journal := filepath.Join(t.TempDir(), "journal.jsonl")
	lines := "{\"v\":1,\"kind\":\"cli\",\"args\":[\"not-a-command\",\"--x\"],\"status\":0}\n" +
		"{\"v\":1,\"kind\":\"cli\",\"args\":[\"another\"],\"status\":2}\n"
	if err := os.WriteFile(journal, []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}
	inputs := filepath.Join(t.TempDir(), "inputs.jsonl")
	report, err := RunFallbacks(root, []string{journal}, true, inputs)
	if err != nil {
		t.Fatal(err)
	}
	if report.Schema != FallbacksSchema || report.Kind != "cli" || report.Lines != 2 || report.Distinct != 2 {
		t.Fatalf("report = %+v", report)
	}
	if report.Refused != 1 || len(report.Outside) != 1 || report.Outside[0].Entry != "not-a-command --x" {
		t.Fatalf("classes = refused %d outside %+v", report.Refused, report.Outside)
	}
	if report.Stored == nil || report.Stored.Added != 1 || report.Inputs == nil || report.Inputs.Written != 1 {
		t.Fatalf("write results = stored %+v inputs %+v", report.Stored, report.Inputs)
	}
	stored, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(FallbackStoredFile)))
	if err != nil || !strings.Contains(string(stored), "not-a-command") {
		t.Fatalf("stored = %s, %v", stored, err)
	}
	raw, err := os.ReadFile(inputs)
	if err != nil || !strings.Contains(string(raw), `"name":"fallback-`) {
		t.Fatalf("inputs = %s, %v", raw, err)
	}
	// The same journal judges the stored entry as blocking until it is waived or recorded.
	world, err := loadStandingWorld(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(world.Fallbacks) != 1 || !world.Fallbacks[0].Blocks() {
		t.Fatalf("world fallbacks = %+v", world.Fallbacks)
	}
}
