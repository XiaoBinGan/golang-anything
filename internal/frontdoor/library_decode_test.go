package frontdoor

import (
	"math/rand"
	"testing"

	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
)

// referenceLibrarySource is the x/text pipeline decodeLibrarySource replaced.
func referenceLibrarySource(raw []byte) string {
	if text, _, err := transform.Bytes(unicode.BOMOverride(unicode.UTF8.NewDecoder()), raw); err == nil {
		return string(text)
	}
	return string(raw)
}

func TestDecodeLibrarySourceMatchesXText(t *testing.T) {
	samples := [][]byte{
		nil, []byte("plain ascii"), []byte("caf\xc3\xa9"),
		{0xef, 0xbb, 0xbf, 'h', 'i'},
		{0xff, 0xfe, 'h', 0, 'i', 0},
		{0xfe, 0xff, 0, 'h', 0, 'i'},
		{0xff, 0xfe, 'a'},                    // odd trailing byte
		{0xff, 0xfe, 0x00, 0xd8},             // unpaired high surrogate
		{0xff, 0xfe, 0x00, 0xdc},             // unpaired low surrogate
		{0xff, 0xfe, 0x3d, 0xd8, 0x00, 0xde}, // valid pair
		{0xc0, 0xaf}, {0xe0, 0x80, 0xaf}, {0xed, 0xa0, 0x80}, {0xf4, 0x90, 0x80, 0x80},
		{0xf0, 0x9f, 0x92}, {0xe2, 0x82}, {0x80}, {0xc2}, {0xff},
	}
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 20000; i++ {
		n := rng.Intn(12)
		raw := make([]byte, n)
		rng.Read(raw)
		samples = append(samples, raw)
	}
	for _, raw := range samples {
		want := referenceLibrarySource(raw)
		if got := decodeLibrarySource(raw); got != want {
			t.Fatalf("decodeLibrarySource(% x) = %q, x/text = %q", raw, got, want)
		}
	}
}
