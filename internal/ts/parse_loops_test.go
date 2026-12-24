//go:build cgo

package ts

import "testing"

func TestParseCountsLoopsForAnalyzeDensity(t *testing.T) {
	file, err := ParseSource([]byte("for (let i=0;i<1;i++) {}\nwhile (false) {}\ndo {} while (false)\nfor (const x of xs) {}\nfor (const k in obj) {}\n"), TypeScript, "loops.ts")
	if err != nil {
		t.Fatal(err)
	}
	if file.Loops != 5 {
		t.Fatalf("parsed loops = %d, want 5", file.Loops)
	}
}
