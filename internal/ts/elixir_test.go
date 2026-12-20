//go:build cgo

package ts

import "testing"

func TestElixirExportsReadsDefmoduleFunctions(t *testing.T) {
	src := []byte("defmodule Calc do\n  def twice(n) do\n    n * 2\n  end\n  defp hidden(x), do: x\nend\n")
	f, err := ParseSource(src, Elixir, "calc.ex")
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Fns) != 1 {
		t.Fatalf("Elixir exports = %d, want 1: %+v", len(f.Fns), f.Fns)
	}
	if f.Fns[0].Name != "twice" || f.Fns[0].Receiver != "Calc" || len(f.Fns[0].Params) != 1 || f.Fns[0].Params[0].Name != "n" {
		t.Errorf("Elixir export = %+v", f.Fns[0])
	}
}
