//go:build cgo

package ts

import "testing"

const rustSample = `
use std::path::Path;

pub fn notice(name: &str) -> bool {
    name == "README.md"
}

fn helper(name: &str) -> bool {
    name.is_empty()
}

pub fn parse(value: &str) -> Result<i64, String> {
    let n: i64 = value.parse().unwrap();
    if n < 0 {
        panic!("negative");
    }
    Ok(n)
}

pub struct Row {
    pub cells: Vec<String>,
}

impl Row {
    pub fn new(cells: Vec<String>) -> Row {
        Row { cells }
    }

    pub fn width(&self) -> usize {
        self.cells.len()
    }

    fn internal(&self) -> usize {
        0
    }
}
`

func TestRustExportsReadWhatABridgeCanCarry(t *testing.T) {
	file, err := ParseSource([]byte(rustSample), Rust, "src/lib.rs")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Fn{}
	for _, fn := range file.Fns {
		got[fn.Name] = fn
	}
	// A private fn and a private method are not exports: a bridge cannot reach them.
	if _, ok := got["helper"]; ok {
		t.Error("helper is private and should not be an export")
	}
	if _, ok := got["internal"]; ok {
		t.Error("internal is a private method and should not be an export")
	}
	// pub fn, with its real signature.
	notice, ok := got["notice"]
	if !ok {
		t.Fatal("pub fn notice is missing")
	}
	if len(notice.Params) != 1 || notice.Params[0].Type != "&str" || notice.Returns != "bool" {
		t.Errorf("notice read as %+v", notice)
	}
	// `unwrap()` and `panic!` are the lines the original stops on.
	parse, ok := got["parse"]
	if !ok {
		t.Fatal("pub fn parse is missing")
	}
	if len(parse.ThrowLines) != 2 {
		t.Errorf("parse should carry two throw lines, got %v", parse.ThrowLines)
	}
	if parse.Returns != "Result<i64, String>" {
		t.Errorf("parse returns %q", parse.Returns)
	}
	// An associated function has no receiver; a `&self` method carries one and names its type.
	if row, ok := got["new"]; !ok {
		t.Error("pub fn new in an impl block is an export")
	} else if len(row.Params) != 1 || row.Params[0].Name != "cells" {
		t.Errorf("new read as %+v", row)
	}
	if width, ok := got["width"]; !ok {
		t.Error("pub fn width(&self) is an export")
	} else {
		if width.Receiver != "Row" || !width.Method {
			t.Errorf("width should be a method of Row, got receiver %q method %v", width.Receiver, width.Method)
		}
		if len(width.Params) != 1 || width.Params[0].Name != "self" {
			t.Errorf("width should carry self, got %+v", width.Params)
		}
	}
}

func TestRustPanicScanSkipsCfgTestModuleAndFindsFollowingExport(t *testing.T) {
	src := []byte(`
#[cfg(test)]
mod _t {
    fn ok() { let _ = Some(1).unwrap(); }
}

pub fn parse(x: Option<i64>) -> Result<i64, String> {
    Ok(x.unwrap())
}
`)
	file, err := ParseSource(src, Rust, "src/lib.rs")
	if err != nil {
		t.Fatal(err)
	}
	var parse *Fn
	for i := range file.Fns {
		if file.Fns[i].Name == "parse" {
			parse = &file.Fns[i]
		}
	}
	if parse == nil {
		t.Fatalf("pub fn parse is missing: %+v", file.Fns)
	}
	if len(parse.ThrowLines) != 1 {
		t.Fatalf("parse throw lines = %v, want only the unwrap after the cfg(test) module", parse.ThrowLines)
	}
}
