package record

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
)

// rubyCaptureHook is loaded with RUBYOPT=-rgolang_anything_capture from a directory first on
// RUBYLIB. It observes calls with TracePoint, so the unit's source is never edited.
const rubyCaptureHook = "golang_anything_capture"

type rubyCapturePlan struct {
	hook    string
	want    string
	names   map[string]bool
	skipped []string
}

func isRubyFile(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".rb", ".rake":
		return true
	}
	return false
}

// prepareRubyCapture builds the receiver -> method -> export map the TracePoint hook uses. Top-level
// methods live on Object; class and module methods use their qualified receiver, so a same-named
// method on an unrelated class cannot be mistaken for the unit's export.
func prepareRubyCapture(unit analyze.Unit, root, hookDir string) (*rubyCapturePlan, error) {
	plan := &rubyCapturePlan{names: map[string]bool{}}
	if len(unit.Files) == 0 {
		return plan, fmt.Errorf("Ruby capture needs at least one source file")
	}
	if err := os.MkdirAll(hookDir, 0o755); err != nil {
		return nil, err
	}
	targets := map[string]map[string]string{}
	files := make([]string, 0, len(unit.Files))
	seenFiles := map[string]bool{}
	for _, rel := range unit.Files {
		if !isRubyFile(rel) {
			continue
		}
		path := canonicalCapturePath(filepath.Join(root, filepath.FromSlash(rel)))
		if !seenFiles[path] {
			seenFiles[path] = true
			files = append(files, path)
		}
	}
	sort.Strings(files)
	skipSeen := map[string]bool{}
	for _, ex := range unit.Exports {
		if ex.Name == "" {
			continue
		}
		receiver := ex.Receiver
		if receiver == "" {
			receiver = "Object"
		}
		key := receiver + "\x00" + ex.Name
		if skipSeen[key] {
			continue
		}
		skipSeen[key] = true
		if len(files) == 0 {
			plan.skipped = append(plan.skipped, fmt.Sprintf("%s: no .rb or .rake file in the unit", ex.Name))
			continue
		}
		if ex.Blocked != "" {
			plan.skipped = append(plan.skipped, fmt.Sprintf("%s: %s", ex.Name, ex.Blocked))
			continue
		}
		if targets[receiver] == nil {
			targets[receiver] = map[string]string{}
		}
		targets[receiver][ex.Name] = ex.Name
		plan.names[ex.Name] = true
	}
	rawWant, err := json.Marshal(map[string]any{"targets": targets, "files": files})
	if err != nil {
		return nil, err
	}
	plan.want = string(rawWant)
	replacer := strings.NewReplacer(
		"__MAX_SEEN__", fmt.Sprintf("%d", captureMaxSeenPerFunction),
		"__MAX_SEEN_BYTES__", fmt.Sprintf("%d", captureMaxSeenBytes),
		"__DEFAULT_CAP__", fmt.Sprintf("%d", defaultCaptureMaxBytes),
	)
	plan.hook = filepath.Join(hookDir, rubyCaptureHook+".rb")
	if err := os.WriteFile(plan.hook, []byte(replacer.Replace(rubyCaptureHookTemplate)), 0o644); err != nil {
		return nil, err
	}
	return plan, nil
}

const rubyCaptureHookTemplate = `# golang-anything record --from-tests: records calls the tests make to the unit's methods.
# It observes calls with TracePoint; the unit's files on disk are never changed.
require "json"

module GolangAnythingCapture
  OUT = ENV["GOLANG_ANYTHING_CAPTURE"]
  WANT = JSON.parse(ENV["GOLANG_ANYTHING_CAPTURE_FUNCS"] || "{}")
  TARGETS = WANT["targets"] || {}
  UNIT = (WANT["files"] || []).each_with_object({}) { |f, h| h[f] = true }
  NAMES = TARGETS.values.flat_map(&:keys).each_with_object({}) { |n, h| h[n.to_sym] = true }
  MAX_SEEN = __MAX_SEEN__
  MAX_SEEN_BYTES = __MAX_SEEN_BYTES__
  CAP = begin
    raw = Integer(ENV["GOLANG_ANYTHING_CAPTURE_MAX_BYTES"] || "", exception: false)
    raw && raw > 0 ? raw : __DEFAULT_CAP__
  end
  SELF = File.realpath(__FILE__)
  LOCK = Mutex.new
  @seen = Hash.new { |h, k| h[k] = {} }
  @seen_bytes = 0
  @capped = false

  # Only JSON-native values survive the trip to the recorder unchanged. Symbols, arbitrary objects,
  # cycles, non-finite floats and hashes with non-string keys are omitted rather than replayed as a
  # different call.
  def self.encode(value, depth = 0)
    raise "value nested too deeply" if depth > 64

    case value
    when nil, true, false, String, Integer then value
    when Float
      raise "non-finite float" unless value.finite?

      value
    when Array then value.map { |v| encode(v, depth + 1) }
    when Hash
      out = {}
      value.each do |key, item|
        raise "non-string hash key" unless key.is_a?(String)

        out[key] = encode(item, depth + 1)
      end
      out
    else
      raise "value is not JSON-native"
    end
  end

  def self.real(path)
    File.realpath(path)
  rescue StandardError
    path
  end

  def self.from_info
    from = { "source" => "tests" }
    if defined?(::RSpec) && ::RSpec.respond_to?(:current_example) && (example = ::RSpec.current_example)
      from["test"] = example.full_description
    end
    cwd = "#{Dir.pwd}#{File::SEPARATOR}"
    fallback = nil
    caller_locations.each do |loc|
      path = loc.absolute_path || loc.path
      next if path.nil? || path.start_with?("<") || path.include?("/gems/")

      full = real(path)
      next if full == SELF || UNIT.key?(full)

      rel = path.start_with?(cwd) ? path[cwd.size..] : path
      rel = rel.tr("\\", "/")
      if rel.match?(%r{(\A|/)(test|spec)s?/|_(test|spec)\.rb\z|(\A|/)test_[^/]*\.rb\z})
        from["file"] = rel
        from["line"] = loc.lineno
        label = loc.label.to_s.sub(/\Ablock in /, "")
        from["test"] ||= label if label.split("#").last.to_s.start_with?("test_")
        return from
      end
      fallback ||= [rel, loc.lineno]
    end
    from["file"], from["line"] = fallback if fallback
    from
  rescue StandardError
    from
  end

  # Positional arguments, including a flattened *rest, become the recorder's args. Keyword arguments
  # ride in "kwargs"; the Ruby recorder passes them back as keywords. Blocks are not part of the wire.
  def self.arguments(tp)
    b = tp.binding
    args = []
    kwargs = {}
    tp.parameters.each do |kind, name|
      case kind
      when :req, :opt
        return nil unless name

        args << b.local_variable_get(name)
      when :rest
        return nil unless name

        args.concat(b.local_variable_get(name))
      when :keyreq, :key
        return nil unless name

        kwargs[name.to_s] = b.local_variable_get(name)
      when :keyrest
        return nil unless name

        rest = b.local_variable_get(name)
        return nil unless rest.is_a?(Hash) && rest.keys.all? { |key| key.is_a?(Symbol) }

        kwargs.merge!(rest.transform_keys(&:to_s))
      when :block
        # A call with a block cannot be replayed: the recorder passes only values. A method that
        # declares an optional block can still be captured when the caller passed none.
        return nil unless name.nil? || b.local_variable_get(name).nil?
      when :nokey
        nil
      else
        return nil
      end
    end
    [args, kwargs]
  rescue StandardError
    nil
  end

  def self.record(name, args, kwargs)
    return if @capped || OUT.nil?

    plain_args = encode(args)
    plain_kwargs = encode(kwargs)
    call = { "fn" => name, "args" => plain_args }
    call["kwargs"] = plain_kwargs unless plain_kwargs.empty?
    key = JSON.generate(call)
    LOCK.synchronize do
      seen = @seen[name]
      return if seen.key?(key)

      line = JSON.generate(call.merge("from" => from_info))
      bytes = line.bytesize + 1
      if seen.size < MAX_SEEN && @seen_bytes < MAX_SEEN_BYTES
        seen[key] = true
        @seen_bytes += bytes
      end
      File.open(OUT, "a") do |file|
        if file.size + bytes > CAP
          @capped = true
          file.write("{\"__ga_capped\":true}\n")
        else
          file.write("#{line}\n")
        end
      end
    end
  rescue StandardError
    nil
  end

  # A top-level def is a private instance method of Object, called with the top-level main object as self;
  # its class name is Object. Module and class methods answer with their own module/class name.
  def self.receiver_name(receiver)
    if receiver.is_a?(Module)
      receiver.name.to_s
    else
      receiver.class.name.to_s
    end
  end

  TRACE = TracePoint.new(:call) do |tp|
    next unless NAMES[tp.method_id]
    next if Thread.current[:golang_anything_capturing]

    key = receiver_name(tp.self)
    name = TARGETS.dig(key, tp.method_id.to_s)
    next unless name

    Thread.current[:golang_anything_capturing] = true
    begin
      found = arguments(tp)
      record(name, found[0], found[1]) if found
    ensure
      Thread.current[:golang_anything_capturing] = false
    end
  end
  TRACE.enable if OUT && !TARGETS.empty?
end
`
