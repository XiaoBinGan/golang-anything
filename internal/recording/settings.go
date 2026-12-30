package recording

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/pin"
)

// Settings keeps the files `record --float-tolerance`, `--ignore-key-order` and `--pin-clock`
// change as they were before, so a failed record can put the old recording's settings back.
type Settings struct {
	files []savedSetting
}

type savedSetting struct {
	path  string
	bytes []byte
	had   bool
}

// cliManifestFile is the manifest the Go CLI reads and updates. ManifestFile is the upstream
// name an older or upstream-shaped crate uses; both are kept when present so a failed record
// cannot leave the comparison settings it changed in either manifest.
const cliManifestFile = "golang-anything.json"

// SaveSettings reads the manifest and pin files. A file that is not there is remembered as
// absent so PutBack removes it; any other read error refuses the snapshot with its path.
func SaveSettings(crateDir string) (*Settings, error) {
	settings := &Settings{}
	for _, name := range []string{cliManifestFile, ManifestFile, pin.File, pin.Helper} {
		path := filepath.Join(crateDir, filepath.FromSlash(name))
		bytes, err := os.ReadFile(path)
		switch {
		case err == nil:
			settings.files = append(settings.files, savedSetting{path: path, bytes: bytes, had: true})
		case os.IsNotExist(err):
			settings.files = append(settings.files, savedSetting{path: path})
		default:
			return nil, fmt.Errorf("cannot read %s: %w", path, err)
		}
	}
	return settings, nil
}

// PutBack restores every saved file and removes the ones that were absent. A file that cannot
// be put back is reported; the remaining files are still tried.
func (s *Settings) PutBack() error {
	var failed []string
	for _, file := range s.files {
		var err error
		if file.had {
			if parent := filepath.Dir(file.path); parent != "" {
				if mkErr := os.MkdirAll(parent, 0o755); mkErr != nil {
					err = mkErr
				}
			}
			if err == nil {
				err = writeWholeFile(file.path, file.bytes)
			}
		} else if removeErr := os.Remove(file.path); removeErr != nil && !os.IsNotExist(removeErr) {
			err = removeErr
		}
		if err != nil {
			failed = append(failed, fmt.Sprintf("%s (%v)", file.path, err))
		}
	}
	if len(failed) == 0 {
		return nil
	}
	return fmt.Errorf(
		"the settings this run changed were not put back, restore them by hand: %s",
		strings.Join(failed, ", "),
	)
}

// PutBackAfter restores the settings and returns err unchanged when they were restored. A
// failed restore is prefixed to err, so the original failure is not lost.
func (s *Settings) PutBackAfter(err error) error {
	if restore := s.PutBack(); restore != nil {
		return fmt.Errorf("%v: %w", restore, err)
	}
	return err
}
