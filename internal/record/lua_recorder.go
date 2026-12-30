package record

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// luaRecorder writes a Lua harness that loads the unit once (with the planned names appended to the return
// list, so local functions are visible), calls every planned function with literal arguments, and prints the
// same JSONL shape as the other generated recorders.
func luaRecorder(plan map[string]planEntry, unitPath string, only map[string]bool, extras ...[]inputCall) string {
	return luaRecorderSource(plan, unitPath, only, true, extras...)
}

// LuaCall is one call for LuaAnswersSource: the fuzz runner supplies its own call list rather than
// letting the recorder also generate the default literal grid.
type LuaCall struct {
	Fn    string
	Args  []any
	Types []string
}

// LuaAnswersSource returns a harness that calls exactly the given calls and writes their answers to
// arg[1] as JSONL. The loader appends the planned names to the unit's return so local functions work too.
func LuaAnswersSource(unitPath string, calls []LuaCall) string {
	plan := map[string]planEntry{}
	var extras []inputCall
	for _, c := range calls {
		plan[c.Fn] = planEntry{Types: c.Types}
		extras = append(extras, inputCall{Fn: c.Fn, Args: c.Args})
	}
	return luaRecorderSource(plan, unitPath, nil, false, extras)
}

func luaRecorderSource(plan map[string]planEntry, unitPath string, only map[string]bool, includePlan bool, extras ...[]inputCall) string {
	names := make([]string, 0, len(plan))
	for name := range plan {
		if len(only) > 0 && !only[name] {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)

	var b strings.Builder
	b.WriteString("local function esc(s)\n")
	b.WriteString("  local out = {}\n")
	b.WriteString("  for i = 1, #s do\n")
	b.WriteString("    local c, n = s:sub(i, i), s:byte(i)\n")
	b.WriteString("    if c == '\"' then out[#out+1] = '\\\\\"'\n")
	b.WriteString("    elseif c == '\\\\' then out[#out+1] = '\\\\\\\\'\n")
	b.WriteString("    elseif n == 8 then out[#out+1] = '\\\\b'\n")
	b.WriteString("    elseif n == 9 then out[#out+1] = '\\\\t'\n")
	b.WriteString("    elseif n == 10 then out[#out+1] = '\\\\n'\n")
	b.WriteString("    elseif n == 12 then out[#out+1] = '\\\\f'\n")
	b.WriteString("    elseif n == 13 then out[#out+1] = '\\\\r'\n")
	b.WriteString("    elseif n < 32 then out[#out+1] = string.format('\\\\u%04x', n)\n")
	b.WriteString("    else out[#out+1] = c end\n")
	b.WriteString("  end\n")
	b.WriteString("  return table.concat(out)\nend\n")
	b.WriteString("local function json(v)\n")
	b.WriteString("  local t = type(v)\n")
	b.WriteString("  if t == 'nil' then return 'null'\n")
	b.WriteString("  elseif t == 'boolean' then return v and 'true' or 'false'\n")
	b.WriteString("  elseif t == 'number' then\n")
	b.WriteString("    if v ~= v then return '{\"$number\":\"NaN\"}' end\n")
	b.WriteString("    if v == math.huge then return '{\"$number\":\"Infinity\"}' end\n")
	b.WriteString("    if v == -math.huge then return '{\"$number\":\"-Infinity\"}' end\n")
	b.WriteString("    if v == 0 and 1/v < 0 then return '{\"$number\":\"-0\"}' end\n")
	b.WriteString("    if v == math.floor(v) and math.abs(v) < 1e15 then return string.format('%d', v) end\n")
	b.WriteString("    return string.format('%.17g', v)\n")
	b.WriteString("  elseif t == 'string' then return '\"' .. esc(v) .. '\"'\n")
	b.WriteString("  elseif t == 'table' then\n")
	b.WriteString("    local n = #v\n")
	b.WriteString("    if n > 0 or next(v) == nil then\n")
	b.WriteString("      local a = {}\n")
	b.WriteString("      for i = 1, n do a[i] = json(v[i]) end\n")
	b.WriteString("      return '[' .. table.concat(a, ',') .. ']'\n")
	b.WriteString("    end\n")
	b.WriteString("    local a = {}\n")
	b.WriteString("    for k, x in pairs(v) do a[#a+1] = '\"' .. esc(tostring(k)) .. '\":' .. json(x) end\n")
	b.WriteString("    return '{' .. table.concat(a, ',') .. '}'\n")
	b.WriteString("  end\n")
	b.WriteString("  return '\"' .. esc(tostring(v)) .. '\"'\nend\n")
	b.WriteString("local out = assert(io.open(arg[1], 'wb'))\n")
	b.WriteString("local function emit(fn, argsjson, ok, value)\n")
	b.WriteString("  if ok then out:write('{\"fn\":\"' .. esc(fn) .. '\",\"args\":' .. argsjson .. ',\"ok\":' .. json(value) .. '}\\n')\n")
	b.WriteString("  else out:write('{\"fn\":\"' .. esc(fn) .. '\",\"args\":' .. argsjson .. ',\"error\":\"' .. esc('Error: ' .. tostring(value)) .. '\"}\\n') end\n")
	b.WriteString("  out:flush()\n")
	b.WriteString("end\n")
	b.WriteString("local fh = assert(io.open(" + luaString(unitPath) + ", 'rb'))\n")
	b.WriteString("local src = fh:read('*a'); fh:close()\n")
	b.WriteString("local names = {")
	for i, n := range names {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(luaString(n))
	}
	b.WriteString("}\n")
	b.WriteString("local sep = ''\n")
	b.WriteString("if #names > 0 then sep = '\\nreturn ' .. table.concat(names, ', ') .. '\\n' end\n")
	b.WriteString("local loader = loadstring or load\n")
	b.WriteString("local chunk, err = loader(src .. sep, '@' .. " + luaString(unitPath) + ")\n")
	b.WriteString("if not chunk then io.stderr:write(tostring(err), '\\n'); os.exit(1) end\n")
	b.WriteString("local rets = {pcall(chunk)}\n")
	b.WriteString("if not rets[1] then io.stderr:write(tostring(rets[2]), '\\n'); os.exit(1) end\n")
	b.WriteString("local fns = {}\n")
	b.WriteString("for i, n in ipairs(names) do fns[n] = rets[i+1] end\n")
	b.WriteString("local covPath = arg[2]\n")
	b.WriteString("local covLines = {}\n")
	b.WriteString("local covTarget = '@' .. " + luaString(unitPath) + "\n")
	b.WriteString("if covPath then debug.sethook(function(event, line)\n")
	b.WriteString("  if event == 'line' then\n")
	b.WriteString("    local info = debug.getinfo(2, 'S')\n")
	b.WriteString("    if info and info.source == covTarget then covLines[line] = true end\n")
	b.WriteString("  end\n")
	b.WriteString("end, 'l') end\n")
	b.WriteString("local unpack = unpack or table.unpack\n")
	b.WriteString("local function readfile(path)\n")
	b.WriteString("  local f = io.open(path, 'rb')\n")
	b.WriteString("  if not f then return '' end\n")
	b.WriteString("  local text = f:read('*a'); f:close()\n")
	b.WriteString("  return text\n")
	b.WriteString("end\n")
	b.WriteString("local gaFrom, gaOmit = 0, {}\n")
	b.WriteString("local gaFlagsPath = os.getenv('GOLANG_ANYTHING_RECORD_FLAGS')\n")
	b.WriteString("if gaFlagsPath and gaFlagsPath ~= '' then\n")
	b.WriteString("  local text = readfile(gaFlagsPath)\n")
	b.WriteString("  local from = text:match('\"from\"%s*:%s*(%d+)')\n")
	b.WriteString("  if from then gaFrom = tonumber(from) end\n")
	b.WriteString("  local list = text:match('\"omit\"%s*:%s*%[([^%]]*)%]')\n")
	b.WriteString("  if list then for n in list:gmatch('%d+') do gaOmit[tonumber(n)] = true end end\n")
	b.WriteString("end\n")
	b.WriteString("local gaProgressPath = os.getenv('GOLANG_ANYTHING_PROGRESS') or os.getenv('RUST_ANYTHING_PROGRESS') or ''\n")
	b.WriteString("local gaProgress = nil\n")
	b.WriteString("if gaProgressPath ~= '' then gaProgress = assert(io.open(gaProgressPath, 'a')) end\n")
	b.WriteString("local function call(index, name, args, argsjson)\n")
	b.WriteString("  if gaOmit[index] then return end\n")
	b.WriteString("  local record = index >= gaFrom\n")
	b.WriteString("  if record and gaProgress then gaProgress:write(index, '\\n'); gaProgress:flush() end\n")
	b.WriteString("  local f = fns[name]\n")
	b.WriteString("  if type(f) ~= 'function' then if record then emit(name, argsjson, false, 'not a function') end; return end\n")
	b.WriteString("  local r = {pcall(f, unpack(args))}\n")
	b.WriteString("  if record then emit(name, argsjson, r[1], r[2]) end\n")
	b.WriteString("end\n")

	callIndex := 0
	addCall := func(name string, args []any, types []string) {
		lits := make([]string, len(args))
		for i, v := range args {
			lits[i] = luaLiteral(v, types[i])
		}
		parts := make([]string, len(args))
		for i, v := range args {
			parts[i] = wireJSON(v, types[i])
		}
		argsJSON := "[" + strings.Join(parts, ",") + "]"
		b.WriteString("call(" + strconv.Itoa(callIndex) + ", " + luaString(name) + ", {" + strings.Join(lits, ", ") + "}, " + luaString(argsJSON) + ")\n")
		callIndex++
	}
	if includePlan {
		for _, name := range names {
			entry := plan[name]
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
			addCall(c.Fn, c.Args, entry.Types)
		}
	}
	b.WriteString("if covPath then\n")
	b.WriteString("  debug.sethook()\n")
	b.WriteString("  local keys = {}\n  for l in pairs(covLines) do keys[#keys+1] = l end\n  table.sort(keys)\n")
	b.WriteString("  local parts = {}; for i, l in ipairs(keys) do parts[i] = tostring(l) end\n")
	b.WriteString("  local cf = assert(io.open(covPath, 'wb')); cf:write('{\"lines\":[' .. table.concat(parts, ',') .. ']}'); cf:close()\n")
	b.WriteString("end\n")
	b.WriteString("if gaProgress then gaProgress:close() end\n")
	b.WriteString("out:close()\n")
	return b.String()
}

func luaString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 {
				fmt.Fprintf(&b, `\%03d`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

func luaLiteral(v any, dialect string) string {
	switch x := v.(type) {
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		switch {
		case math.IsNaN(x):
			return "(0/0)"
		case math.IsInf(x, 1):
			return "math.huge"
		case math.IsInf(x, -1):
			return "-math.huge"
		}
		if dialect == "int" || dialect == "long" || dialect == "short" || dialect == "byte" {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'g', -1, 64)
	case bool:
		if x {
			return "true"
		}
		return "false"
	case nil:
		return "nil"
	case string:
		return luaString(x)
	default:
		return luaString(fmt.Sprint(v))
	}
}
