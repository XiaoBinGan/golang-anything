package rustutf8

import (
	"strings"
	"testing"
)

func TestLossyMatchesRustFromUTF8Lossy(t *testing.T) {
	// Expected values were produced by Rust 1.100
	// String::from_utf8_lossy for the same bytes.
	tests := []struct {
		raw  []byte
		want string
	}{
		{[]byte{0xff, 0xfe}, "\uFFFD\uFFFD"},
		{[]byte{0xe2, 0x82}, "\uFFFD"},
		{[]byte{0xe2, 0x28, 0xa1}, "\uFFFD(\uFFFD"},
		{[]byte{0xf0, 0x80, 0x80, 0x80}, strings.Repeat("\uFFFD", 4)},
		{[]byte{0xed, 0xa0, 0x80}, strings.Repeat("\uFFFD", 3)},
		{[]byte{0xf1, 0x80, 0x41}, "\uFFFDA"},
		{[]byte{0xc0, 0xaf}, "\uFFFD\uFFFD"},
		{[]byte{0xf5, 0x80, 0x80, 0x80}, strings.Repeat("\uFFFD", 4)},
		{[]byte{0xe1, 0x80, 0x80}, "\u1000"},
		{[]byte{0xf0, 0x9f, 0x98, 0x80}, "\U0001F600"},
		{[]byte{0xf0, 0x80}, "\uFFFD\uFFFD"},
		{[]byte{0xe0, 0x80, 0x80}, strings.Repeat("\uFFFD", 3)},
		{[]byte{0xe0, 0xa0}, "\uFFFD"},
		{[]byte{0x80, 0xbf}, "\uFFFD\uFFFD"},
		{[]byte("A\u20acB"), "A\u20acB"},
	}
	for _, test := range tests {
		if got := Lossy(test.raw); got != test.want {
			t.Fatalf("Lossy(% x) = %q, want %q", test.raw, got, test.want)
		}
	}
}
