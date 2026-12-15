package profile

import (
	"path/filepath"
	"strings"
)

// rubyProfiler samples per-method self time through TracePoint :call/:return while the script runs. It writes
// the same JSON row shape the Python profiler uses, so the Go side summarises both with one function.
const rubyProfiler = `require 'json'
require 'pathname'

out_path = ARGV[0]
repo = File.realpath(ARGV[1])
script = ARGV[2]
script_args = ARGV[3..] || []

total = Hash.new(0.0)
calls = Hash.new(0)
stack = []

def inside_repo?(path, repo)
  return false if path.nil? || path.start_with?('<')
  p = File.realpath(path)
  p == repo || p.start_with?(repo + '/')
rescue StandardError
  false
end

tp = TracePoint.new(:call, :return) do |t|
  if t.event == :call
    stack << [[File.expand_path(t.path), t.lineno, t.method_id.to_s], Process.clock_gettime(Process::CLOCK_MONOTONIC), 0.0]
  elsif t.event == :return
    top = stack.pop
    next if top.nil?
    key, started, child = top
    now = Process.clock_gettime(Process::CLOCK_MONOTONIC)
    dur = now - started
    if inside_repo?(key[0], repo)
      total[key] += dur - child
      calls[key] += 1
    end
    stack[-1][2] += dur if stack.any?
  end
end

$0 = script
ARGV.replace(script_args)
tp.enable
begin
  load script
ensure
  tp.disable
end

rows = total.map do |(file, line, func), self_s|
  {'file' => file, 'line' => line, 'function' => func, 'calls' => calls[[file, line, func]], 'self_s' => self_s}
end
File.write(out_path, JSON.generate(rows))
`

// isRubyWorkload recognises "ruby script.rb args..." and a bare "script.rb".
func isRubyWorkload(command []string) (script string, args []string, ok bool) {
	if len(command) == 0 {
		return "", nil, false
	}
	first := command[0]
	if strings.HasSuffix(first, ".rb") && !strings.HasPrefix(first, "-") {
		return first, command[1:], true
	}
	base := filepath.Base(first)
	if strings.HasPrefix(base, "ruby") && len(command) > 1 && !strings.HasPrefix(command[1], "-") && strings.HasSuffix(command[1], ".rb") {
		return command[1], command[2:], true
	}
	return "", nil, false
}
