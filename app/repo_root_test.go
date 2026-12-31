package app

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMain puts the tests in the repository root so relative fixture paths and repository walks
// mean the same thing they did before the application source moved under app/.
func TestMain(m *testing.M) {
	if wd, err := os.Getwd(); err == nil && filepath.Base(wd) == "app" {
		if _, err := os.Stat(filepath.Join("..", "go.mod")); err == nil {
			if err := os.Chdir(".."); err != nil {
				panic(err)
			}
		}
	}
	os.Exit(m.Run())
}
