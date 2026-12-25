package ts

import "testing"

// The expected reasons are the wording rust-anything v6.3.0 emits (src/lang/mod.rs and the Java
// and Kotlin plugins), so a plan reads the same from either tool.
func TestMachineStateCallsFollowUpstreamRules(t *testing.T) {
	for _, tc := range []struct {
		name  string
		calls []string
		want  string
		ok    bool
	}{
		{"clock direct", []string{"System.currentTimeMillis"}, "reads the clock (`System.currentTimeMillis`)", true},
		{"clock qualified", []string{"java.lang.System.currentTimeMillis"}, "reads the clock (`java.lang.System.currentTimeMillis`)", true},
		{"clock through package", []string{"java.time.Instant.now"}, "reads the clock (`java.time.Instant.now`)", true},
		{"clock monotonic source", []string{"kotlin.time.TimeSource.Monotonic.markNow"}, "reads the clock (`kotlin.time.TimeSource.Monotonic.markNow`)", true},
		{"locale getDefault", []string{"Locale.getDefault"}, "reads the default locale (`Locale.getDefault`)", true},
		{"locale zone", []string{"java.time.ZoneId.systemDefault"}, "reads the default locale (`java.time.ZoneId.systemDefault`)", true},
		{"singleton getInstance", []string{"LocaleManager.getInstance"}, "reads app state (`LocaleManager.getInstance`)", true},
		{"singleton field-named call", []string{"Settings.instance"}, "reads app state (`Settings.instance`)", true},
		{"bare getInstance", []string{"getInstance"}, "reads app state (`getInstance`)", true},
		{"first matching wins", []string{"pure", "System.nanoTime", "Instant.now"}, "reads the clock (`System.nanoTime`)", true},
		{"clock before locale before singleton", []string{"Locale.getDefault", "System.nanoTime", "Settings.instance"}, "reads the clock (`System.nanoTime`)", true},
		// Negative controls: a matching suffix is not enough, and a lowercase owner is an object.
		{"suffix inside another name", []string{"myInstant.now"}, "", false},
		{"prefix of a clock name", []string{"System.currentTimeMillisExact"}, "", false},
		{"bare clock name form", []string{"currentTimeMillis"}, "", false},
		{"other now", []string{"Scanner.now"}, "", false},
		{"lowercase owner singleton", []string{"helper.getInstance"}, "", false},
		{"lowercase owner instance", []string{"settings.instance"}, "", false},
		{"bare instance is not getInstance", []string{"instance"}, "", false},
		{"plain calls", []string{"pure", "Math.max", "list.add"}, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := machineStateReason(tc.calls)
			if ok != tc.ok || got != tc.want {
				t.Fatalf("machineStateReason(%q) = %q, %v; want %q, %v", tc.calls, got, ok, tc.want, tc.ok)
			}
		})
	}
}
