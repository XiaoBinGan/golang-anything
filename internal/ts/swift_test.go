//go:build cgo

package ts

import (
	"strings"
	"testing"
)

func TestSwiftExportsTopLevelAndStatic(t *testing.T) {
	src := []byte(`public func twice(_ n: Int) -> Int { n * 2 }
func hidden(x: Int) -> Int { x }
public struct Math {
    public static func add(a: Int, b: Int) -> Int { a + b }
    public func inst(x: Int) -> Int { x }
}
`)
	file, err := ParseSource(src, Swift, "math.swift")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Fn{}
	for _, fn := range file.Fns {
		got[fn.Name] = fn
	}
	if _, ok := got["hidden"]; ok {
		t.Error("a non-public function was offered as an export")
	}
	if _, ok := got["inst"]; ok {
		t.Error("an instance method was offered as an export")
	}
	twice, ok := got["twice"]
	if !ok {
		t.Fatalf("twice not found; got %v", got)
	}
	if twice.Receiver != "" || twice.Returns != "int" || len(twice.Params) != 1 || twice.Params[0].Type != "int" {
		t.Errorf("twice = %+v", twice)
	}
	if twice.Params[0].Label != "_" || twice.Params[0].Name != "n" {
		t.Errorf("twice parameter = %+v, want _ label with name n", twice.Params[0])
	}
	add, ok := got["add"]
	if !ok {
		t.Fatalf("add not found; got %v", got)
	}
	if add.Receiver != "Math" || len(add.Params) != 2 || add.Params[1].Name != "b" || add.Returns != "int" {
		t.Errorf("add = %+v", add)
	}
	if add.Params[0].Label != "a" || add.Params[1].Label != "b" {
		t.Errorf("add labels = %q, %q, want a and b", add.Params[0].Label, add.Params[1].Label)
	}
}

func TestSwiftTypeNarrowing(t *testing.T) {
	cases := map[string]string{"Int": "int", "Int64": "long", "Int8": "sbyte", "UInt8": "byte", "Int16": "short", "Int32": "int",
		"UInt16": "ushort", "UInt32": "uint", "UInt64": "ulong", "Double": "float", "Float": "float32",
		"Bool": "boolean", "String": "String", "Character": "char", "URL": "any", "String?": "String", "[Int]": "any"}
	for in, want := range cases {
		if got := swiftType(in); got != want {
			t.Errorf("swiftType(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSwiftScanFlagsIntegerOverflowButNotStringJoin(t *testing.T) {
	file, err := ParseSource([]byte("public func add(_ a: Int, _ b: Int) -> Int { return a + b }\n"), Swift, "math.swift")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, risk := range file.Risks {
		if risk.Kind == "swift-traps" {
			found = true
		}
	}
	if !found {
		t.Fatalf("additive integer expression was not flagged: %+v", file.Risks)
	}
	negative, err := ParseSource([]byte("public func join(_ s: String) -> String { return \"a\" + s }\npublic func half(_ x: Double) -> Double { return x / 2.0 }\n"), Swift, "safe.swift")
	if err != nil {
		t.Fatal(err)
	}
	for _, risk := range negative.Risks {
		if risk.Kind == "swift-traps" {
			t.Fatalf("string join or float arithmetic was flagged as a trap: %+v", negative.Risks)
		}
	}
}

func TestSwiftExportsBlockAsyncAndThrowingFunctions(t *testing.T) {
	file, err := ParseSource([]byte(
		"public func load(_ n: Int) async -> Int { return n }\n"+
			"public func parse(_ s: String) throws -> Int { return Int(s)! }\n"+
			"public func plain(_ n: Int) -> Int { return n + 1 }\n"), Swift, "text.swift")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Fn{}
	for _, fn := range file.Fns {
		got[fn.Name] = fn
	}
	load, ok := got["load"]
	if !ok {
		t.Fatalf("load was not exported: %+v", file.Fns)
	}
	if !load.Async {
		t.Errorf("load = %+v, want Async set (analyze blocks async exports with that flag)", load)
	}
	parse, ok := got["parse"]
	if !ok {
		t.Fatalf("parse was not exported: %+v", file.Fns)
	}
	if !strings.Contains(parse.Blocked, "throw") {
		t.Errorf("parse = %+v, want a throwing block reason: its call needs try and the recorder has no catch", parse)
	}
	plain, ok := got["plain"]
	if !ok {
		t.Fatalf("plain was not exported: %+v", file.Fns)
	}
	if plain.Async || plain.Blocked != "" {
		t.Errorf("plain = %+v, want an unblocked synchronous export", plain)
	}
}
