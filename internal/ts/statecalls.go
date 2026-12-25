package ts

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// The JVM calls that read machine state a port would read from the machine it runs on instead of
// the one the original ran on. Ported from rust-anything v6.3.0 src/lang/mod.rs: reads_clock,
// reads_default_locale, is_singleton_call and reads_singleton. The lists and the matching rule
// (the call ends at a dot boundary) are upstream's, so a different call that merely shares a
// suffix does not match.

var jvmClockCalls = []string{
	"System.currentTimeMillis",
	"System.nanoTime",
	"measureTimeMillis",
	"measureNanoTime",
	"TimeSource.Monotonic.markNow",
	"Instant.now",
	"LocalDate.now",
	"LocalTime.now",
	"LocalDateTime.now",
	"ZonedDateTime.now",
	"OffsetDateTime.now",
	"OffsetTime.now",
	"Year.now",
	"YearMonth.now",
	"MonthDay.now",
	"Clock.systemUTC",
	"Clock.systemDefaultZone",
	"Clock.system",
}

var jvmDefaultLocaleCalls = []string{
	"Locale.getDefault",
	"TimeZone.getDefault",
	"ZoneId.systemDefault",
	"Charset.defaultCharset",
}

// endsWithCall reports whether call names name itself or a qualified spelling of it. It is
// upstream's ends_with_call: the character before suffix must be a dot, so `myInstant.now` does
// not match `Instant.now`.
func endsWithCall(call, name string) bool {
	return call == name || strings.HasSuffix(call, "."+name)
}

func firstMatchingCall(calls []string, names []string) (string, bool) {
	for _, call := range calls {
		for _, name := range names {
			if endsWithCall(call, name) {
				return call, true
			}
		}
	}
	return "", false
}

// readsClock is upstream reads_clock: the first call that reads the wall clock, with the reason.
func readsClock(calls []string) (string, bool) {
	call, ok := firstMatchingCall(calls, jvmClockCalls)
	if !ok {
		return "", false
	}
	return "reads the clock (`" + call + "`)", true
}

// readsDefaultLocale is upstream reads_default_locale: the first call that reads the machine's
// default locale, time zone or charset, with the reason.
func readsDefaultLocale(calls []string) (string, bool) {
	call, ok := firstMatchingCall(calls, jvmDefaultLocaleCalls)
	if !ok {
		return "", false
	}
	return "reads the default locale (`" + call + "`)", true
}

// isSingletonCall is upstream is_singleton_call: a static accessor `Owner.instance`,
// `Owner.getInstance` (or a bare `getInstance`) where the owner's simple name starts uppercase.
// A lowercase owner is an object someone passed in, not app state.
func isSingletonCall(call string) bool {
	owner, name := "", call
	if at := strings.LastIndex(call, "."); at >= 0 {
		owner, name = call[:at], call[at+1:]
	}
	if name != "instance" && name != "getInstance" {
		return false
	}
	if owner == "" {
		return name == "getInstance"
	}
	simple := owner
	if at := strings.LastIndex(owner, "."); at >= 0 {
		simple = owner[at+1:]
	}
	r, _ := utf8.DecodeRuneInString(simple)
	return r != utf8.RuneError && unicode.IsUpper(r)
}

// readsSingleton is upstream reads_singleton: the first call that reaches a singleton through a
// static accessor, with the app-state reason.
func readsSingleton(calls []string) (string, bool) {
	for _, call := range calls {
		if isSingletonCall(call) {
			return "reads app state (`" + call + "`)", true
		}
	}
	return "", false
}

// machineStateReason answers the first reason an export must stay in the original because it
// reads the machine or app state, in upstream's order: clock, default locale, singleton.
func machineStateReason(calls []string) (string, bool) {
	if reason, ok := readsClock(calls); ok {
		return reason, true
	}
	if reason, ok := readsDefaultLocale(calls); ok {
		return reason, true
	}
	return readsSingleton(calls)
}

// blockOnMachineState gives an export the machine-state blocker when one of its calls reads the
// clock, default locale or app state. State wins over signature-only blockers (as upstream's
// "except OVERLOADED"), but not over a parse error, where the body was only guessed at.
func blockOnMachineState(fn *Fn, calls []string) {
	if strings.HasPrefix(fn.Blocked, "sits inside a parse error") {
		return
	}
	if reason, ok := machineStateReason(calls); ok {
		fn.Blocked = reason
	}
}
