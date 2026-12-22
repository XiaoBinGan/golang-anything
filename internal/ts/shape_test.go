package ts

import "testing"

func TestParseShapeCore(t *testing.T) {
	if s := ParseShape("Array<string>"); s.Kind != "array" || s.Item == nil || s.Item.Kind != "str" {
		t.Fatalf("s=%+v", s)
	}
	if s := ParseShape("string | null"); s.Kind != "union" || len(s.Items) != 2 {
		t.Fatalf("s=%+v", s)
	}
	if s := ParseShape("{a: string; b?: number}"); s.Kind != "object" || len(s.Props) != 2 || !s.Props[1].Optional {
		t.Fatalf("s=%+v", s)
	}
	if s := ParseShape("number[]"); s.Kind != "array" || s.Item.Kind != "num" {
		t.Fatalf("s=%+v", s)
	}
}

func TestResolveShape(t *testing.T) {
	if s := ResolveShape("Array", []Shape{{Kind: "str"}}, nil); s.Kind != "array" || s.Item.Kind != "str" {
		t.Fatalf("s=%+v", s)
	}
	if s := ResolveShape("Date", nil, []LocalType{{Name: "Date", Text: "{native: boolean}", Alias: false}}); s.Kind != "object" {
		t.Fatalf("s=%+v", s)
	}
}
