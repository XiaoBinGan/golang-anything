package recording

import (
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"unicode/utf8"

	"github.com/XiaoBinGan/golang-anything/internal/ts"
)

const dateParsingRisk = "date-parsing"

// LocalTimeReads returns the places where the unit, or a file it imports, reads or sets a date
// in the machine's time zone, as file:line relative to the repository root. The local Date
// getters and setters, new Date(y, m, ...), Date.parse and new Date(string) are the reads the
// TS/JS scan counts as DateParsing. Other languages count local time with the clock, so this
// returns no places for them.
func LocalTimeReads(manifest VerifyManifest) []string {
	if manifest.Language != "" && manifest.Language != LangTS {
		return nil
	}
	files, found, err := manifestUnitFiles(manifest)
	if err != nil || !found {
		return nil
	}
	realRoot := realPath(manifest.Root)
	files = ImportedClosure(manifest.Root, files, LangTS)
	sort.Strings(files)
	var reads []string
	for _, file := range files {
		path := file
		if !filepath.IsAbs(path) {
			path = filepath.Join(realRoot, filepath.FromSlash(path))
		}
		raw, err := originalBytes(path)
		if err != nil || !utf8.Valid(raw) {
			continue
		}
		facts := ts.Scan(path, string(raw))
		lines := facts.Risks[dateParsingRisk]
		if len(lines) == 0 {
			continue
		}
		sort.Slice(lines, func(i, j int) bool { return lines[i] < lines[j] })
		relative, err := filepath.Rel(realRoot, path)
		if err != nil {
			relative = path
		}
		key := DigestKey(relative)
		for i, line := range lines {
			// The scan lists a line once per read on it: `new Date(s).getHours()` is two.
			if i > 0 && line == lines[i-1] {
				continue
			}
			reads = append(reads, key+":"+strconv.FormatUint(uint64(line), 10))
		}
	}
	return reads
}

// OneZoneNote is the note gate adds for a unit that reads local time: every recorded case ran
// in the one zone record saved, so a port that ignores the zone matches them all. The second
// result is false when the unit reads no local time.
func OneZoneNote(crateDir string, manifest VerifyManifest) (string, bool) {
	reads := LocalTimeReads(manifest)
	if len(reads) == 0 {
		return "", false
	}
	zone := "a zone the recording does not name"
	if saved, ok := readRecordedFrom(crateDir); ok {
		if raw, present := saved["time_zone"]; present && raw != nil {
			if recorded, ok := raw.(map[string]any); ok {
				zone = describeZone(recorded)
			} else {
				zone = describeZone(map[string]any{})
			}
		}
	}
	more := ""
	if len(reads) > 1 {
		more = fmt.Sprintf(" and %d more", len(reads)-1)
	}
	return fmt.Sprintf(
		"the unit reads local time (%s%s) and every recorded case ran in one time zone (%s), "+
			"so a port that ignores the zone matches them all. Record and diff it with `TZ` "+
			"set to other zones too: one with summer time and an offset that is not whole hours "+
			"(`America/St_Johns`) and one where midnight falls in a gap (`America/Santiago`), "+
			"with inputs at their changes of offset",
		reads[0], more, zone,
	), true
}
