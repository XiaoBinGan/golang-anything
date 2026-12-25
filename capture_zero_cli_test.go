package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunAppCaptureRejectsExplicitZeroLimits(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"requests", []string{"--requests", "0"}, "--requests must be at least 1"},
		{"timeout", []string{"--timeout", "0"}, "--timeout must be at least 1 second"},
		{"traps without cases", []string{"--traps"}, "--traps records probe fixtures and needs --save-cases"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "capture")
			args := []string{"capture", "--upstream", "127.0.0.1:3000", "--out", out}
			args = append(args, tc.args...)
			err := runApp(args)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("app capture error = %v, want %q", err, tc.want)
			}
			if _, statErr := os.Stat(out); !os.IsNotExist(statErr) {
				t.Fatalf("capture directory was created for invalid flags: %v", statErr)
			}
		})
	}
}
