package fingerprint

import "testing"

// TestOfIsStableAndSixteenHex pins the two properties the rest of the tool relies on: the same bytes always answer the same id (it is written into `recorded-from.json`
// and into the block `enable` writes), and the answer is sixteen lowercase hex characters (callers compare it as a string).
func TestOfIsStableAndSixteenHex(t *testing.T) {
	for _, in := range []string{"", "a", "export function pad(t) { return t }\n", "ünïcode ✓"} {
		first := Of([]byte(in))
		if again := Of([]byte(in)); again != first {
			t.Errorf("Of(%q) is not stable: %q then %q", in, first, again)
		}
		if len(first) != 16 {
			t.Errorf("Of(%q) = %q, want 16 characters", in, first)
		}
		for _, r := range first {
			if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
				t.Errorf("Of(%q) = %q holds %q, which is not lowercase hex", in, first, r)
				break
			}
		}
	}
}

// TestOfSeparatesSimilarInputs — a fingerprint that collides on inputs a crate really has (a one-byte change, a reordering) would report two different ports as the same source.
func TestOfSeparatesSimilarInputs(t *testing.T) {
	seen := map[string]string{}
	for _, in := range []string{"a", "b", "ab", "ba", "a\n", "\na"} {
		got := Of([]byte(in))
		if prev, ok := seen[got]; ok {
			t.Errorf("%q and %q share the fingerprint %q", prev, in, got)
		}
		seen[got] = in
	}
}
