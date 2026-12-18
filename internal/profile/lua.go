package profile

import "strings"

// luaProfiler runs the workload under Lua's debug call/return hooks and writes rows compatible with the
// Python profile reader: file, line, function, calls, self_s.
const luaProfiler = `local out_path, script = arg[1], arg[2]
local script_args = {}
for i = 3, #arg do script_args[#script_args+1] = arg[i] end
local rows, counts, stack = {}, {}, {}
local function key(info)
  return info.source .. '\n' .. tostring(info.linedefined) .. '\n' .. (info.name or '?')
end
local function enter()
  local info = debug.getinfo(3, 'Sln')
  if not info or info.source:sub(1,1) ~= '@' then return end
  local k = key(info)
  stack[#stack+1] = { k = k, start = os.clock(), child = 0, info = info }
  counts[k] = (counts[k] or 0) + 1
end
local function leave()
  local e = table.remove(stack)
  if not e then return end
  local elapsed = os.clock() - e.start
  local self = elapsed - e.child
  if self < 0 then self = 0 end
  if #stack > 0 then stack[#stack].child = stack[#stack].child + elapsed end
  local r = rows[e.k]
  if not r then
    r = { file = e.info.source:sub(2), line = e.info.linedefined or 0, ["function"] = e.info.name or '(anonymous)', calls = 0, self_s = 0 }
    rows[e.k] = r
  end
  r.calls = counts[e.k] or r.calls
  r.self_s = r.self_s + self
end
debug.sethook(function(event)
  if event == 'call' then enter() elseif event == 'return' or event == 'tail call' then leave() end
end, 'cr')
local newarg = { [0] = script }
for i = 1, #script_args do newarg[i] = script_args[i] end
arg = newarg
local ok, err = pcall(dofile, script)
debug.sethook()
local function esc(s)
  s = tostring(s)
  s = s:gsub('\\', '\\\\'):gsub('"', '\\"')
  s = s:gsub('[%z\1-\31]', function(c) return string.format('\\u%04x', string.byte(c)) end)
  return s
end
local out = {}
for _, r in pairs(rows) do
  out[#out+1] = string.format('{"file":"%s","line":%d,"function":"%s","calls":%d,"self_s":%.9f}',
    esc(r.file), r.line, esc(r["function"]), r.calls, r.self_s)
end
local f = assert(io.open(out_path, 'wb'))
f:write('[' .. table.concat(out, ',') .. ']')
f:close()
if not ok then io.stderr:write(tostring(err), '\n'); os.exit(1) end
`

func isLuaWorkload(command []string) (string, []string, bool) {
	if len(command) == 0 {
		return "", nil, false
	}
	first := command[0]
	if strings.HasSuffix(first, ".lua") && !strings.HasPrefix(first, "-") {
		return first, command[1:], true
	}
	base := first
	if i := strings.LastIndexAny(base, "/\\"); i >= 0 {
		base = base[i+1:]
	}
	isLua := base == "luajit" || base == "lua"
	if isLua && len(command) > 1 && !strings.HasPrefix(command[1], "-") && strings.HasSuffix(command[1], ".lua") {
		return command[1], command[2:], true
	}
	return "", nil, false
}
