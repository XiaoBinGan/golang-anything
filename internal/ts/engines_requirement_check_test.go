package ts

import (
	"path/filepath"
	"testing"
)

func TestCheckRequirementsClassifiesMetMissedAndUnreadable(t *testing.T) {
	root := t.TempDir()
	engineFile(t, filepath.Join(root, "package.json"), `{"engines":{"node":">= 24.16.0"}}`)
	engineFile(t, filepath.Join(root, ".nvmrc"), "24\n")
	engineFile(t, filepath.Join(root, ".tool-versions"), "nodejs 22.1.0 24.1.0\n")

	results := CheckRequirements(root, "v24.1.0")
	if len(results) != 3 {
		t.Fatalf("results = %+v, want 3 requirements", results)
	}
	got := map[string]RequirementStatus{}
	for _, result := range results {
		got[result.Source] = result.Status
	}
	if got["engines.node"] != RequirementMissed {
		t.Errorf("engines.node status = %q, want missed", got["engines.node"])
	}
	if got[".nvmrc"] != RequirementMet {
		t.Errorf(".nvmrc status = %q, want met", got[".nvmrc"])
	}
	if got[".tool-versions"] != RequirementMet {
		t.Errorf(".tool-versions status = %q, want met through its fallback", got[".tool-versions"])
	}
	if results[0].File != filepath.Join(root, "package.json") || results[0].Spec != ">= 24.16.0" {
		t.Errorf("first result lost provenance: %+v", results[0])
	}

	unreadable := CheckRequirements(root, "not a version")
	if len(unreadable) != 3 {
		t.Fatalf("unreadable results = %+v, want 3", unreadable)
	}
	for _, result := range unreadable {
		if result.Status != RequirementUnreadable {
			t.Errorf("%s with an unreadable runtime = %q, want unreadable", result.Source, result.Status)
		}
	}

	engineFile(t, filepath.Join(root, ".nvmrc"), "lts/iron\n")
	alias := CheckRequirements(root, "v24.16.0")
	var aliasStatus RequirementStatus
	for _, result := range alias {
		if result.Source == ".nvmrc" {
			aliasStatus = result.Status
		}
	}
	if aliasStatus != RequirementUnreadable {
		t.Errorf("lts/iron status = %q, want unreadable", aliasStatus)
	}
}

func TestCheckRequirementsUsesNearestPinAndSkipsEmptyProjects(t *testing.T) {
	if got := CheckRequirements(t.TempDir(), "v24.16.0"); got != nil {
		t.Fatalf("no requirements = %+v, want nil", got)
	}

	root := t.TempDir()
	inner := filepath.Join(root, "packages", "a")
	engineFile(t, filepath.Join(root, "package.json"), `{"engines":{"node":"22"}}`)
	engineFile(t, filepath.Join(inner, "package.json"), `{"engines":{"node":"24"}}`)
	results := CheckRequirements(inner, "v24.16.0")
	if len(results) != 1 || results[0].Spec != "24" || results[0].Status != RequirementMet {
		t.Fatalf("nearest requirement = %+v, want inner 24 met", results)
	}
	if results[0].File != filepath.Join(inner, "package.json") {
		t.Errorf("file = %q, want inner package.json", results[0].File)
	}
}

func TestCheckRequirementsToolVersionsSystemAndAliasFallbacks(t *testing.T) {
	root := t.TempDir()
	engineFile(t, filepath.Join(root, ".tool-versions"), "nodejs 22.1.0 system\n")
	results := CheckRequirements(root, "v20.1.0")
	if len(results) != 1 || results[0].Status != RequirementMet {
		t.Fatalf("system fallback = %+v, want met", results)
	}

	engineFile(t, filepath.Join(root, ".tool-versions"), "nodejs 22.1.0 ref:main\n")
	results = CheckRequirements(root, "v20.1.0")
	if len(results) != 1 || results[0].Status != RequirementUnreadable {
		t.Fatalf("unknown fallback = %+v, want unreadable", results)
	}
}
