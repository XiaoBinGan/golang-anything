package process

import (
	"math"
	"os"
	"strconv"
	"time"
)

const (
	// Tests, Build and Quick are the shared limits upstream uses for a test
	// suite, a build or compiler invocation, and a short probe. They are the
	// port of process::TESTS, process::BUILD and process::QUICK.
	Tests = 30 * time.Minute
	Build = 30 * time.Minute
	Quick = 60 * time.Second

	// TimeoutEnv names the environment variable that overrides a command time
	// limit, in seconds. It is the port's spelling of upstream's
	// RUST_ANYTHING_COMMAND_TIMEOUT.
	TimeoutEnv = "GOLANG_ANYTHING_COMMAND_TIMEOUT"
	// UpstreamTimeoutEnv is accepted as well, as the Python tool selector is
	// elsewhere in this port, so a runner configured for the original keeps
	// its limit.
	UpstreamTimeoutEnv = "RUST_ANYTHING_COMMAND_TIMEOUT"

	// CaseTimeoutEnv bounds one recorded case, in seconds, for the diff and
	// record drivers. UpstreamCaseTimeoutEnv is its spelling in the original.
	CaseTimeoutEnv         = "GOLANG_ANYTHING_CASE_TIMEOUT"
	UpstreamCaseTimeoutEnv = "RUST_ANYTHING_CASE_TIMEOUT"

	// ProgressEnv names the file a watched driver appends each case index to.
	// UpstreamProgressEnv is accepted too so a driver written for the original
	// keeps reporting progress here.
	ProgressEnv         = "GOLANG_ANYTHING_PROGRESS"
	UpstreamProgressEnv = "RUST_ANYTHING_PROGRESS"
)

// Limit returns the time limit in TimeoutEnv (or UpstreamTimeoutEnv) when it
// names a positive, finite number of seconds that fits in a time.Duration,
// else def. It is upstream's process::limit.
func Limit(def time.Duration) time.Duration {
	for _, name := range []string{TimeoutEnv, UpstreamTimeoutEnv} {
		raw, ok := os.LookupEnv(name)
		if !ok || raw == "" {
			continue
		}
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			continue
		}
		if d, ok := Seconds(v); ok {
			return d
		}
	}
	return def
}

// CaseTimeout returns the per-case limit named by CaseTimeoutEnv or
// UpstreamCaseTimeoutEnv, in seconds, or def when neither names a positive,
// finite value that fits in a time.Duration.
func CaseTimeout(def time.Duration) time.Duration {
	for _, name := range []string{CaseTimeoutEnv, UpstreamCaseTimeoutEnv} {
		raw, ok := os.LookupEnv(name)
		if !ok || raw == "" {
			continue
		}
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			continue
		}
		if d, ok := Seconds(v); ok {
			return d
		}
	}
	return def
}

// Seconds is a duration from a number of seconds. It reports false when the
// value is not positive, is not finite, cannot be represented at
// nanosecond resolution, or would overflow a time.Duration; a plain
// conversion would panic or silently wrap on values like 1e20. It is
// upstream's process::seconds, with Duration::try_from_secs_f64's overflow
// check.
func Seconds(v float64) (time.Duration, bool) {
	if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
		return 0, false
	}
	const maxSeconds = float64(math.MaxInt64) / float64(time.Second)
	if v >= maxSeconds {
		return 0, false
	}
	d := time.Duration(v * float64(time.Second))
	if d <= 0 {
		// Positive but below one nanosecond: not a usable limit here.
		return 0, false
	}
	return d, true
}

// SecondsText names a limit the way the timeout variable accepts it: "1800"
// for half an hour, "1.5" for 1.5s, "0.3" for 300ms. Printing whole seconds
// alone would name a limit the variable never held. It is upstream's
// seconds_text.
func SecondsText(limit time.Duration) string {
	if limit <= 0 {
		return "0"
	}
	secs := int64(limit / time.Second)
	nanos := int64(limit % time.Second)
	if nanos == 0 {
		return strconv.FormatInt(secs, 10)
	}
	fraction := make([]byte, 9)
	for i := 8; i >= 0; i-- {
		fraction[i] = byte('0' + nanos%10)
		nanos /= 10
	}
	end := len(fraction)
	for end > 0 && fraction[end-1] == '0' {
		end--
	}
	return strconv.FormatInt(secs, 10) + "." + string(fraction[:end])
}
