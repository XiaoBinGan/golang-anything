package cache

import "testing"

func TestHuman(t *testing.T) {
	for bytes, want := range map[uint64]string{0: "0 B", 1023: "1023 B", 1024: "1.0 KB", 1048575: "1.0 MB", 1073741824: "1.0 GB"} {
		if got := Human(bytes); got != want {
			t.Errorf("Human(%d)=%q want %q", bytes, got, want)
		}
	}
}
