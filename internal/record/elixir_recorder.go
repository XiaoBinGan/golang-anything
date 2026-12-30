package record

import (
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
)

// elixirRecorder writes an Elixir script that requires the unit, calls every planned export with literal
// arguments, and writes the same JSONL shape as the other generated recorders.
func elixirRecorder(plan map[string]planEntry, unitPath string, only map[string]bool, extras ...[]inputCall) string {
	return elixirRecorderSource(plan, unitPath, only, true, "", "", extras...)
}

// ElixirCall is one supplied call for the Elixir fuzz/answer runner.
type ElixirCall struct {
	Fn    string
	Path  string
	Args  []any
	Types []string
}

// ElixirAnswersSource returns a harness that calls exactly the supplied calls and writes JSONL answers to arg1.
func ElixirAnswersSource(unitPath string, calls []ElixirCall) string {
	plan := map[string]planEntry{}
	var extras []inputCall
	for _, c := range calls {
		path := c.Path
		if path == "" {
			path = c.Fn
		}
		plan[c.Fn] = planEntry{Path: path, Types: c.Types}
		extras = append(extras, inputCall{Fn: c.Fn, Args: c.Args})
	}
	return elixirRecorderSource(plan, unitPath, nil, false, "", "", extras)
}

func elixirRecorderSource(plan map[string]planEntry, unitPath string, only map[string]bool, includePlan bool, ebin, covPath string, extras ...[]inputCall) string {
	names := make([]string, 0, len(plan))
	for name := range plan {
		if len(only) > 0 && !only[name] {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)

	var b strings.Builder
	b.WriteString(`defmodule GAJson do
  def esc(s), do: s |> to_string() |> String.replace("\\", "\\\\") |> String.replace("\"", "\\\"") |> String.replace("\n", "\\n") |> String.replace("\r", "\\r") |> String.replace("\t", "\\t")
  def json(nil), do: "null"
  def json(true), do: "true"
  def json(false), do: "false"
  def json(v) when is_integer(v), do: Integer.to_string(v)
  def json(v) when is_float(v) do
    cond do
      v != v -> "{\"$number\":\"NaN\"}"
      v == :math.pow(10, 400) -> "{\"$number\":\"Infinity\"}"
      v == -:math.pow(10, 400) -> "{\"$number\":\"-Infinity\"}"
      true -> :erlang.float_to_binary(v, [:short])
    end
  end
  def json(v) when is_binary(v), do: "\"" <> esc(v) <> "\""
  def json(v) when is_list(v), do: "[" <> Enum.map_join(v, ",", &json/1) <> "]"
  def json(v), do: "\"" <> esc(inspect(v)) <> "\""
end

defmodule GACall do
  def target(path) do
    parts = String.split(path, ".")
    {modparts, [fun]} = Enum.split(parts, length(parts) - 1)
    {Module.concat(modparts), String.to_atom(fun), fun}
  end

  def invoke(index, path, args, argsjson, out, from, omit, progress) do
    cond do
      MapSet.member?(omit, index) -> :ok
      index < from ->
        try do
          {module, fun, _} = target(path)
          apply(module, fun, args)
        rescue
          _ -> :ok
        end
      true ->
        if progress not in [nil, ""], do: File.write!(progress, "#{index}\n", [:append])
        {module, fun, name} = target(path)
        try do
          value = apply(module, fun, args)
          IO.write(out, "{\"fn\":\"#{GAJson.esc(name)}\",\"args\":#{argsjson},\"ok\":#{GAJson.json(value)}}\n")
        rescue
          e -> IO.write(out, "{\"fn\":\"#{GAJson.esc(name)}\",\"args\":#{argsjson},\"error\":\"#{GAJson.esc(Exception.message(e))}\"}\n")
        end
    end
  end
end

gaFlagsPath = System.get_env("GOLANG_ANYTHING_RECORD_FLAGS") || ""
gaFlags = if gaFlagsPath == "", do: "", else: (try do File.read!(gaFlagsPath) rescue _ -> "" end)
gaFrom = case Regex.run(~r/"from"\s*:\s*(\d+)/, gaFlags) do
  [_, n] -> String.to_integer(n)
  _ -> 0
end
gaOmit = case Regex.run(~r/"omit"\s*:\s*\[([^\]]*)\]/, gaFlags) do
  [_, list] ->
    list |> String.split(",") |> Enum.map(&String.trim/1) |> Enum.reject(&(&1 == "")) |> Enum.map(&String.to_integer/1) |> MapSet.new()
  _ -> MapSet.new()
end
gaProgress = System.get_env("GOLANG_ANYTHING_PROGRESS") || System.get_env("RUST_ANYTHING_PROGRESS") || ""

out = File.open!(System.argv() |> hd(), [:write, :utf8])
`)
	// Elixir's Code.require_file executes the unit at runtime; the unit may define modules.
	if ebin == "" {
		b.WriteString("Code.require_file(" + elixirString(unitPath) + ")\n")
	} else {
		b.WriteString("Code.append_path(" + elixirString(ebin) + ")\n:cover.start()\n")
		mods := map[string]bool{}
		for _, name := range names {
			path := plan[name].Path
			if i := strings.LastIndex(path, "."); i > 0 {
				mods[path[:i]] = true
			}
		}
		modList := make([]string, 0, len(mods))
		for m := range mods {
			modList = append(modList, m)
		}
		sort.Strings(modList)
		for _, m := range modList {
			parts := strings.Split(m, ".")
			quoted := make([]string, 0, len(parts))
			for _, part := range parts {
				quoted = append(quoted, elixirString(part))
			}
			b.WriteString(":cover.compile_beam(Module.concat([" + strings.Join(quoted, ", ") + "]))\n")
		}
	}
	callIndex := 0
	addCall := func(name string, args []any, types []string) {
		lits := make([]string, len(args))
		for i, v := range args {
			lits[i] = elixirLiteral(v, types[i])
		}
		parts := make([]string, len(args))
		for i, v := range args {
			parts[i] = wireJSON(v, types[i])
		}
		argsJSON := "[" + strings.Join(parts, ",") + "]"
		path := plan[name].Path
		if path == "" {
			path = name
		}
		b.WriteString("GACall.invoke(" + strconv.Itoa(callIndex) + ", " + elixirString(path) + ", [" + strings.Join(lits, ", ") + "], " + elixirString(argsJSON) + ", out, gaFrom, gaOmit, gaProgress)\n")
		callIndex++
	}
	if includePlan {
		for _, name := range names {
			entry := plan[name]
			if entry.Path == "" {
				entry.Path = name
			}
			for _, args := range planCalls(entry.Types) {
				addCall(name, args, entry.Types)
			}
		}
	}
	for _, list := range extras {
		for _, c := range list {
			entry, ok := plan[c.Fn]
			if !ok || (len(only) > 0 && !only[c.Fn]) || len(c.Args) != len(entry.Types) {
				continue
			}
			if entry.Path == "" {
				entry.Path = c.Fn
			}
			addCall(c.Fn, c.Args, entry.Types)
		}
	}
	if covPath != "" {
		mods := map[string]bool{}
		for _, name := range names {
			path := plan[name].Path
			if i := strings.LastIndex(path, "."); i > 0 {
				mods[path[:i]] = true
			}
		}
		modList := make([]string, 0, len(mods))
		for m := range mods {
			modList = append(modList, m)
		}
		sort.Strings(modList)
		exprs := make([]string, 0, len(modList))
		for _, m := range modList {
			parts := strings.Split(m, ".")
			quoted := make([]string, 0, len(parts))
			for _, part := range parts {
				quoted = append(quoted, elixirString(part))
			}
			exprs = append(exprs, "Module.concat(["+strings.Join(quoted, ", ")+"])")
		}
		b.WriteString("rows = Enum.flat_map([" + strings.Join(exprs, ", ") + "], fn mod ->\n")
		b.WriteString("  try do\n    case :cover.analyse(mod, :calls, :line) do\n")
		b.WriteString("      {:ok, rs} -> Enum.map(rs, fn {{_, line}, calls} -> \"#{line}\\t#{calls}\" end)\n")
		b.WriteString("      _ -> []\n    end\n  rescue _ -> []\n  end\nend)\n")
		b.WriteString(":cover.stop()\nFile.write!(" + elixirString(covPath) + ", Enum.join(rows, \"\n\"))\n")
	}
	b.WriteString("File.close(out)\n")
	return b.String()
}

func elixirString(s string) string {
	return strconv.Quote(s)
}

func elixirLiteral(v any, dialect string) string {
	switch x := v.(type) {
	case nil:
		return "nil"
	case bool:
		if x {
			return "true"
		}
		return "false"
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		switch {
		case math.IsNaN(x):
			return "0.0/0.0"
		case math.IsInf(x, 1):
			return "1.0/0.0"
		case math.IsInf(x, -1):
			return "-1.0/0.0"
		case x == 0 && math.Signbit(x):
			return "-0.0"
		default:
			return strconv.FormatFloat(x, 'g', -1, 64)
		}
	case string:
		return elixirString(x)
	default:
		return "nil"
	}
}

// ElixirBenchSource builds an Elixir timing harness for the recorded calls. It uses the monotonic clock,
// warms each function, and writes the bench JSON array to arg[1].
func ElixirBenchSource(unitPath string, list []cases.Case, minMS, repeat int, paths map[string]string) string {
	byFn := map[string][][]any{}
	for _, c := range list {
		if c.Fn == "" {
			continue
		}
		byFn[c.Fn] = append(byFn[c.Fn], c.Args)
	}
	names := make([]string, 0, len(byFn))
	for n := range byFn {
		names = append(names, n)
	}
	sort.Strings(names)
	var b strings.Builder
	b.WriteString(`defmodule GABench do
  def invoke(path, args) do
    parts = String.split(path, ".")
    {modparts, [fun]} = Enum.split(parts, length(parts) - 1)
    apply(Module.concat(modparts), String.to_atom(fun), args)
  end

  def run_round(path, argsets, repeat) do
    Enum.each(1..repeat, fn _ ->
      Enum.each(argsets, fn args -> try do invoke(path, args) rescue _ -> :ok end end)
    end)
  end

  def loop(path, argsets, min_ms, repeat, start, rounds) do
    run_round(path, argsets, repeat)
    elapsed = System.monotonic_time(:nanosecond) - start
    if elapsed >= min_ms * 1_000_000 or rounds + 1 >= 10000 do
      {rounds + 1, elapsed}
    else
      loop(path, argsets, min_ms, repeat, start, rounds + 1)
    end
  end

  def measure(name, path, argsets, min_ms, repeat, out) do
    Enum.each(argsets, fn args -> try do invoke(path, args) rescue _ -> :ok end end)
    start = System.monotonic_time(:nanosecond)
    {rounds, elapsed} = loop(path, argsets, min_ms, repeat, start, 0)
    ns = elapsed / (rounds * repeat * length(argsets))
    File.write(out, "{\"name\":\"#{String.replace(name, "\"", "\\\"")}\",\"cases\":#{length(argsets)},\"ns\":#{ns}}\n", [:append])
  end
end

out = System.argv() |> hd()
Code.require_file(`)
	b.WriteString(elixirString(unitPath))
	b.WriteString(")\n")
	for _, name := range names {
		path := paths[name]
		if path == "" {
			path = name
		}
		argslist := make([]string, 0, len(byFn[name]))
		for _, args := range byFn[name] {
			lits := make([]string, len(args))
			for i, v := range args {
				lits[i] = elixirLiteral(v, "any")
			}
			argslist = append(argslist, "["+strings.Join(lits, ", ")+"]")
		}
		b.WriteString("GABench.measure(" + elixirString(name) + ", " + elixirString(path) + ", [" + strings.Join(argslist, ", ") + "], " + strconv.Itoa(minMS) + ", " + strconv.Itoa(repeat) + ", out)\n")
	}
	return b.String()
}

// elixirCoverageRecorder compiles the unit to a beam directory and records line coverage through :cover.
func elixirCoverageRecorder(plan map[string]planEntry, unitPath string, only map[string]bool, ebin, covPath string, extras ...[]inputCall) string {
	return elixirRecorderSource(plan, unitPath, only, true, ebin, covPath, extras...)
}
