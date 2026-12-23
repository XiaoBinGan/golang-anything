package recording

import (
	"fmt"
	"os"
	"runtime"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/pin"
)

const localtimePath = "/etc/localtime"

// TimeZone reports what decides the time zone of the original and the port when this process
// starts them: TZ exactly as the environment holds it (nil when unset, "" when set and empty),
// UTC for a crate whose clock is pinned, and, where TZ is unset, the machine's zone file.
// recorded-from.json saves this value and Verify compares it with the zone of the current run.
func TimeZone(crateDir string) map[string]any {
	pinned := false
	if value, err := pin.Load(crateDir); err == nil && value != nil {
		pinned = true
	}
	var tz *string
	if value, ok := os.LookupEnv("TZ"); ok {
		copied := value
		tz = &copied
	}
	return zoneOf(pinned, tz, localtimePath)
}

// zoneOf is TimeZone from the values it reads. tz is nil when TZ is unset; a non-nil pointer to
// the empty string is TZ set but empty.
func zoneOf(pinned bool, tz *string, localtime string) map[string]any {
	if pinned {
		return map[string]any{"TZ": "UTC", "pinned": true}
	}
	zone := map[string]any{"TZ": nil}
	if tz != nil {
		zone["TZ"] = *tz
	}
	// An unset TZ is the only setting that sends the runtime to the machine's zone. An empty
	// TZ names a zone of its own, even though it is not the machine's.
	if tz == nil {
		if machine, ok := machineZone(localtime); ok {
			zone["localtime"] = machine
		}
	}
	return zone
}

// machineZone is the zone localtime sets: the name after "zoneinfo/" in a symlink target, the
// target itself when it has no such part, sha256:<digest> for a copied zone file, and nil when
// there is no file. On Windows the zone is in the registry, so there is no localtime value.
func machineZone(localtime string) (any, bool) {
	if runtime.GOOS == "windows" {
		return nil, false
	}
	if target, err := os.Readlink(localtime); err == nil {
		name := target
		if at := strings.LastIndex(target, "zoneinfo/"); at >= 0 {
			name = target[at+len("zoneinfo/"):]
		}
		return name, true
	}
	bytes, err := os.ReadFile(localtime)
	if err != nil {
		return nil, true
	}
	return "sha256:" + sha256Digest(bytes), true
}

// describeZone renders a saved or current zone for a person.
func describeZone(zone map[string]any) string {
	if pinned, _ := zone["pinned"].(bool); pinned {
		return "UTC (the clock is pinned)"
	}
	machine := ""
	if raw, present := zone["localtime"]; !present {
		machine = "the zone Windows is set to"
	} else if raw == nil {
		machine = "UTC (no " + localtimePath + ")"
	} else if name, ok := raw.(string); ok {
		if digest, trimmed := strings.CutPrefix(name, "sha256:"); trimmed {
			if len(digest) > 12 {
				digest = digest[:12]
			}
			machine = "the zone in " + localtimePath + ", a copied zone file (sha256 " + digest + "...)"
		} else {
			machine = "`" + name + "` (" + localtimePath + ")"
		}
	} else {
		machine = fmt.Sprint(raw)
	}
	switch tz := zone["TZ"].(type) {
	case string:
		if tz == "" {
			return "`TZ` set but empty"
		}
		return "`TZ=" + tz + "`"
	default:
		return machine + ", `TZ` unset"
	}
}

// zoneName is the value to set TZ to so a run is in the zone described, when there is one. An
// empty string means TZ set but empty.
func zoneName(zone map[string]any) (string, bool) {
	if tz, ok := zone["TZ"].(string); ok {
		return tz, true
	}
	raw, present := zone["localtime"]
	if !present {
		return "", false
	}
	if raw == nil {
		return "UTC", true
	}
	name, ok := raw.(string)
	if !ok || strings.HasPrefix(name, "sha256:") {
		return "", false
	}
	return name, true
}

func utcName(name string) bool {
	name = strings.TrimPrefix(name, ":")
	return name == "UTC" || name == "Etc/UTC"
}

// readsAsUTC reports whether zone is UTC under a name every runtime reads alike.
func readsAsUTC(zone map[string]any) bool {
	if raw, present := zone["TZ"]; present && raw != nil {
		tz, ok := raw.(string)
		return ok && utcName(tz)
	}
	raw, present := zone["localtime"]
	if !present {
		return false
	}
	if raw == nil {
		return true
	}
	machine, ok := raw.(string)
	return ok && utcName(machine)
}

func sameZoneField(was, now map[string]any, key string) bool {
	left, hasLeft := was[key]
	right, hasRight := now[key]
	if hasLeft != hasRight {
		return false
	}
	if !hasLeft {
		return true
	}
	return sameJSONValue(left, right)
}

// zoneNote is the note for a recording made in another time zone than now, or for one that
// does not say which zone it was made in. It is never a failure.
func zoneNote(saved map[string]any, now map[string]any, crateDir string) (string, bool) {
	raw, present := saved["time_zone"]
	if !present {
		return "the recording does not say which time zone it was made in (it is older than " +
			"`record` saving it), so a run in another zone cannot be told apart from it; this " +
			"run is in " + describeZone(now) + ". Record again (`" + legacyRecordHint + " record " +
			crateDir + "`) to have the zone compared", true
	}
	if raw == nil {
		return "the recording does not say which time zone the original ran in, so a run in " +
			"another zone cannot be told apart from it", true
	}
	was, ok := raw.(map[string]any)
	if !ok {
		was = map[string]any{}
	}
	if sameZoneField(was, now, "TZ") && sameZoneField(was, now, "localtime") {
		return "", false
	}
	if readsAsUTC(was) && readsAsUTC(now) {
		return "", false
	}
	again := "record again here (`" + legacyRecordHint + " record " + crateDir + "`)"
	like := again
	if name, ok := zoneName(was); ok {
		if name == "" {
			like = "run with `TZ` set but empty to compare like with like, or " + again
		} else {
			like = "run with `TZ` set to `" + name + "` to compare like with like, or " + again
		}
	}
	return "the recording was made in " + describeZone(was) + " and this run is in " +
		describeZone(now) + ": a result that reads local time may differ because of the zone " +
		"rather than the port; " + like, true
}
