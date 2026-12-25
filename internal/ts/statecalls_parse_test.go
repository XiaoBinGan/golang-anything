//go:build cgo

package ts

import "testing"

func stateFnNamed(t *testing.T, f *File, name string) Fn {
	t.Helper()
	for _, fn := range f.Fns {
		if fn.Name == name {
			return fn
		}
	}
	t.Fatalf("no export %q in %v", name, f.Fns)
	return Fn{}
}

// Ported from rust-anything v6.3.0: a Java or Kotlin export that reads the clock, the default
// locale or a singleton stays in the original, with upstream's reason. Names that only appear in
// a string or a comment are not calls; pure siblings stay offered.
func TestJavaExportsBlockMachineStateCalls(t *testing.T) {
	src := []byte(`class Clock {
    public static long now() { return System.currentTimeMillis(); }
    public static int cast() { return (int) System.currentTimeMillis(); }
    public static long qualified() { return java.lang.System.currentTimeMillis(); }
    public static long clock() { return Clock.systemUTC().millis(); }
    public static String locale() { return Locale.getDefault().toString(); }
    public static String singleton() { return LocaleManager.getInstance().language; }
    public static Instant instant() { return Instant.now(); }
    public static long mentioned() { return "System.currentTimeMillis()".length(); }
    // System.currentTimeMillis()
    public static long similar() { return mySystem.currentTimeMillis(); }
    public static String lower() { return helper.getInstance().name; }
    public static int pure(int n) { return n + 1; }
}
`)
	f, err := ParseSource(src, Java, "Clock.java")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		want string
	}{
		{"now", "reads the clock (`System.currentTimeMillis`)"},
		{"cast", "reads the clock (`System.currentTimeMillis`)"},
		{"qualified", "reads the clock (`java.lang.System.currentTimeMillis`)"},
		{"clock", "reads the clock (`Clock.systemUTC`)"},
		{"locale", "reads the default locale (`Locale.getDefault`)"},
		{"singleton", "reads app state (`LocaleManager.getInstance`)"},
		// Instant maps to "any" and would carry a signature blocker; the state reason wins.
		{"instant", "reads the clock (`Instant.now`)"},
		// Negative controls.
		{"mentioned", ""},
		{"similar", ""},
		{"lower", ""},
		{"pure", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := stateFnNamed(t, f, tc.name).Blocked; got != tc.want {
				t.Fatalf("%s Blocked = %q, want %q", tc.name, got, tc.want)
			}
		})
	}
}

func TestKotlinExportsBlockMachineStateCalls(t *testing.T) {
	src := []byte(`import java.time.Instant

fun now(): Long = System.currentTimeMillis()

fun stamp(n: Long): Long = n + System.nanoTime()

fun qualified(): Long = java.lang.System.currentTimeMillis()

fun instant(): Long = Instant.now().toEpochMilli()

fun instanceObj(): Any = Instant.now()

fun locale(): String = Locale.getDefault().toString()

fun singleton(): String = LocaleManager.getInstance().language

fun mentioned(): Int = "System.currentTimeMillis()".length

// System.currentTimeMillis()

fun similar(): Long = mySystem.currentTimeMillis()

fun pure(n: Int): Int = n + 1

fun lower(): String = helper.getInstance().name

object Holder {
    fun bad(): Long = java.lang.System.currentTimeMillis()
    fun good(): Int = 2
}
`)
	f, err := ParseSource(src, Kotlin, "Clock.kt")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		want string
	}{
		{"now", "reads the clock (`System.currentTimeMillis`)"},
		{"stamp", "reads the clock (`System.nanoTime`)"},
		{"qualified", "reads the clock (`java.lang.System.currentTimeMillis`)"},
		{"instant", "reads the clock (`Instant.now`)"},
		{"instanceObj", "reads the clock (`Instant.now`)"},
		{"locale", "reads the default locale (`Locale.getDefault`)"},
		{"singleton", "reads app state (`LocaleManager.getInstance`)"},
		{"bad", "reads the clock (`java.lang.System.currentTimeMillis`)"},
		// Negative controls.
		{"mentioned", ""},
		{"similar", ""},
		{"lower", ""},
		{"pure", ""},
		{"good", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := stateFnNamed(t, f, tc.name).Blocked; got != tc.want {
				t.Fatalf("%s Blocked = %q, want %q", tc.name, got, tc.want)
			}
		})
	}
}
