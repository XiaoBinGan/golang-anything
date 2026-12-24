package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/app"
)

func TestRunAppRecordWiresEffectsFlagsAndSavesConfig(t *testing.T) {
	repo := t.TempDir()
	err := runApp([]string{
		"record", repo,
		"--command", "true",
		"--effects", "http,smtp",
		"--effect-env", "HOOK=smtp-url",
		"--effect-response", "GET /ok=201 ok",
		"--db-dump", "printf db",
		"--dumped", "data/app.db",
	})
	if err != nil {
		t.Fatalf("app record: %v", err)
	}
	config, err := app.LoadConfig(repo)
	if err != nil {
		t.Fatal(err)
	}
	settings, err := config.EffectSettings()
	if err != nil {
		t.Fatal(err)
	}
	if settings == nil || !settings.HTTP || !settings.SMTP || !settings.SMTPParts || settings.Env["HOOK"] != "smtp-url" {
		t.Fatalf("saved effects = %#v", settings)
	}
	if settings.DBDump == nil || *settings.DBDump != "printf db" {
		t.Fatalf("saved db dump = %#v", settings.DBDump)
	}
	if len(settings.Dumped) != 1 || settings.Dumped[0] != "data/app.db" {
		t.Fatalf("saved dumped = %#v", settings.Dumped)
	}
	if len(settings.HTTPResponses) != 1 || settings.HTTPResponses[0].Path != "/ok" || settings.HTTPResponses[0].Status != 201 {
		t.Fatalf("saved responses = %#v", settings.HTTPResponses)
	}
	effectsPath := filepath.Join(app.CasesDir(repo), "no arguments.effects")
	if _, err := os.Stat(effectsPath); err != nil {
		t.Fatalf("effects file: %v", err)
	}
}

func TestRunAppRecordRefusesDumpedWithoutDatabaseDump(t *testing.T) {
	repo := t.TempDir()
	err := runApp([]string{"record", repo, "--command", "true", "--dumped", "data/app.db"})
	if err == nil || !strings.Contains(err.Error(), "--dumped") || !strings.Contains(err.Error(), "--db-dump") {
		t.Fatalf("app record error = %v", err)
	}
	config, loadErr := app.LoadConfig(repo)
	if loadErr != nil {
		t.Fatal(loadErr)
	}
	if config != nil {
		t.Fatalf("refused record saved config: %#v", config)
	}
}

func TestRunAppRecordNoDumpedClearsSavedSetting(t *testing.T) {
	repo := t.TempDir()
	if err := runApp([]string{"record", repo, "--command", "true", "--db-dump", "printf db", "--dumped", "data/app.db"}); err != nil {
		t.Fatalf("first record: %v", err)
	}
	if err := runApp([]string{"record", repo, "--command", "true", "--no-dumped"}); err != nil {
		t.Fatalf("second record: %v", err)
	}
	config, err := app.LoadConfig(repo)
	if err != nil {
		t.Fatal(err)
	}
	settings, err := config.EffectSettings()
	if err != nil {
		t.Fatal(err)
	}
	if settings == nil || len(settings.Dumped) != 0 || settings.DBDump == nil || *settings.DBDump != "printf db" {
		t.Fatalf("saved effects after --no-dumped = %#v", settings)
	}
}

func TestRunAppRecordRejectsConflictingDumpedFlags(t *testing.T) {
	err := runApp([]string{"record", t.TempDir(), "--command", "true", "--dumped", "data/app.db", "--no-dumped"})
	if err == nil || !strings.Contains(err.Error(), "cannot be used together") {
		t.Fatalf("app record error = %v", err)
	}
}
