package diff

import (
	"bufio"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

// LiteralsResult is the gate's recorded-literal check. Detail says what was found, or why
// the check could not inspect the original source.
type LiteralsResult struct {
	Passed  bool
	Detail  string
	Checked bool
}

const (
	literalMinString = 8
	literalMinDigits = 5
	literalFailAt    = 3
)

type literalRecorded struct {
	strings map[string]bool
	numbers map[uint64]bool
}

type literalFinding struct {
	key  string
	show string
	at   string
}

var literalNumberPatternOnce sync.Once
var literalNumberPatternRE *regexp.Regexp

// literalNumberPattern compiles once on first use; zero-value vars keep this package init-task free.
func literalNumberPattern() *regexp.Regexp {
	literalNumberPatternOnce.Do(func() { literalNumberPatternRE = regexp.MustCompile(`-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?`) })
	return literalNumberPatternRE
}

// RecordedLiterals is the Go form of upstream gate.rs's literals check. It looks for recorded
// values written into the port as literals although the original never spells them out, and
// for port code that names the recording itself. A line marked
// `// recorded-literal: <reason>` is exempt, but three exemptions are a table, not an exception.
//
// The check needs the original source to avoid flagging constants the original legitimately
// contains. Those files are resolved from the manifest's unit and files against the crate's
// ancestors, because Go crates do not store the original root in golang-anything.json. When no
// original source can be found, Checked is false and the check passes without pretending to
// have inspected it.
func RecordedLiterals(crateDir string) LiteralsResult {
	recorded, err := readLiteralRecording(crateDir)
	if err != nil || len(recorded.strings) == 0 && len(recorded.numbers) == 0 {
		return LiteralsResult{Passed: true, Detail: "no recorded values to compare"}
	}
	originals, ok := originalLiteralSources(crateDir)
	if !ok {
		return LiteralsResult{Passed: true, Detail: "not checked: original source was not found"}
	}
	original := strings.Join(originals, "\n")
	originalNumbers := map[uint64]bool{}
	for _, text := range originals {
		for _, n := range literalNumberPattern().FindAllString(text, -1) {
			if bits, _, ok := literalNumber(n); ok {
				originalNumbers[bits] = true
			}
		}
	}
	inOriginal := func(s string) bool {
		if strings.Contains(original, s) {
			return true
		}
		for _, escaped := range []string{strconv.Quote(s)[1 : len(strconv.Quote(s))-1], jsonEscapeLiteral(s)} {
			if strings.Contains(original, escaped) {
				return true
			}
		}
		return false
	}

	shown := map[string]literalFinding{}
	exempted := map[string]bool{}
	bare := 0
	var reads []string
	files := literalGoFiles(crateDir)
	for _, path := range files {
		rel, err := filepath.Rel(crateDir, path)
		if err != nil {
			rel = path
		}
		name := filepath.ToSlash(rel)
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
		if err != nil {
			continue
		}
		marks := literalMarkers(fset, f)
		foundOn := func(key, text string, line int) {
			if marks[line] != "" {
				exempted[key] = true
				return
			}
			if _, ok := shown[key]; !ok {
				shown[key] = literalFinding{key: key, show: shortLiteral(text), at: fmt.Sprintf("%s:%d", name, line)}
			}
		}
		checkString := func(s string, line int) {
			for _, recordingFile := range []string{"cases.jsonl", "known-diffs.json", "recorded-from.json"} {
				if strings.Contains(s, recordingFile) {
					reads = append(reads, fmt.Sprintf("%s:%d", name, line))
					break
				}
			}
			if recorded.strings[s] && !inOriginal(s) {
				foundOn("s"+s, s, line)
			}
			if len([]rune(s)) >= 60 {
				for value := range recorded.strings {
					if len([]rune(value)) < len([]rune(s)) && strings.Contains(s, value) && !inOriginal(value) {
						foundOn("s"+value, value, line)
					}
				}
			}
		}
		checkNumber := func(raw string, line int) {
			bits, digits, ok := literalNumber(raw)
			if !ok || digits < literalMinDigits || literalWellKnown(raw) {
				return
			}
			unsigned := strings.TrimPrefix(raw, "-")
			if recorded.numbers[bits] && !strings.Contains(original, unsigned) && !originalNumbers[bits] {
				foundOn(fmt.Sprintf("n%d", bits), raw, line)
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.BasicLit:
				line := fset.Position(x.Pos()).Line
				switch x.Kind {
				case token.STRING:
					if s, err := strconv.Unquote(x.Value); err == nil {
						checkString(s, line)
					}
				case token.INT, token.FLOAT:
					checkNumber(x.Value, line)
				}
			case *ast.BinaryExpr:
				if x.Op == token.ADD {
					if s, ok := constantString(x); ok {
						checkString(s, fset.Position(x.Pos()).Line)
					}
				}
			case *ast.UnaryExpr:
				if x.Op == token.SUB {
					if lit, ok := x.X.(*ast.BasicLit); ok && (lit.Kind == token.INT || lit.Kind == token.FLOAT) {
						checkNumber("-"+lit.Value, fset.Position(x.Pos()).Line)
					}
				}
			}
			return true
		})
		for line, m := range marks {
			if m == "" {
				bare++
				_ = line
			}
		}
	}

	listed := make([]string, 0, len(shown))
	for _, f := range shown {
		listed = append(listed, fmt.Sprintf("%s (%s)", f.show, f.at))
	}
	sort.Strings(listed)
	if len(listed) > 5 {
		listed = append(listed[:5], fmt.Sprintf("%d more", len(listed)-5))
	}
	reading := ""
	if len(reads) > 0 {
		sort.Strings(reads)
		reading = "the port names the recording (" + strings.Join(reads, ", ") + "): compute results, never look them up"
	}
	passed := true
	detail := "no recorded values written into the port"
	switch {
	case len(reads) > 0:
		passed = false
		detail = reading
	case len(shown) >= literalFailAt:
		passed = false
		detail = fmt.Sprintf("%d recorded values are written into the port, and the original spells out none of them: %s",
			len(shown), strings.Join(listed, ", "))
	case len(exempted) >= literalFailAt:
		passed = false
		detail = fmt.Sprintf("%d recorded values are written into the port under // recorded-literal: markers, and the original spells out none of them: a marker excuses a constant the original takes from a library, not a table of results",
			len(exempted))
	case len(shown) > 0:
		detail = fmt.Sprintf("%d recorded value(s) written into the port that the original never spells out: %s; compute them unless the original takes them from a library (then mark the line // recorded-literal: <reason>)",
			len(shown), strings.Join(listed, ", "))
	}
	if len(exempted) > 0 {
		detail += fmt.Sprintf("; %d exempted by // recorded-literal: (the marker excuses at most %d)", len(exempted), literalFailAt-1)
	}
	if bare > 0 {
		detail += fmt.Sprintf("; %d // recorded-literal: marker(s) without a reason excuse nothing", bare)
	}
	return LiteralsResult{Passed: passed, Detail: detail, Checked: true}
}

func readLiteralRecording(crateDir string) (literalRecorded, error) {
	r := literalRecorded{strings: map[string]bool{}, numbers: map[uint64]bool{}}
	f, err := os.Open(filepath.Join(crateDir, "cases.jsonl"))
	if err != nil {
		return r, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 64*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		dec := json.NewDecoder(strings.NewReader(line))
		dec.UseNumber()
		var obj map[string]any
		if err := dec.Decode(&obj); err != nil {
			continue
		}
		for key, value := range obj {
			switch key {
			case "fn", "class", "module", "error", "error_type", "panic", "skip", "path":
				continue
			}
			addLiteralValue(&r, value)
		}
	}
	return r, sc.Err()
}

func addLiteralValue(r *literalRecorded, value any) {
	switch v := value.(type) {
	case string:
		if len([]rune(v)) >= literalMinString {
			r.strings[v] = true
		}
	case json.Number:
		if f, err := strconv.ParseFloat(string(v), 64); err == nil {
			r.numbers[math.Float64bits(f+0)] = true
		}
	case []any:
		for _, item := range v {
			addLiteralValue(r, item)
		}
	case map[string]any:
		if s, ok := v["$float"].(string); ok {
			if f, err := strconv.ParseFloat(s, 64); err == nil && !math.IsInf(f, 0) && !math.IsNaN(f) {
				r.numbers[math.Float64bits(f+0)] = true
			}
		}
		for key, item := range v {
			if key == "error" || key == "error_type" {
				continue
			}
			addLiteralValue(r, item)
		}
	}
}

func literalNumber(raw string) (uint64, int, bool) {
	number := strings.ReplaceAll(raw, "_", "")
	f, err := strconv.ParseFloat(number, 64)
	if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
		return 0, 0, false
	}
	mantissa := number
	if i := strings.IndexAny(mantissa, "eE"); i >= 0 {
		mantissa = mantissa[:i]
	}
	digits := make([]rune, 0, len(mantissa))
	for _, r := range mantissa {
		if unicode.IsDigit(r) {
			digits = append(digits, r)
		}
	}
	significant := strings.Trim(string(digits), "0")
	return math.Float64bits(f + 0), len([]rune(significant)), true
}

func literalWellKnown(raw string) bool {
	number := strings.ReplaceAll(raw, "_", "")
	number = strings.TrimPrefix(number, "-")
	if number != "" && strings.Trim(number, "0123456789") == "" {
		n, err := strconv.ParseUint(number, 10, 64)
		if err != nil {
			return false
		}
		ten := n
		for ten >= 10 && ten%10 == 0 {
			ten /= 10
		}
		if ten == 1 || n == math.MaxUint64 {
			return true
		}
		for _, x := range []uint64{n, n + 1, n - 1} {
			if x != 0 && x&(x-1) == 0 {
				return true
			}
		}
		return false
	}
	f, err := strconv.ParseFloat(number, 64)
	if err != nil {
		return false
	}
	for _, known := range []float64{math.MaxFloat64, math.SmallestNonzeroFloat64, 2.220446049250313e-16,
		float64(math.MaxFloat32), 1.1754943508222875e-38, 1.1920928955078125e-07} {
		if math.Abs((f-known)/known) < 1e-6 {
			return true
		}
	}
	return false
}

func literalMarkers(fset *token.FileSet, f *ast.File) map[int]string {
	marks := map[int]string{}
	for _, group := range f.Comments {
		for _, c := range group.List {
			text := c.Text
			offset := 0
			for _, line := range strings.Split(text, "\n") {
				cut := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(line, "//"), "/*"))
				if strings.HasPrefix(cut, "recorded-literal:") {
					reason := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(cut, "recorded-literal:"), "*/"))
					hasReason := false
					for _, r := range reason {
						if unicode.IsLetter(r) || unicode.IsDigit(r) {
							hasReason = true
							break
						}
					}
					if !hasReason {
						reason = ""
					}
					marks[fset.Position(c.Pos()).Line+offset] = reason
				}
				offset++
			}
		}
	}
	return marks
}

func shortLiteral(s string) string {
	runes := []rune(s)
	if len(runes) > 40 {
		runes = append(runes[:37], '.', '.', '.')
	}
	return strconv.Quote(string(runes))
}

func jsonEscapeLiteral(s string) string {
	b, err := json.Marshal(s)
	if err != nil || len(b) < 2 {
		return s
	}
	return string(b[1 : len(b)-1])
}

func literalGoFiles(crateDir string) []string {
	skip := map[string]bool{"cmd": true, "work": true, "vendor": true, ".git": true,
		".golang-anything": true, "node_modules": true, "__pycache__": true}
	var paths []string
	_ = filepath.WalkDir(crateDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if path != crateDir && skip[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
			if raw, err := os.ReadFile(path); err == nil && strings.Contains(string(raw[:min(len(raw), 512)]), "Code generated by golang-anything") {
				return nil
			}
			paths = append(paths, path)
		}
		return nil
	})
	sort.Strings(paths)
	return paths
}

func originalLiteralSources(crateDir string) ([]string, bool) {
	raw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		return nil, false
	}
	var manifest struct {
		Unit  string   `json:"unit"`
		Files []string `json:"files"`
	}
	if json.Unmarshal(raw, &manifest) != nil || manifest.Unit == "" {
		return nil, false
	}
	names := append([]string{manifest.Unit}, manifest.Files...)
	abs, err := filepath.Abs(crateDir)
	if err != nil {
		return nil, false
	}
	for root := filepath.Dir(abs); ; root = filepath.Dir(root) {
		var texts []string
		seen := map[string]bool{}
		for _, name := range names {
			name = filepath.FromSlash(name)
			if filepath.IsAbs(name) || strings.HasPrefix(filepath.Clean(name), "..") {
				continue
			}
			path := filepath.Join(root, name)
			if seen[path] {
				continue
			}
			seen[path] = true
			if data, err := os.ReadFile(path); err == nil {
				texts = append(texts, string(data))
			}
		}
		if len(texts) > 0 {
			return texts, true
		}
		parent := filepath.Dir(root)
		if parent == root {
			break
		}
	}
	return nil, false
}

// constantString folds a chain of string literals joined with +. The split spelling of one
// recorded value must not slip past the guard just because no single literal is long enough.
func constantString(expr ast.Expr) (string, bool) {
	switch x := expr.(type) {
	case *ast.BasicLit:
		if x.Kind != token.STRING {
			return "", false
		}
		s, err := strconv.Unquote(x.Value)
		return s, err == nil
	case *ast.BinaryExpr:
		if x.Op != token.ADD {
			return "", false
		}
		left, ok := constantString(x.X)
		if !ok {
			return "", false
		}
		right, ok := constantString(x.Y)
		if !ok {
			return "", false
		}
		return left + right, true
	}
	return "", false
}
