package bench

// rubyDriver times a Ruby unit over its recorded cases, the way originalScript does for node.
//
// The manifest is the sixth argument so a module function can be reached: cases name the function
// (`shellsplit`) and the manifest's receiver says where it lives (`Shellwords`). The first version sent every
// case to Object.send, so shellwords recorded 2,484 cases, gated them, and then `bench` saw zero rows — the
// original side timed nothing.
const rubyDriver = `require 'json'

unit, cases_path, out_path, min_ms, repeat = ARGV[0], ARGV[1], ARGV[2], ARGV[3].to_f, ARGV[4].to_i
manifest_path = ARGV[5].to_s
load unit

paths = {}
if !manifest_path.empty? && File.exist?(manifest_path)
  manifest = JSON.parse(File.read(manifest_path))
  (manifest['exports'] || []).each do |e|
    receiver = e['receiver'].to_s
    paths[e['name']] = receiver.empty? ? e['name'] : receiver + '.' + e['name']
  end
end

by_fn = Hash.new { |h, k| h[k] = [] }
File.readlines(cases_path).each do |line|
  next if line.strip.empty?
  c = JSON.parse(line)
  by_fn[c['fn']] << (c['args'] || [])
end

def resolve(path)
  parts = path.split('.')
  method = parts.pop
  owner = parts.inject(Object) { |mod, part| mod.const_get(part) }
  [owner, method]
rescue NameError
  [nil, nil]
end

def quietly(target, method, args)
  target.send(method, *args)
rescue StandardError, TypeError
  nil
end

rows = []
by_fn.each do |name, argsets|
  target, method = resolve(paths[name] || name)
  next if target.nil?
  visible = target.method_defined?(method) || target.private_method_defined?(method) || target.respond_to?(method)
  next unless visible
  argsets.each { |a| quietly(target, method, a) }
  rounds = 0
  elapsed = 0
  started = Process.clock_gettime(Process::CLOCK_MONOTONIC, :nanosecond)
  loop do
    repeat.times do
      argsets.each { |a| quietly(target, method, a) }
    end
    rounds += 1
    elapsed = Process.clock_gettime(Process::CLOCK_MONOTONIC, :nanosecond) - started
    break if elapsed / 1e6 >= min_ms || rounds >= 10_000
  end
  rows << { 'name' => name, 'cases' => argsets.length, 'ns' => elapsed.to_f / (rounds * repeat * argsets.length) }
end

File.write(out_path, JSON.generate(rows))
`
