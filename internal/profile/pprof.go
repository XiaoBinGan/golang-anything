package profile

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
	"github.com/XiaoBinGan/golang-anything/internal/walk"
)

// Offline pprof profiles use the protobuf wire format documented in profile.proto:
// https://github.com/google/pprof/blob/main/proto/profile.proto. Only the tables needed to
// recover symbolized CPU stacks are decoded; the profile never triggers a network lookup.
const (
	maxPprofBytes   = 16 * 1024 * 1024
	maxPprofStack   = 1024
	maxPprofRows    = 500_000
	maxPprofNumbers = 8 * 1024 * 1024
	maxPprofFrames  = 16 * 1024 * 1024
	shortPprofRunMS = 300.0
	// Keep the upstream report threshold: a sampled function below 1% of the run is noise.
	// Caller branches are ranked and capped so one hot leaf cannot flood the report.
	minPprofHotShare = 0.01
	maxPprofCallers  = 5
)

// ImportOptions is an offline profile import. Path may be "-" for standard input. StripPrefix maps
// a producer-side source directory such as /app onto Repo, as a path prefix and not by basename.
type ImportOptions struct {
	Repo        string
	Path        string
	Language    string
	StripPrefix string
	Top         int
}

// Import reads a symbolized Go pprof CPU profile (protobuf, optionally gzip) without running the
// workload or contacting its producer. Percentages use sampled CPU time: wait time and call
// counts are unavailable, and a sampled call graph cannot prove nesting.
func Import(opts ImportOptions) (Report, error) {
	root, err := walk.ResolveWorkloadRoot(opts.Repo, "profile")
	if err != nil {
		return Report{}, err
	}
	exts, goLang, err := pprofExtensions(root, opts.Language)
	if err != nil {
		return Report{}, err
	}
	var reader io.Reader
	if opts.Path == "-" {
		reader = os.Stdin
	} else {
		f, err := os.Open(opts.Path)
		if err != nil {
			return Report{}, fmt.Errorf("opening %s: %w", opts.Path, err)
		}
		defer f.Close()
		reader = f
	}
	profile, err := readPprof(reader)
	if err != nil {
		return Report{}, err
	}
	rep, err := importedPprof(root, profile, exts, goLang, opts.StripPrefix)
	if err != nil {
		return Report{}, err
	}
	rep.Command = []string{"pprof", opts.Path}
	rep.Written = opts.Path
	annotateUnits(root, &rep, opts.Top)
	return rep, nil
}

type pprofProfile struct {
	types         []pprofValueType
	samples       []pprofSample
	locations     []pprofLocation
	functions     []pprofFunction
	strings       []string
	durationNanos int64
}

type pprofValueType struct {
	kind, unit int64
}

type pprofSample struct {
	locations []uint64
	values    []int64
}

type pprofLocation struct {
	id    uint64
	lines []pprofLine
}

type pprofLine struct {
	function uint64
	line     int64
}

type pprofFunction struct {
	id             uint64
	name, filename int64
	start          int64
}

type pprofFrame struct {
	id   int
	file string
	name string
	line int
}

type pprofEdge struct {
	function int
	caller   int
}

type pprofAcc struct {
	self, total float64
}

func readPprof(reader io.Reader) (pprofProfile, error) {
	raw, err := io.ReadAll(io.LimitReader(reader, maxPprofBytes+1))
	if err != nil {
		return pprofProfile{}, err
	}
	if len(raw) > maxPprofBytes {
		return pprofProfile{}, fmt.Errorf("pprof input exceeds 16 MiB")
	}
	if bytes.HasPrefix(raw, []byte{0x1f, 0x8b}) {
		zr, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return pprofProfile{}, fmt.Errorf("opening gzip pprof: %w", err)
		}
		decoded, readErr := io.ReadAll(io.LimitReader(zr, maxPprofBytes+1))
		closeErr := zr.Close()
		if readErr != nil {
			return pprofProfile{}, fmt.Errorf("reading gzip pprof: %w", readErr)
		}
		if closeErr != nil {
			return pprofProfile{}, fmt.Errorf("closing gzip pprof: %w", closeErr)
		}
		if len(decoded) > maxPprofBytes {
			return pprofProfile{}, fmt.Errorf("pprof exceeds 16 MiB after decompression")
		}
		raw = decoded
	}
	var p pprofProfile
	if err := decodePprof(raw, &p); err != nil {
		return pprofProfile{}, fmt.Errorf("decoding pprof protobuf: %w", err)
	}
	return p, nil
}

func readPprofVarint(buf []byte) (uint64, int, error) {
	var v uint64
	for i := 0; i < 10; i++ {
		if i >= len(buf) {
			return 0, 0, errors.New("truncated pprof varint")
		}
		b := buf[i]
		if i == 9 && b > 1 {
			return 0, 0, errors.New("pprof varint overflows 64 bits")
		}
		v |= uint64(b&0x7f) << (7 * i)
		if b < 0x80 {
			return v, i + 1, nil
		}
	}
	return 0, 0, errors.New("pprof varint is longer than 10 bytes")
}

func readPprofKey(buf []byte) (field, wire, used int, err error) {
	key, n, err := readPprofVarint(buf)
	if err != nil {
		return 0, 0, 0, err
	}
	field, wire = int(key>>3), int(key&7)
	if field <= 0 || field > (1<<29)-1 || wire > 5 || wire == 3 || wire == 4 {
		return 0, 0, 0, fmt.Errorf("invalid pprof field key %d", key)
	}
	return field, wire, n, nil
}

func readPprofBytes(buf []byte) ([]byte, int, error) {
	size, n, err := readPprofVarint(buf)
	if err != nil {
		return nil, 0, err
	}
	if size > uint64(len(buf)-n) {
		return nil, 0, errors.New("truncated pprof field")
	}
	return buf[n : n+int(size)], n + int(size), nil
}

func skipPprofField(buf []byte, wire int) (int, error) {
	switch wire {
	case 0:
		_, n, err := readPprofVarint(buf)
		return n, err
	case 1:
		if len(buf) < 8 {
			return 0, errors.New("truncated pprof fixed64")
		}
		return 8, nil
	case 2:
		_, n, err := readPprofBytes(buf)
		return n, err
	case 5:
		if len(buf) < 4 {
			return 0, errors.New("truncated pprof fixed32")
		}
		return 4, nil
	default:
		return 0, fmt.Errorf("unsupported pprof wire type %d", wire)
	}
}

func decodePprof(buf []byte, p *pprofProfile) error {
	rows := 0
	for len(buf) > 0 {
		field, wire, n, err := readPprofKey(buf)
		if err != nil {
			return err
		}
		buf = buf[n:]
		rows++
		if rows > maxPprofRows {
			return errors.New("too many pprof rows")
		}
		switch field {
		case 1, 2, 4, 5, 6:
			if wire != 2 {
				return fmt.Errorf("pprof field %d has the wrong wire type", field)
			}
			payload, used, err := readPprofBytes(buf)
			if err != nil {
				return err
			}
			buf = buf[used:]
			switch field {
			case 1:
				v, err := decodePprofValueType(payload)
				if err != nil {
					return err
				}
				p.types = append(p.types, v)
			case 2:
				v, err := decodePprofSample(payload)
				if err != nil {
					return err
				}
				p.samples = append(p.samples, v)
			case 4:
				v, err := decodePprofLocation(payload)
				if err != nil {
					return err
				}
				p.locations = append(p.locations, v)
			case 5:
				v, err := decodePprofFunction(payload)
				if err != nil {
					return err
				}
				p.functions = append(p.functions, v)
			case 6:
				if !utf8.Valid(payload) {
					return errors.New("invalid UTF-8 in pprof string table")
				}
				p.strings = append(p.strings, string(payload))
			}
		case 10:
			if wire != 0 {
				return errors.New("pprof duration has the wrong wire type")
			}
			v, used, err := readPprofVarint(buf)
			if err != nil {
				return err
			}
			p.durationNanos = int64(v)
			buf = buf[used:]
		default:
			used, err := skipPprofField(buf, wire)
			if err != nil {
				return err
			}
			buf = buf[used:]
		}
	}
	return nil
}

func decodePprofValueType(buf []byte) (pprofValueType, error) {
	var v pprofValueType
	for len(buf) > 0 {
		field, wire, n, err := readPprofKey(buf)
		if err != nil {
			return v, err
		}
		buf = buf[n:]
		if field != 1 && field != 2 {
			used, err := skipPprofField(buf, wire)
			if err != nil {
				return v, err
			}
			buf = buf[used:]
			continue
		}
		if wire != 0 {
			return v, fmt.Errorf("pprof value type field %d has the wrong wire type", field)
		}
		value, used, err := readPprofVarint(buf)
		if err != nil {
			return v, err
		}
		buf = buf[used:]
		if field == 1 {
			v.kind = int64(value)
		} else {
			v.unit = int64(value)
		}
	}
	return v, nil
}

func decodePprofPackedInts(payload []byte, numbers *int, out *[]uint64) error {
	for len(payload) > 0 {
		v, n, err := readPprofVarint(payload)
		if err != nil {
			return err
		}
		payload = payload[n:]
		*numbers++
		if *numbers > maxPprofNumbers {
			return errors.New("too many pprof sample entries")
		}
		*out = append(*out, v)
	}
	return nil
}

func decodePprofSample(buf []byte) (pprofSample, error) {
	var s pprofSample
	numbers := 0
	for len(buf) > 0 {
		field, wire, n, err := readPprofKey(buf)
		if err != nil {
			return s, err
		}
		buf = buf[n:]
		if field != 1 && field != 2 {
			used, err := skipPprofField(buf, wire)
			if err != nil {
				return s, err
			}
			buf = buf[used:]
			continue
		}
		var vals []uint64
		if wire == 0 {
			v, used, err := readPprofVarint(buf)
			if err != nil {
				return s, err
			}
			buf = buf[used:]
			numbers++
			if numbers > maxPprofNumbers {
				return s, errors.New("too many pprof sample entries")
			}
			vals = []uint64{v}
		} else if wire == 2 {
			payload, used, err := readPprofBytes(buf)
			if err != nil {
				return s, err
			}
			buf = buf[used:]
			if err := decodePprofPackedInts(payload, &numbers, &vals); err != nil {
				return s, err
			}
		} else {
			return s, errors.New("invalid pprof sample field")
		}
		if field == 1 {
			if len(s.locations)+len(vals) > maxPprofStack {
				return s, fmt.Errorf("pprof stack exceeds %d frames", maxPprofStack)
			}
			s.locations = append(s.locations, vals...)
		} else {
			for _, v := range vals {
				s.values = append(s.values, int64(v))
			}
			if len(s.values) > maxPprofRows {
				return s, errors.New("too many pprof sample values")
			}
		}
	}
	return s, nil
}

func decodePprofLocation(buf []byte) (pprofLocation, error) {
	var l pprofLocation
	for len(buf) > 0 {
		field, wire, n, err := readPprofKey(buf)
		if err != nil {
			return l, err
		}
		buf = buf[n:]
		switch field {
		case 1:
			if wire != 0 {
				return l, errors.New("pprof location id has the wrong wire type")
			}
			v, used, err := readPprofVarint(buf)
			if err != nil {
				return l, err
			}
			l.id = v
			buf = buf[used:]
		case 4:
			if wire != 2 {
				return l, errors.New("pprof line has the wrong wire type")
			}
			payload, used, err := readPprofBytes(buf)
			if err != nil {
				return l, err
			}
			buf = buf[used:]
			line, err := decodePprofLine(payload)
			if err != nil {
				return l, err
			}
			l.lines = append(l.lines, line)
			if len(l.lines) > maxPprofStack {
				return l, fmt.Errorf("pprof stack exceeds %d frames", maxPprofStack)
			}
		default:
			used, err := skipPprofField(buf, wire)
			if err != nil {
				return l, err
			}
			buf = buf[used:]
		}
	}
	return l, nil
}

func decodePprofLine(buf []byte) (pprofLine, error) {
	var l pprofLine
	for len(buf) > 0 {
		field, wire, n, err := readPprofKey(buf)
		if err != nil {
			return l, err
		}
		buf = buf[n:]
		if (field != 1 && field != 2) || wire != 0 {
			if (field == 1 || field == 2) && wire != 0 {
				return l, fmt.Errorf("pprof line field %d has the wrong wire type", field)
			}
			used, err := skipPprofField(buf, wire)
			if err != nil {
				return l, err
			}
			buf = buf[used:]
			continue
		}
		v, used, err := readPprofVarint(buf)
		if err != nil {
			return l, err
		}
		buf = buf[used:]
		if field == 1 {
			l.function = v
		} else {
			l.line = int64(v)
		}
	}
	return l, nil
}

func decodePprofFunction(buf []byte) (pprofFunction, error) {
	var f pprofFunction
	for len(buf) > 0 {
		field, wire, n, err := readPprofKey(buf)
		if err != nil {
			return f, err
		}
		buf = buf[n:]
		if field != 1 && field != 2 && field != 4 && field != 5 {
			used, err := skipPprofField(buf, wire)
			if err != nil {
				return f, err
			}
			buf = buf[used:]
			continue
		}
		if wire != 0 {
			return f, fmt.Errorf("pprof function field %d has the wrong wire type", field)
		}
		v, used, err := readPprofVarint(buf)
		if err != nil {
			return f, err
		}
		buf = buf[used:]
		switch field {
		case 1:
			f.id = v
		case 2:
			f.name = int64(v)
		case 4:
			f.filename = int64(v)
		case 5:
			f.start = int64(v)
		}
	}
	return f, nil
}

// safePprofLabel keeps Markdown table cells and control characters out of reports. Profiler
// symbols are untrusted input even when they came from a local file.
func safePprofLabel(label string) bool {
	if strings.ContainsAny(label, "`|") {
		return false
	}
	for _, r := range label {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			return false
		}
	}
	return true
}

var pprofDependencyDirs = map[string]bool{
	"node_modules": true, "site-packages": true, "dist-packages": true,
	".venv": true, "venv": true, "vendor": true, "gems": true,
}

// localPprofFile resolves a producer path only when it names a real source file inside root.
// Matching by basename would credit an unrelated file with time spent in a library.
func localPprofFile(root, filename, prefix string, exts map[string]bool) (string, bool) {
	raw := filename
	if walk.IsFileURL(raw) {
		if !walk.IsLocalFileURL(raw) {
			return "", false
		}
		decoded, ok := walk.FileURLPath(raw, root)
		if !ok {
			return "", false
		}
		raw = decoded
	}
	if strings.HasPrefix(raw, "//") || strings.HasPrefix(raw, `\\`) || !safePprofLabel(raw) {
		return "", false
	}
	// Reject foreign URL schemes. A colon without :// remains a valid Unix filename byte.
	if i := strings.Index(raw, "://"); i > 0 && !strings.Contains(raw[:i], "/") && !walk.HasDrive(raw) {
		return "", false
	}
	nativeSlash := runtime.GOOS == "windows" || walk.HasDrive(raw) || (prefix != "" && walk.HasDrive(prefix))
	clean := func(s string) string {
		if nativeSlash {
			return strings.ReplaceAll(s, `\`, "/")
		}
		return s
	}
	cleanRaw := clean(raw)
	cleanPrefix := clean(prefix)
	cleanRoot := clean(root)
	cleanRoot = strings.TrimSuffix(cleanRoot, "/")
	var rel string
	if prefix != "" {
		cleanPrefix = strings.TrimSuffix(cleanPrefix, "/")
		switch {
		case cleanRaw == cleanPrefix:
			return "", false
		case strings.HasPrefix(cleanRaw, cleanPrefix+"/"):
			rel = strings.TrimPrefix(cleanRaw, cleanPrefix+"/")
		default:
			return "", false
		}
	} else if strings.HasPrefix(cleanRaw, "/") || walk.HasDrive(cleanRaw) {
		if !strings.HasPrefix(cleanRaw, cleanRoot+"/") {
			return "", false
		}
		rel = strings.TrimPrefix(cleanRaw, cleanRoot+"/")
	} else {
		if runtime.GOOS == "windows" && walk.HasDrive(cleanRaw) {
			return "", false
		}
		rel = cleanRaw
	}
	if rel == "" || strings.HasPrefix(rel, "/") || walk.HasDrive(rel) {
		return "", false
	}
	for _, part := range strings.Split(rel, "/") {
		if part == ".." {
			return "", false
		}
	}
	rel = path.Clean(rel)
	if rel == "." || strings.HasPrefix(rel, "../") {
		return "", false
	}
	ext := strings.TrimPrefix(path.Ext(rel), ".")
	if !exts[ext] {
		return "", false
	}
	target, err := filepath.EvalSymlinks(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return "", false
	}
	relTarget, err := filepath.Rel(root, target)
	if err != nil || relTarget == ".." || strings.HasPrefix(relTarget, ".."+string(filepath.Separator)) {
		return "", false
	}
	info, err := os.Stat(target)
	if err != nil || !info.Mode().IsRegular() {
		return "", false
	}
	key := filepath.ToSlash(relTarget)
	targetExt := strings.TrimPrefix(path.Ext(key), ".")
	if !exts[targetExt] || !safePprofLabel(key) || strings.HasPrefix(key, "<") || strings.HasPrefix(key, "~") {
		return "", false
	}
	if walk.HasDrive(key) {
		return "", false
	}
	for _, part := range strings.Split(key, "/") {
		if pprofDependencyDirs[part] {
			return "", false
		}
	}
	return key, true
}

func pprofString(p pprofProfile, index int64) (string, error) {
	if index < 0 || uint64(index) >= uint64(len(p.strings)) {
		return "", errors.New("invalid pprof string index")
	}
	return p.strings[index], nil
}

func goProfileName(full string) string {
	tail := full
	if i := strings.LastIndex(tail, "/"); i >= 0 {
		tail = tail[i+1:]
	}
	rest := tail
	if i := strings.Index(rest, "."); i >= 0 {
		rest = rest[i+1:]
	}
	parts := strings.Split(rest, ".")
	last := parts[len(parts)-1]
	if len(parts) >= 2 && strings.HasPrefix(last, "func") && len(last) > 4 {
		digits := true
		for _, r := range last[4:] {
			if r < '0' || r > '9' {
				digits = false
				break
			}
		}
		if digits {
			return "(anonymous) in " + parts[len(parts)-2]
		}
	}
	return last
}

func importedPprof(root string, p pprofProfile, exts map[string]bool, goLang bool, prefix string) (Report, error) {
	if len(p.strings) == 0 || p.strings[0] != "" {
		return Report{}, errors.New("invalid pprof string table")
	}
	cpuColumn := -1
	for i, ty := range p.types {
		kind, err := pprofString(p, ty.kind)
		if err != nil {
			return Report{}, err
		}
		unit, err := pprofString(p, ty.unit)
		if err != nil {
			return Report{}, err
		}
		if kind == "cpu" && unit == "nanoseconds" {
			if cpuColumn >= 0 {
				return Report{}, errors.New("ambiguous CPU sample columns")
			}
			cpuColumn = i
		}
	}
	if cpuColumn < 0 {
		return Report{}, errors.New("expected a pprof CPU profile with cpu/nanoseconds samples")
	}

	// A producer may omit function.start_line. Group a function's PCs at its earliest known
	// line instead of creating a separate hot row for every sampled PC.
	earliest := make(map[uint64]int, len(p.functions))
	for _, loc := range p.locations {
		for _, line := range loc.lines {
			if line.line > 0 && line.line <= math.MaxInt {
				at := int(line.line)
				if old, ok := earliest[line.function]; !ok || at < old {
					earliest[line.function] = at
				}
			}
		}
	}
	locations := make(map[uint64][]pprofLine, len(p.locations))
	for _, loc := range p.locations {
		if loc.id == 0 {
			return Report{}, errors.New("invalid or duplicate pprof location id")
		}
		if _, exists := locations[loc.id]; exists {
			return Report{}, errors.New("invalid or duplicate pprof location id")
		}
		locations[loc.id] = loc.lines
	}

	type internKey struct {
		file, name string
		line       int
	}
	intern := make(map[internKey]int)
	frames := make([]*pprofFrame, 0, len(p.functions))
	symbols := make(map[uint64]*pprofFrame, len(p.functions))
	files := make(map[int64]*string, len(p.functions))
	symbolBudget := 128 * 1024 * 1024
	for _, fn := range p.functions {
		if fn.id == 0 {
			return Report{}, errors.New("invalid or duplicate pprof function id")
		}
		if _, exists := symbols[fn.id]; exists {
			return Report{}, errors.New("invalid or duplicate pprof function id")
		}
		name, err := pprofString(p, fn.name)
		if err != nil {
			return Report{}, err
		}
		filename, err := pprofString(p, fn.filename)
		if err != nil {
			return Report{}, err
		}
		if len(name) > 16384 || len(filename) > 4096 || !safePprofLabel(name) || !safePprofLabel(filename) {
			return Report{}, errors.New("invalid pprof symbol or path")
		}
		filePtr, cached := files[fn.filename]
		if !cached {
			var resolved string
			if key, ok := localPprofFile(root, filename, prefix, exts); ok {
				resolved = key
			}
			filePtr = &resolved
			files[fn.filename] = filePtr
		}
		pathLen := len(filename)
		if filePtr != nil && len(*filePtr) > pathLen {
			pathLen = len(*filePtr)
		}
		symbolBudget -= len(name) + pathLen + 64
		if symbolBudget < 0 {
			return Report{}, errors.New("pprof symbol table too large")
		}
		if *filePtr == "" || name == "" {
			symbols[fn.id] = nil
			continue
		}
		frameName := name
		if goLang {
			frameName = goProfileName(name)
		}
		line := earliest[fn.id]
		if fn.start > 0 {
			if fn.start > math.MaxInt {
				line = math.MaxInt
			} else {
				line = int(fn.start)
			}
		}
		key := internKey{file: *filePtr, name: frameName, line: line}
		id, ok := intern[key]
		if !ok {
			id = len(frames)
			intern[key] = id
			frames = append(frames, &pprofFrame{id: id, file: key.file, name: key.name, line: key.line})
		}
		symbols[fn.id] = frames[id]
	}

	acc := make(map[int]*pprofAcc)
	callers := make(map[pprofEdge]float64)
	edgeBudget := 128 * 1024 * 1024
	framesLeft := maxPprofFrames
	totalMS := 0.0
	var stack []*pprofFrame
	for _, sample := range p.samples {
		if len(sample.values) != len(p.types) {
			return Report{}, errors.New("wrong number of pprof sample values")
		}
		ns := sample.values[cpuColumn]
		if ns < 0 {
			return Report{}, errors.New("negative CPU samples cannot be ranked")
		}
		stack = stack[:0]
		// Locations and their lines are leaf first. Keep unresolved frames in place so a caller
		// never inherits time that was actually spent below it in a library.
		for _, id := range sample.locations {
			lines, ok := locations[id]
			if !ok {
				return Report{}, errors.New("unknown pprof location")
			}
			depth := len(lines)
			if depth == 0 {
				depth = 1
			}
			if len(stack)+depth > maxPprofStack {
				return Report{}, fmt.Errorf("pprof stack exceeds %d frames", maxPprofStack)
			}
			framesLeft -= depth
			if framesLeft < 0 {
				return Report{}, errors.New("too many expanded pprof frames")
			}
			if len(lines) == 0 {
				stack = append(stack, nil)
				continue
			}
			for _, line := range lines {
				frame, ok := symbols[line.function]
				if !ok {
					return Report{}, errors.New("unknown pprof function")
				}
				stack = append(stack, frame)
			}
		}
		if ns == 0 {
			continue
		}
		ms := float64(ns) / 1_000_000.0
		totalMS += ms
		// Walk root first, charging each distinct function once per sample to its nearest named
		// caller. Recursive visits keep named set to themselves and add no self-edge.
		seen := make(map[int]struct{}, len(stack))
		var named *pprofFrame
		for i := len(stack) - 1; i >= 0; i-- {
			frame := stack[i]
			if frame == nil {
				continue
			}
			var caller *pprofFrame
			if named != nil && named.id != frame.id {
				caller = named
			}
			if _, ok := seen[frame.id]; !ok {
				seen[frame.id] = struct{}{}
				a := acc[frame.id]
				if a == nil {
					a = &pprofAcc{}
					acc[frame.id] = a
				}
				a.total += ms
				if caller != nil {
					edge := pprofEdge{function: frame.id, caller: caller.id}
					if _, exists := callers[edge]; !exists {
						edgeBudget -= len(caller.file) + len(caller.name) + 128
						if edgeBudget < 0 {
							return Report{}, errors.New("pprof caller table too large")
						}
					}
					callers[edge] += ms
				}
			}
			if !strings.HasPrefix(frame.name, "(anonymous)") {
				named = frame
			}
		}
		if len(stack) > 0 && stack[0] != nil {
			leaf := stack[0]
			a := acc[leaf.id]
			if a == nil {
				a = &pprofAcc{}
				acc[leaf.id] = a
			}
			a.self += ms
		}
	}
	if totalMS <= 0 {
		return Report{}, errors.New("pprof contains no positive CPU samples")
	}
	if len(acc) == 0 {
		return Report{}, errors.New("no sampled functions matched files in this repository. Check --lang and --strip-prefix and export a symbolized CPU profile")
	}

	byFunction := make(map[int][]pprofEdge)
	for edge := range callers {
		byFunction[edge.function] = append(byFunction[edge.function], edge)
	}
	repoSelf := 0.0
	hot := make([]Hot, 0, len(acc))
	for id, a := range acc {
		repoSelf += a.self
		if a.total/totalMS < minPprofHotShare {
			continue
		}
		frame := frames[id]
		h := Hot{
			Function: frame.name,
			File:     frame.file,
			Line:     frame.line,
			SelfMS:   a.self,
			TotalMS:  a.total,
			Share:    a.self / totalMS * 100,
			TotalPct: a.total / totalMS * 100,
		}
		for _, edge := range byFunction[id] {
			caller := frames[edge.caller]
			h.Callers = append(h.Callers, Caller{
				Function: caller.name,
				File:     caller.file,
				Line:     caller.line,
				TotalMS:  callers[edge],
			})
		}
		sort.Slice(h.Callers, func(i, j int) bool {
			if h.Callers[i].TotalMS != h.Callers[j].TotalMS {
				return h.Callers[i].TotalMS > h.Callers[j].TotalMS
			}
			if h.Callers[i].Function != h.Callers[j].Function {
				return h.Callers[i].Function < h.Callers[j].Function
			}
			if h.Callers[i].File != h.Callers[j].File {
				return h.Callers[i].File < h.Callers[j].File
			}
			return h.Callers[i].Line < h.Callers[j].Line
		})
		if len(h.Callers) > maxPprofCallers {
			h.Callers = h.Callers[:maxPprofCallers]
		}
		hot = append(hot, h)
	}
	// Rank by inclusive CPU time, as a sampled profile is read: a hot callee is not hidden by
	// its caller's self time. Ties stay deterministic across map iteration orders.
	sort.Slice(hot, func(i, j int) bool {
		if hot[i].TotalMS != hot[j].TotalMS {
			return hot[i].TotalMS > hot[j].TotalMS
		}
		if hot[i].SelfMS != hot[j].SelfMS {
			return hot[i].SelfMS > hot[j].SelfMS
		}
		if hot[i].File != hot[j].File {
			return hot[i].File < hot[j].File
		}
		if hot[i].Line != hot[j].Line {
			return hot[i].Line < hot[j].Line
		}
		return hot[i].Function < hot[j].Function
	})
	repoPct := 0.0
	if repoSelf > 0 {
		repoPct = math.Min(100, 100*repoSelf/totalMS)
	}
	var duration *float64
	if p.durationNanos > 0 {
		ms := float64(p.durationNanos) / 1_000_000.0
		duration = &ms
	}
	warnings := []string{
		"Percentages use sampled CPU time. Wait time and call counts are unavailable in CPU samples.",
	}
	if duration == nil {
		warnings = append(warnings, "The export has no wall duration. Check the recording interval before trusting the ranking.")
	} else if *duration < shortPprofRunMS {
		warnings = append(warnings, "The wall duration is short. Profile a longer workload before trusting the ranking.")
	}
	seconds := 0.0
	if duration != nil {
		seconds = *duration / 1000
	}
	rep := Report{
		Seconds: seconds,
		TotalMS: totalMS,
		RepoPct: repoPct,
		Samples: len(p.samples),
		Hot:     hot,
		Nesting: &Nesting{
			Status: nestingUnknown,
			Reason: "sampled CPU stacks omit unsampled calls and cannot prove nesting",
		},
		Pprof: &PprofInfo{
			DurationMS: duration,
			SampleType: "cpu/nanoseconds",
			Warnings:   warnings,
		},
		Notes: warnings,
	}
	return rep, nil
}

func pprofExtensions(root, language string) (map[string]bool, bool, error) {
	all := map[string][]string{
		"typescript": {"ts", "mts", "cts", "js", "mjs", "cjs", "tsx", "jsx"},
		"tsx":        {"ts", "mts", "cts", "js", "mjs", "cjs", "tsx", "jsx"},
		"javascript": {"js", "mjs", "cjs", "ts", "mts", "cts", "tsx", "jsx"},
		"python":     {"py", "pyi"},
		"ruby":       {"rb", "rake"},
		"java":       {"java"},
		"c":          {"c", "h"},
		"cpp":        {"cc", "cpp", "cxx", "hpp", "hh", "h"},
		"php":        {"php"},
		"kotlin":     {"kt", "kts"},
		"csharp":     {"cs"},
		"powershell": {"ps1", "psm1"},
		"rust":       {"rs"},
		"swift":      {"swift"},
		"lua":        {"lua"},
		"scala":      {"scala", "sc"},
		"bash":       {"sh", "bash"},
		"elixir":     {"ex", "exs"},
		"go":         {"go"},
	}
	aliases := map[string]string{
		"ts": "typescript", "js": "javascript", "py": "python", "rb": "ruby",
		"c++": "cpp", "c#": "csharp", "cs": "csharp", "ps": "powershell",
		"sh": "bash", "shell": "bash", "golang": "go", "kt": "kotlin",
	}
	requested := strings.ToLower(strings.TrimSpace(language))
	if requested != "" {
		if canonical, ok := aliases[requested]; ok {
			requested = canonical
		}
		exts, ok := all[requested]
		if !ok {
			return nil, false, fmt.Errorf("unknown language %q for pprof import", language)
		}
		return pprofExtensionSet(exts), requested == "go", nil
	}
	// Reuse the plan's language discovery. Multi-language repositories match each detected source
	// language; an explicit --lang selects one view when that matters.
	report, err := analyze.Run(root)
	if err != nil {
		return nil, false, fmt.Errorf("could not detect project language for pprof. Specify --lang: %w", err)
	}
	exts := make(map[string]bool)
	goLang := false
	for _, name := range strings.Split(report.Language, "+") {
		name = strings.ToLower(strings.TrimSpace(name))
		if canonical, ok := aliases[name]; ok {
			name = canonical
		}
		if list, ok := all[name]; ok {
			for _, ext := range list {
				exts[ext] = true
			}
			goLang = goLang || name == "go"
		}
	}
	if len(exts) == 0 {
		return nil, false, errors.New("could not detect project language for pprof. Specify --lang")
	}
	return exts, goLang, nil
}

func pprofExtensionSet(list []string) map[string]bool {
	out := make(map[string]bool, len(list))
	for _, ext := range list {
		out[ext] = true
	}
	return out
}
