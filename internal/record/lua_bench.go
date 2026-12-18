package record

import (
	"fmt"
	"sort"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
)

// LuaBenchSource builds a Lua timing harness for the recorded calls. It uses os.clock (CPU seconds), warms
// up each function once, then times repetitions until minMS elapsed, and writes the bench JSON array to arg[1].
func LuaBenchSource(unitPath string, list []cases.Case, minMS, repeat int) string {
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
	b.WriteString("local function esc(s)\n")
	b.WriteString("  s = tostring(s)\n")
	b.WriteString("  s = s:gsub('\\\\', '\\\\\\\\'):gsub('\"', '\\\\\"')\n")
	b.WriteString("  return s\nend\n")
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
	b.WriteString("local unpack = unpack or table.unpack\n")
	b.WriteString("local function ptime() return os.clock() * 1000 end\n")
	b.WriteString("local rows = {}\n")
	b.WriteString(fmt.Sprintf("local minMS, repeatN = %d, %d\n", minMS, repeat))
	b.WriteString("local cases = {}\n")
	for _, n := range names {
		b.WriteString("cases[" + luaString(n) + "] = {\n")
		for _, args := range byFn[n] {
			lits := make([]string, len(args))
			for i, v := range args {
				lits[i] = luaLiteral(v, "any")
			}
			b.WriteString("  {" + strings.Join(lits, ", ") + "},\n")
		}
		b.WriteString("}\n")
	}
	b.WriteString("for name, argsets in pairs(cases) do\n")
	b.WriteString("  local f = fns[name]\n")
	b.WriteString("  if type(f) == 'function' and #argsets > 0 then\n")
	b.WriteString("    for _, a in ipairs(argsets) do pcall(f, unpack(a)) end\n")
	b.WriteString("    local rounds = 0\n")
	b.WriteString("    local started = ptime()\n")
	b.WriteString("    repeat\n")
	b.WriteString("      for r = 1, repeatN do for _, a in ipairs(argsets) do pcall(f, unpack(a)) end end\n")
	b.WriteString("      rounds = rounds + 1\n")
	b.WriteString("    until ptime() - started >= minMS or rounds >= 10000\n")
	b.WriteString("    local elapsed = ptime() - started\n")
	b.WriteString("    local ns = elapsed * 1e6 / (rounds * repeatN * #argsets)\n")
	b.WriteString("    rows[#rows+1] = string.format('{\\\"name\\\":\\\"%s\\\",\\\"cases\\\":%d,\\\"ns\\\":%.6f}', esc(name), #argsets, ns)\n")
	b.WriteString("  end\n")
	b.WriteString("end\n")
	b.WriteString("local out = assert(io.open(arg[1], 'wb'))\n")
	b.WriteString("out:write('[' .. table.concat(rows, ',') .. ']')\n")
	b.WriteString("out:close()\n")
	return b.String()
}
