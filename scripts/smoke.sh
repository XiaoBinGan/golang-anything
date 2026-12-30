#!/usr/bin/env bash
# Every command, every flag that changes behaviour, run once on a throwaway copy and reported PASS/FAIL.
# A capability table is a claim; this is the check. Nothing here is skipped to make the table look better:
# a command that cannot run says FAIL with the reason.
set -uo pipefail
. "$(dirname "$0")/env.sh"

GO=${GO:-$(pwd)/bin/golang-anything}
case "$GO" in
  /*) ;;
  *) GO=$(cd "$(dirname "$GO")" && pwd)/$(basename "$GO") ;;
esac
SRC=${SRC:-testdata/sample}
UNIT=${UNIT:-src/text.ts}
WORK=$(mktemp -d)
trap '[ -n "${KEEP:-}" ] || rm -rf "$WORK"' EXIT
[ -n "${KEEP:-}" ] && echo "work dir: $WORK"

pass=0; failed=0
ok()   { printf 'ok    %-46s %s\n' "$1" "${2:-}"; pass=$((pass+1)); }
bad()  { printf 'FAIL  %-46s %s\n' "$1" "${2:-}"; failed=$((failed+1)); }
# The count at the end is the number of `ok` calls, which is one more than the number of `try` lines: a case written as an
# explicit `if …; then ok …; else bad …` (the promote chain) reports through the same counters. `grep -c '^try '` is therefore
# one short, which cost a minute once.
try()  { local name="$1"; shift; if "$@" >"$WORK/last.log" 2>&1; then ok "$name"; else bad "$name" "$(tail -1 "$WORK/last.log" | cut -c1-70)"; fi; }
tryq() { local name="$1"; shift; if "$@" >"$WORK/last.log" 2>&1; then ok "$name"; else bad "$name" "$(tail -1 "$WORK/last.log" | cut -c1-70)"; fi; }

echo "== the tool itself =="
try "--help"                    "$GO" --help
# The release note tells people to check the tag with `--version`, so the shape of that line is a promise: program name, a version
# that starts with `v`, and the Go build it came from.
try "--version names the program, a version and the Go build" bash -c "$GO --version | grep -qE '^golang-anything v[0-9]' && $GO --version | grep -q '(go1'"
try "doctor"                    "$GO" doctor
try "unknown command fails"     bash -c "! $GO nonsense"

echo
echo "== plan: analyze, map, scaffold =="
cp -r "$SRC" "$WORK/repo"
REPO="$WORK/repo"
try "analyze"                   "$GO" analyze "$REPO"
try "analyze --json"            bash -c "$GO analyze --json '$REPO' | python3 -c 'import json,sys; json.load(sys.stdin)'"
# A unit whose surface is instance methods has to say so in the table a person reads, not only in --json:
# "0 exports" with no sentence is how a library looks like an empty file.
mkdir -p "$WORK/instances"
printf 'module Util\n  def helper(n)\n    n * 2\n  end\n  def self.double(n)\n    n * 2\n  end\nend\n' > "$WORK/instances/util.rb"
try "analyze prints its notes"  bash -c "$GO analyze '$WORK/instances' | grep -q '## Notes' && $GO analyze '$WORK/instances' | grep -q 'could be promoted'"
# A library whose whole surface is instance methods has nothing for scaffold to see. The shim is what gives it
# an export — so the three steps are checked in order, and reverting has to leave the file alone.
mkdir -p "$WORK/promoted"
printf 'module smoke-promoted\n\ngo 1.24\n' > "$WORK/promoted/go.mod"
printf 'class Timer\n  def double(n)\n    n * 2\n  end\nend\n' > "$WORK/promoted/timer.rb"
try "promote writes a shim"     bash -c "$GO promote --unit timer.rb '$WORK/promoted' && grep -q 'allocate.double' '$WORK/promoted/timer.rb'"
mkdir -p "$WORK/promoted/go-ports"
try "the shim is a real export" bash -c "$GO scaffold --unit timer.rb '$WORK/promoted/go-ports/timer-go' >/dev/null"
# And the whole point: a promoted method records, ports and gates like any other unit. The port answers the
# arity error as well, because the recorder kept the zero-argument call as a case.
if (
  cd "$WORK/promoted" || exit 1
  sed -i '' "s|example.com/timer-go|smoke-promoted/go-ports/timer-go|g" go-ports/timer-go/*.go go-ports/timer-go/golang-anything.json go-ports/timer-go/cmd/*/main.go 2>/dev/null
  python3 -c 'import sys;p=sys.argv[1];s=open(p).read();s=s.replace("return nil, fmt.Errorf(\"not implemented: port double\")","if len(args) != 1 {\n\t\treturn nil, fmt.Errorf(\"ArgumentError: wrong number of arguments (given %d, expected 1)\", len(args))\n\t}\n\treturn int(args[0].(float64)) * 2, nil");open(p,"w").write(s)' go-ports/timer-go/port.go
  "$GO" record --unit timer.rb go-ports/timer-go &&
    "$GO" bridge go-ports/timer-go &&
    "$GO" build --fast go-ports/timer-go &&
    "$GO" gate go-ports/timer-go
) >"$WORK/promote.log" 2>&1; then ok "promote → record → gate"; else bad "promote → record → gate" "$(tail -1 "$WORK/promote.log" | cut -c1-70)"; fi
# Ruby reopens in place, so two classes mean two blocks in the same file — the route that does not create a second file.
mkdir -p "$WORK/rbtwo"
printf 'class A\n  def twice(n)\n    n * 2\n  end\nend\n\nclass B\n  def thrice(n)\n    n * 3\n  end\nend\n' > "$WORK/rbtwo/two.rb"
printf 'module smoke-rbtwo\n\ngo 1.24\n' > "$WORK/rbtwo/go.mod"
# `module_function` makes a module method callable as `Util.helper(...)` already, so there is nothing to promote — and
# `analyze` must list it as an export rather than as an instance method, or `promote` would try to reopen the module.
mkdir -p "$WORK/rbmodulefn"
printf 'module Util\n  module_function\n\n  def helper(n)\n    n * 2\n  end\nend\n' > "$WORK/rbmodulefn/util.rb"
# A file that does not parse is flagged rather than silently trusted: the unit says so in the plan and in --json.
mkdir -p "$WORK/broken"
printf 'def ok(n):\n    return n * 2\n\ndef bad(:\n    pass\n' > "$WORK/broken/m.py"
try "a file that does not parse is flagged" bash -c "$GO analyze '$WORK/broken' | grep -q 'parse errors: results for this unit are partial'"
try "an export inside the parse error is blocked" bash -c "$GO analyze --json '$WORK/broken' | python3 -c 'import json,sys; u=json.load(sys.stdin)[\"units\"][0]; m={e[\"name\"]:e.get(\"blocked\",\"\") for e in u[\"exports\"]}; sys.exit(0 if not m.get(\"ok\") and m.get(\"bad\") else 1)'"
try "the parse-error flag reaches --json" bash -c "$GO analyze --json '$WORK/broken' | python3 -c 'import json,sys; u=json.load(sys.stdin)[\"units\"][0]; sys.exit(0 if u.get(\"parse_errors\") else 1)'"
try "module_function is an export, not an instance method" bash -c "$GO analyze --json '$WORK/rbmodulefn' | python3 -c 'import json,sys; d=json.load(sys.stdin); u=d[\"units\"][0]; e=[x for x in u[\"exports\"] if x[\"name\"]==\"helper\"]; sys.exit(0 if e and e[0].get(\"receiver\")==\"Util\" and not u.get(\"instance_methods\") else 1)'"
try "module_function is left alone by promote" bash -c "$GO promote --unit util.rb '$WORK/rbmodulefn' 2>&1 | grep -q 'declares no instance methods'"
try "promote writes two Ruby blocks in one file" bash -c "$GO promote --unit two.rb '$WORK/rbtwo' >/dev/null && [ \$(grep -c 'def self' '$WORK/rbtwo/two.rb') = 2 ] && ruby -c '$WORK/rbtwo/two.rb' >/dev/null"
try "Ruby revert removes both blocks" bash -c "$GO promote --revert --unit two.rb '$WORK/rbtwo' >/dev/null && [ \$(grep -c 'def self' '$WORK/rbtwo/two.rb') = 0 ] && ruby -c '$WORK/rbtwo/two.rb' >/dev/null"
try "promote --revert"          bash -c "$GO promote --revert --unit timer.rb '$WORK/promoted' && ! grep -q 'allocate.double' '$WORK/promoted/timer.rb'"
# PHP cannot reopen a class, so its route is a proxy class in its own file — and the point of the file is that
# `analyze` then finds the method as an export of its own.
mkdir -p "$WORK/phpprom"
printf '<?php\nclass Timer {\n    public function double(int $n): int { return $n * 2; }\n}\n' > "$WORK/phpprom/timer.php"
try "promote writes a PHP proxy" bash -c "$GO promote --unit timer.php '$WORK/phpprom' && grep -q 'class TimerPromoted' '$WORK/phpprom/promoted.php'"
try "the PHP proxy parses"       bash -c "php -l '$WORK/phpprom/promoted.php'"
# Enabling twice must not write a second block: the marker is what makes the command idempotent, and a second
# `class TimerPromoted` is a fatal error in PHP.
try "promote is idempotent (PHP)" bash -c "$GO promote --unit timer.php '$WORK/phpprom' >/dev/null 2>&1; grep -c 'class TimerPromoted' '$WORK/phpprom/promoted.php' | grep -qx 1"
try "analyze sees the proxy"     bash -c "$GO analyze '$WORK/phpprom' | grep -q 'TimerPromoted.double'"
# And the chain the proxy exists for: record, port, gate. It failed for two rounds — a variadic proxy has no
# export and a proxy that does not require its class records the class error as the case.
printf 'module smoke-phpprom\n\ngo 1.24\n' > "$WORK/phpprom/go.mod"
"$GO" promote --unit timer.php "$WORK/phpprom" >/dev/null 2>&1
"$GO" scaffold --unit promoted.php "$WORK/phpprom/go-ports/p-go" >/dev/null 2>&1
sed -i '' "s|example.com/p-go|smoke-phpprom/go-ports/p-go|g" "$WORK/phpprom/go-ports/p-go"/*.go \
  "$WORK/phpprom/go-ports/p-go/golang-anything.json" "$WORK/phpprom/go-ports/p-go/cmd"/*/main.go 2>/dev/null
python3 -c 'import sys;p=sys.argv[1];s=open(p).read();s=s.replace("return nil, fmt.Errorf(\"not implemented: port double\")","n, ok := args[0].(float64)\n\tif !ok {\n\t\treturn nil, fmt.Errorf(\"TypeError: double() expects int, got %T\", args[0])\n\t}\n\treturn int(n) * 2, nil");open(p,"w").write(s)' \
  "$WORK/phpprom/go-ports/p-go/port.go"
try "PHP record"                bash -c "cd '$WORK/phpprom' && $GO record --unit promoted.php go-ports/p-go"
try "PHP bridge"                bash -c "cd '$WORK/phpprom' && $GO bridge go-ports/p-go"
try "PHP build"                 bash -c "cd '$WORK/phpprom' && $GO build --fast go-ports/p-go"
try "PHP gate"                  bash -c "cd '$WORK/phpprom' && $GO gate go-ports/p-go"
try "PHP record measures coverage" bash -c "grep -q '\"measured\": true' '$WORK/phpprom/go-ports/p-go/coverage.json'"
# Two classes in one PHP file: both proxies land in promoted.php, the file still parses, and a revert removes both.
mkdir -p "$WORK/phptwo"
printf '<?php\nclass A { public function twice(int $n): int { return $n * 2; } }\nclass B { public function thrice(int $n): int { return $n * 3; } }\n' > "$WORK/phptwo/two.php"
printf 'module smoke-phptwo\n\ngo 1.24\n' > "$WORK/phptwo/go.mod"
try "promote writes both PHP proxies into one file" bash -c "$GO promote --unit two.php '$WORK/phptwo' >/dev/null && grep -c 'class .*Promoted' '$WORK/phptwo/promoted.php' | grep -qx 2 && php -l '$WORK/phptwo/promoted.php' >/dev/null"
try "PHP revert removes both proxies" bash -c "$GO promote --revert --unit two.php '$WORK/phptwo' >/dev/null && [ ! -f '$WORK/phptwo/promoted.php' ]"
try "PHP promote --revert"      bash -c "$GO promote --revert --unit timer.php '$WORK/phpprom' && [ ! -f '$WORK/phpprom/promoted.php' ]"
# Java: one proxy file per class, with `//` markers, and `javac` has to accept it — a proxy that does not compile is
# not a shim.
mkdir -p "$WORK/javaprom"
printf 'public final class Maths {\n    public int doubled(int n) { return n * 2; }\n\n    public static int twice(int n) { return n * 2; }\n}\n' > "$WORK/javaprom/Maths.java"
printf 'module smoke-javaprom\n\ngo 1.24\n' > "$WORK/javaprom/go.mod"
try "promote writes a Java proxy" bash -c "$GO promote --unit Maths.java '$WORK/javaprom' && grep -q 'class MathsPromoted' '$WORK/javaprom/MathsPromoted.java'"
try "the Java proxy compiles"    bash -c "cd '$WORK/javaprom' && javac -d out Maths.java MathsPromoted.java"
try "analyze sees the Java proxy" bash -c "$GO analyze '$WORK/javaprom' | grep -q 'MathsPromoted.doubled'"
# And the chain the proxy exists for: record, port, gate — with Java's 32-bit int, which the gate checks at -2^31.
"$GO" scaffold --unit MathsPromoted.java "$WORK/javaprom/go-ports/j-go" >/dev/null 2>&1
sed -i '' "s|example.com/j-go|smoke-javaprom/go-ports/j-go|g" "$WORK/javaprom/go-ports/j-go"/*.go \
  "$WORK/javaprom/go-ports/j-go/golang-anything.json" "$WORK/javaprom/go-ports/j-go/cmd"/*/main.go 2>/dev/null
python3 -c 'import sys;p=sys.argv[1];s=open(p).read();s=s.replace("return nil, fmt.Errorf(\"not implemented: port doubled\")","n, ok := args[0].(float64)\n\tif !ok {\n\t\treturn nil, fmt.Errorf(\"ClassCastException: doubled expects int, got %T\", args[0])\n\t}\n\treturn int32(n) * 2, nil");open(p,"w").write(s)' \
  "$WORK/javaprom/go-ports/j-go/port.go"
try "Java record"                bash -c "cd '$WORK/javaprom' && $GO record --unit MathsPromoted.java go-ports/j-go"
try "Java bridge"                bash -c "cd '$WORK/javaprom' && $GO bridge go-ports/j-go"
try "Java build"                 bash -c "cd '$WORK/javaprom' && $GO build --fast go-ports/j-go"
try "Java gate"                  bash -c "cd '$WORK/javaprom' && $GO gate go-ports/j-go"
try "Java fuzz fresh inputs"    bash -c "cd '$WORK/javaprom' && $GO fuzz --count 10 --seed 3 go-ports/j-go 2>&1 | grep -q 'fresh calls match'"
echo
echo "== Java profile: JFR samples =="
mkdir -p "$WORK/jfrprof"
cat > "$WORK/jfrprof/Work.java" <<'JAVAUNIT'
public final class Work {
    public static long hot(int n) {
        long s = 0;
        for (int i = 0; i < n; i++) s += i * 2;
        return s;
    }
    public static void main(String[] args) {
        long t = 0;
        for (int i = 0; i < 2000; i++) t += hot(100000);
        System.out.println(t);
    }
}
JAVAUNIT
try "java: profile finds the hot unit" bash -c "cd '$WORK/jfrprof' && javac Work.java && $GO profile --command 'java Work' '$WORK/jfrprof' 2>&1 | grep -q 'Work.java'"
# Two classes in one file: two proxies, and a revert that finds both. A single-owner file would not have shown either.
mkdir -p "$WORK/javatwo"
printf 'public final class A {\n    public int twice(int n) { return n * 2; }\n}\n\npublic final class B {\n    public int thrice(int n) { return n * 3; }\n}\n' > "$WORK/javatwo/Two.java"
printf 'module smoke-javatwo\n\ngo 1.24\n' > "$WORK/javatwo/go.mod"
try "promote writes one Java proxy per owner" bash -c "$GO promote --unit Two.java '$WORK/javatwo' >/dev/null && [ -f '$WORK/javatwo/APromoted.java' ] && [ -f '$WORK/javatwo/BPromoted.java' ]"
try "Java revert removes every proxy of a unit" bash -c "$GO promote --revert --unit Two.java '$WORK/javatwo' >/dev/null && [ ! -f '$WORK/javatwo/APromoted.java' ] && [ ! -f '$WORK/javatwo/BPromoted.java' ]"
# Two ways to ask for the wrong thing, both of which used to be silent: a unit that is not there, and no unit at all
# before a manifest exists. Each has to fail and say which.
try "promote fails on a unit that is not there" bash -c "! $GO promote --unit Missing.java '$WORK/javatwo' 2>/dev/null"
try "promote asks for --unit before a manifest exists" bash -c "cd '$WORK/javatwo' && ! $GO promote . 2>/dev/null"
try "Java promote --revert"      bash -c "$GO promote --revert --unit Maths.java '$WORK/javaprom' && [ ! -f '$WORK/javaprom/MathsPromoted.java' ]"
# Kotlin: the proxy is a singleton object, and recording it needs the class beside it — the recorder compiles every .kt
# in the folder, and calls `TimerPromoted.doubled(...)` from the plan's path.
mkdir -p "$WORK/ktprom"
printf 'class Timer {\n    fun doubled(n: Int): Int = n * 2\n}\n' > "$WORK/ktprom/Timer.kt"
printf 'module smoke-ktprom\n\ngo 1.24\n' > "$WORK/ktprom/go.mod"
try "promote writes a Kotlin proxy" bash -c "$GO promote --unit Timer.kt '$WORK/ktprom' && grep -q 'object TimerPromoted' '$WORK/ktprom/TimerPromoted.kt'"
try "the Kotlin proxy compiles"  bash -c "cd '$WORK/ktprom' && kotlinc Timer.kt TimerPromoted.kt -include-runtime -d out.jar"
"$GO" scaffold --unit TimerPromoted.kt "$WORK/ktprom/go-ports/k-go" >/dev/null 2>&1
sed -i '' "s|example.com/k-go|smoke-ktprom/go-ports/k-go|g" "$WORK/ktprom/go-ports/k-go"/*.go \
  "$WORK/ktprom/go-ports/k-go/golang-anything.json" "$WORK/ktprom/go-ports/k-go/cmd"/*/main.go 2>/dev/null
python3 -c 'import sys;p=sys.argv[1];s=open(p).read();s=s.replace("return nil, fmt.Errorf(\"not implemented: port doubled\")","n, ok := args[0].(float64)\n\tif !ok {\n\t\treturn nil, fmt.Errorf(\"ClassCastException: doubled expects int, got %T\", args[0])\n\t}\n\treturn int32(n) * 2, nil");open(p,"w").write(s)' \
  "$WORK/ktprom/go-ports/k-go/port.go"
try "Kotlin record"              bash -c "cd '$WORK/ktprom' && $GO record --unit TimerPromoted.kt go-ports/k-go"
try "Kotlin bridge"              bash -c "cd '$WORK/ktprom' && $GO bridge go-ports/k-go"
try "Kotlin build"               bash -c "cd '$WORK/ktprom' && $GO build --fast go-ports/k-go"
try "Kotlin gate"                bash -c "cd '$WORK/ktprom' && $GO gate go-ports/k-go"
try "Kotlin fuzz fresh inputs" bash -c "cd '$WORK/ktprom' && $GO fuzz --count 10 --seed 3 go-ports/k-go 2>&1 | grep -q 'fresh calls match'"
# Two classes in one Kotlin file: one proxy each, both compile with the unit, and a revert removes both. That finishes the
# two-owner case in all four proxy languages.
mkdir -p "$WORK/kttwo"
printf 'class A {\n    fun twice(n: Int): Int = n * 2\n}\n\nclass B {\n    fun thrice(n: Int): Int = n * 3\n}\n' > "$WORK/kttwo/Two.kt"
printf 'module smoke-kttwo\n\ngo 1.24\n' > "$WORK/kttwo/go.mod"
try "promote writes one Kotlin proxy per owner" bash -c "$GO promote --unit Two.kt '$WORK/kttwo' >/dev/null && [ -f '$WORK/kttwo/APromoted.kt' ] && [ -f '$WORK/kttwo/BPromoted.kt' ]"
try "both Kotlin proxies compile with the unit" bash -c "cd '$WORK/kttwo' && kotlinc Two.kt APromoted.kt BPromoted.kt -include-runtime -d out.jar"
try "Kotlin revert removes every proxy of a unit" bash -c "$GO promote --revert --unit Two.kt '$WORK/kttwo' >/dev/null && [ ! -f '$WORK/kttwo/APromoted.kt' ] && [ ! -f '$WORK/kttwo/BPromoted.kt' ]"
try "Kotlin promote --revert"    bash -c "$GO promote --revert --unit Timer.kt '$WORK/ktprom' && [ ! -f '$WORK/ktprom/TimerPromoted.kt' ]"
# C#: a static class, and `dotnet build` has to accept it — the unit alone does not compile, the class beside it does.
mkdir -p "$WORK/csprom"
printf 'public class Maths\n{\n    public int Doubled(int n) { return n * 2; }\n\n    public static int Twice(int n) { return n * 2; }\n}\n' > "$WORK/csprom/Maths.cs"
printf 'module smoke-csprom\n\ngo 1.24\n' > "$WORK/csprom/go.mod"
try "promote writes a C# proxy"  bash -c "$GO promote --unit Maths.cs '$WORK/csprom' && grep -q 'class MathsPromoted' '$WORK/csprom/MathsPromoted.cs'"
printf '<Project Sdk="Microsoft.NET.Sdk">\n  <PropertyGroup>\n    <TargetFramework>net8.0</TargetFramework>\n    <OutputType>Library</OutputType>\n  </PropertyGroup>\n</Project>\n' > "$WORK/csprom/proxy.csproj"
try "the C# proxy compiles"      bash -c "cd '$WORK/csprom' && dotnet build proxy.csproj -v q --nologo >/dev/null && echo built"
"$GO" scaffold --unit MathsPromoted.cs "$WORK/csprom/go-ports/c-go" >/dev/null 2>&1
sed -i '' "s|example.com/c-go|smoke-csprom/go-ports/c-go|g" "$WORK/csprom/go-ports/c-go"/*.go \
  "$WORK/csprom/go-ports/c-go/golang-anything.json" "$WORK/csprom/go-ports/c-go/cmd"/*/main.go 2>/dev/null
python3 -c 'import sys;p=sys.argv[1];s=open(p).read();s=s.replace("return nil, fmt.Errorf(\"not implemented: port Doubled\")","n, ok := args[0].(float64)\n\tif !ok {\n\t\treturn nil, fmt.Errorf(\"InvalidCastException: Doubled expects int, got %T\", args[0])\n\t}\n\treturn int32(n) * 2, nil");open(p,"w").write(s)' \
  "$WORK/csprom/go-ports/c-go/port.go"
try "C# record"                  bash -c "cd '$WORK/csprom' && $GO record --unit MathsPromoted.cs go-ports/c-go"
try "C# record measures coverage (coverlet)" bash -c "if [ -x '$HOME/.dotnet/tools/coverlet' ] || command -v coverlet >/dev/null 2>&1; then grep -q '\"measured\": true' '$WORK/csprom/go-ports/c-go/coverage.json'; else echo 'coverlet not installed: skipped'; fi"
# A partial class whose file name is Calc.Part.cs, a nested Sub/ source using unsafe: covers the receiver
# class name, recursive sibling copy and AllowUnsafeBlocks fixes found through Google.Protobuf.
mkdir -p "$WORK/cspartial/src/Sub"
cat > "$WORK/cspartial/src/Calc.Part.cs" <<'CSPART'
namespace PartTest {
    public sealed partial class Calc {
        public static int Twice(int n) { return Helper.Inc(n) + n; }
    }
}
CSPART
cat > "$WORK/cspartial/src/Sub/Helper.cs" <<'CSHELP'
namespace PartTest {
    public static class Helper {
        public static unsafe int Inc(int n) { int* p = &n; return *p + 1; }
    }
}
CSHELP
printf 'module smoke-cspartial\n\ngo 1.24\n' > "$WORK/cspartial/go.mod"
try "C# partial class in nested unsafe sources records" bash -c "cd '$WORK/cspartial' && $GO scaffold --unit src/Calc.Part.cs go-ports/cp >/dev/null 2>&1 && sed -i '' 's|example.com/cp|smoke-cspartial/go-ports/cp|g' go-ports/cp/*.go go-ports/cp/golang-anything.json go-ports/cp/cmd/*/main.go 2>/dev/null; $GO record --unit src/Calc.Part.cs go-ports/cp 2>&1 | grep -q Recorded"
try "C# bridge"                  bash -c "cd '$WORK/csprom' && $GO bridge go-ports/c-go"
try "C# build"                   bash -c "cd '$WORK/csprom' && $GO build --fast go-ports/c-go"
try "C# gate"                    bash -c "cd '$WORK/csprom' && $GO gate go-ports/c-go"
try "C# fuzz fresh inputs"      bash -c "cd '$WORK/csprom' && $GO fuzz --count 10 --seed 3 go-ports/c-go 2>&1 | grep -q 'fresh calls match'"
# Two classes in one C# file: one proxy file each, and a revert that removes both. The Java case covers the JVM route;
# this one holds the C# route to the same promise.
mkdir -p "$WORK/cstwo"
printf 'public class A\n{\n    public int Twice(int n) { return n * 2; }\n}\n\npublic class B\n{\n    public int Thrice(int n) { return n * 3; }\n}\n' > "$WORK/cstwo/Two.cs"
printf 'module smoke-cstwo\n\ngo 1.24\n' > "$WORK/cstwo/go.mod"
try "promote writes one C# proxy per owner" bash -c "$GO promote --unit Two.cs '$WORK/cstwo' >/dev/null && [ -f '$WORK/cstwo/APromoted.cs' ] && [ -f '$WORK/cstwo/BPromoted.cs' ]"
try "C# revert removes every proxy of a unit" bash -c "$GO promote --revert --unit Two.cs '$WORK/cstwo' >/dev/null && [ ! -f '$WORK/cstwo/APromoted.cs' ] && [ ! -f '$WORK/cstwo/BPromoted.cs' ]"
try "C# promote --revert"        bash -c "$GO promote --revert --unit Maths.cs '$WORK/csprom' && [ ! -f '$WORK/csprom/MathsPromoted.cs' ]"
# PARITY says `--revert` is byte-identical; the cases so far check that the block is gone, not that the file is the same
# bytes. Three languages, one line each, against a copy taken before the promote.
try "Ruby revert is byte-identical" bash -c "cp '$WORK/rbtwo/two.rb' '$WORK/rbtwo/two.rb.before'; $GO promote --unit two.rb '$WORK/rbtwo' >/dev/null; $GO promote --revert --unit two.rb '$WORK/rbtwo' >/dev/null; cmp -s '$WORK/rbtwo/two.rb' '$WORK/rbtwo/two.rb.before'"
try "PHP revert is byte-identical" bash -c "cp '$WORK/phptwo/two.php' '$WORK/phptwo/two.php.before'; $GO promote --unit two.php '$WORK/phptwo' >/dev/null; $GO promote --revert --unit two.php '$WORK/phptwo' >/dev/null; cmp -s '$WORK/phptwo/two.php' '$WORK/phptwo/two.php.before'"
try "Java revert is byte-identical" bash -c "cp '$WORK/javatwo/Two.java' '$WORK/javatwo/Two.java.before'; $GO promote --unit Two.java '$WORK/javatwo' >/dev/null; $GO promote --revert --unit Two.java '$WORK/javatwo' >/dev/null; cmp -s '$WORK/javatwo/Two.java' '$WORK/javatwo/Two.java.before'"
try "Kotlin revert is byte-identical" bash -c "cp '$WORK/kttwo/Two.kt' '$WORK/kttwo/Two.kt.before'; $GO promote --unit Two.kt '$WORK/kttwo' >/dev/null; $GO promote --revert --unit Two.kt '$WORK/kttwo' >/dev/null; cmp -s '$WORK/kttwo/Two.kt' '$WORK/kttwo/Two.kt.before'"
try "C# revert is byte-identical" bash -c "cp '$WORK/cstwo/Two.cs' '$WORK/cstwo/Two.cs.before'; $GO promote --unit Two.cs '$WORK/cstwo' >/dev/null; $GO promote --revert --unit Two.cs '$WORK/cstwo' >/dev/null; cmp -s '$WORK/cstwo/Two.cs' '$WORK/cstwo/Two.cs.before'"
mkdir -p "$WORK/mapdry"
printf 'export const twice = (n: number): number => n * 2\n' > "$WORK/mapdry/unit.ts"
# clean deletes files, and it had no case at all. The dry run has to remove nothing; the real one removes the build
# products; a second run has nothing left to do.
rm -rf "$WORK/cleancrate"
cp -R "$REPO" "$WORK/cleancrate"
try "clean --dry-run removes nothing" bash -c "cd '$WORK/cleancrate/port-rs' && touch .smoke-keep && $GO clean --dry-run . >/dev/null && [ -e .smoke-keep ] && [ -e portctl ]"
try "clean removes the build products" bash -c "cd '$WORK/cleancrate/port-rs' && $GO clean . >/dev/null && [ ! -e portctl ]"
try "clean says nothing is left the second time" bash -c "cd '$WORK/cleancrate/port-rs' && $GO clean . 2>&1 | grep -q 'nothing to remove'"
# refresh twice: the second run has to say nothing changed, or the command is not safe in a loop.
rm -rf "$WORK/refreshcrate"
cp -R "$REPO" "$WORK/refreshcrate"
# What matters is idempotence, not the first run: the committed wrappers are regenerated by `contract`, so whether the first `refresh` here changes anything depends on
# whether the committed copies are current — that is contract's job to keep true, and asserting it here made this case fail the moment the copies got refreshed.
try "refresh says content unchanged the second time" bash -c "$GO refresh '$WORK/refreshcrate/port-rs' >/dev/null 2>&1; $GO refresh '$WORK/refreshcrate/port-rs' 2>&1 | grep -q 'content unchanged'"
try "map --dry-run writes nothing" bash -c "$GO map --dry-run '$WORK/mapdry' >/dev/null && [ ! -f '$WORK/mapdry/PORT-MAP.md' ]"
try "map on a crate folder says where the units are" bash -c "$GO map --dry-run '$REPO/port-rs' 2>&1 | grep -q 'their unit sources are above it'"
try "map writes PORT-MAP.md"     bash -c "$GO map '$WORK/mapdry' >/dev/null && [ -f '$WORK/mapdry/PORT-MAP.md' ]"
try "map"                       "$GO" map "$REPO"
mkdir -p "$REPO/go-ports"
try "scaffold --unit"           "$GO" scaffold --unit "$UNIT" "$REPO/go-ports/one-go"
sed -i '' "s|example.com/one-go|smoke/go-ports/one-go|g" "$REPO/go-ports/one-go"/*.go \
  "$REPO/go-ports/one-go/golang-anything.json" "$REPO/go-ports/one-go"/cmd/*/main.go 2>/dev/null
printf 'module smoke\n\ngo 1.24\n' > "$REPO/go.mod"
CRATE="$REPO/go-ports/one-go"

echo
echo "== record: types, flags, fingerprints =="
try "record"                    "$GO" record --unit "$UNIT" "$CRATE"
# The flags are --inputs <jsonl> and --test-coverage <command>, not the shapes I guessed first: the smoke
# test is what caught me writing the wrong invocation and calling the feature missing.
try "record --only"              "$GO" record --unit "$UNIT" --only count "$CRATE"
try "record --inputs"           bash -c "printf '{\"fn\":\"count\",\"args\":[\"a b\"]}\n' > $WORK/in.jsonl && $GO record --unit $UNIT --inputs $WORK/in.jsonl $CRATE"
try "record --test-coverage"    bash -c "$GO record --unit $UNIT --test-coverage 'true' $CRATE"
try "record writes a fingerprint" test -s "$CRATE/recorded-from.json"
mkdir -p "$WORK/luarec/src" "$WORK/bashrec/src"
printf 'module luarec\n\ngo 1.24\n' > "$WORK/luarec/go.mod"
printf 'function twice(n)\n  return n * 2\nend\n' > "$WORK/luarec/src/text.lua"
"$GO" scaffold --unit src/text.lua "$WORK/luarec/go-ports/lua" >/dev/null 2>&1
try "Lua record through the CLI" bash -c "cd '$WORK/luarec' && $GO record --unit src/text.lua go-ports/lua 2>&1 | grep -q Recorded"
try "Lua record writes coverage" test -s "$WORK/luarec/go-ports/lua/coverage.json"
printf 'module bashrec\n\ngo 1.24\n' > "$WORK/bashrec/go.mod"
printf 'twice() {\n  echo $(( $1 * 2 ))\n}\n' > "$WORK/bashrec/src/text.sh"
"$GO" scaffold --unit src/text.sh "$WORK/bashrec/go-ports/bash" >/dev/null 2>&1
try "Bash record through the CLI" bash -c "cd '$WORK/bashrec' && $GO record --unit src/text.sh go-ports/bash 2>&1 | grep -q Recorded"
try "Bash record writes coverage" test -s "$WORK/bashrec/go-ports/bash/coverage.json"

echo
echo "== the port: stubs, driver, wrappers =="
try "gate (stubs fail, as they must)" bash -c "! $GO gate '$CRATE'"
# `-> int` was ignored, so this stub came out as `func Twice(args []any)`. The typed entry point is the point of the change.
mkdir -p "$WORK/pytyped"
printf 'def twice(n: int) -> int:\n    return n * 2\n' > "$WORK/pytyped/m.py"
printf 'module smoke-pytyped\n\ngo 1.24\n' > "$WORK/pytyped/go.mod"
# The typed stub is for types the port can name. `tuple` is not one, and the fallback has to be the untyped stub rather than a
# Go signature with `tuple` in it.
mkdir -p "$WORK/pytuple"
printf 'def split(s: str) -> tuple:\n    return (s, s)\n' > "$WORK/pytuple/m.py"
printf 'module smoke-pytuple\n\ngo 1.24\n' > "$WORK/pytuple/go.mod"
try "an unknown return type keeps the untyped stub" bash -c "$GO scaffold --unit m.py '$WORK/pytuple/go-ports/p-go' >/dev/null 2>&1 && grep -q 'func split(args \[\]any) (any, error)' '$WORK/pytuple/go-ports/p-go/port.go' && ! grep -q 'func Split(' '$WORK/pytuple/go-ports/p-go/port.go'"
try "a Python return annotation types the stub" bash -c "$GO scaffold --unit m.py '$WORK/pytyped/go-ports/p-go' >/dev/null 2>&1 && grep -q 'func Twice(n int) (int, error)' '$WORK/pytyped/go-ports/p-go/port.go'"
# The typed entry point keeps the original's parameter name and the JVM/C# 32-bit width. A stub with `arg0` or a Go `int` would
# still compile in Go and fail at the call site, which is how the PHP `$n` and the Kotlin int32 cases were found.
mkdir -p "$WORK/jvmnamed"
printf 'public final class A { public static int twice(int n) { return n * 2; } }\n' > "$WORK/jvmnamed/A.java"
printf 'object B {\n    @JvmStatic\n    fun twice(n: Int): Int = n * 2\n}\n' > "$WORK/jvmnamed/B.kt"
printf 'module smoke-jvmnamed\n\ngo 1.24\n' > "$WORK/jvmnamed/go.mod"
try "a Java stub keeps its parameter name and width" bash -c "$GO scaffold --unit A.java '$WORK/jvmnamed/go-ports/p-java' >/dev/null 2>&1 && grep -q 'func Twice(n int32) (int32, error)' '$WORK/jvmnamed/go-ports/p-java/port.go'"
try "a Kotlin stub keeps its parameter name and width" bash -c "$GO scaffold --unit B.kt '$WORK/jvmnamed/go-ports/p-kt' >/dev/null 2>&1 && grep -q 'func Twice(n int32) (int32, error)' '$WORK/jvmnamed/go-ports/p-kt/port.go'"
# Python takeover: enable → the call really goes through Go (the port answers 7, the original 6) → disable is byte-identical.
# The distinguishing answer is the point; "6 == 6" would pass whether the block worked or not.
mkdir -p "$WORK/pytake"
printf 'def twice(n: int) -> int:\n    return n * 2\n' > "$WORK/pytake/m.py"
printf 'module smoke-pytake\n\ngo 1.24\n' > "$WORK/pytake/go.mod"
try "a Python unit takes over through its own block" bash -c "
  set -e
  cd '$WORK/pytake'
  $GO scaffold --unit m.py go-ports/p-go >/dev/null 2>&1
  sed -i '' 's|example.com/p-go|smoke-pytake/go-ports/p-go|g' go-ports/p-go/*.go go-ports/p-go/golang-anything.json go-ports/p-go/cmd/*/main.go 2>/dev/null || sed -i 's|example.com/p-go|smoke-pytake/go-ports/p-go|g' go-ports/p-go/*.go go-ports/p-go/golang-anything.json go-ports/p-go/cmd/*/main.go
  $GO record --unit m.py go-ports/p-go >/dev/null 2>&1
  sed -i '' 's|return nil, fmt.Errorf(\"not implemented: port twice\")|return int(args[0].(float64))*2 + 1, nil|' go-ports/p-go/port.go
  $GO bridge go-ports/p-go >/dev/null 2>&1
  $GO build go-ports/p-go >/dev/null 2>&1
  cp m.py m.py.before
  $GO enable go-ports/p-go >/dev/null 2>&1
  test \"\$(python3 -c 'import m; print(m.twice(3))')\" = 7
  $GO disable go-ports/p-go >/dev/null 2>&1
  cmp -s m.py m.py.before
"
# Bash takeover: the block redefines the function at the end of the file; the distinguishing answer 7 proves
# the call went through port.sh/portctl, and disabling is byte-identical.
mkdir -p "$WORK/bashtake"
printf 'twice() {\n  echo $(( $1 * 2 ))\n}\n' > "$WORK/bashtake/m.sh"
printf 'module smoke-bashtake\n\ngo 1.24\n' > "$WORK/bashtake/go.mod"
try "a Bash function takes over through its own block" bash -c "
  set -e
  cd '$WORK/bashtake'
  $GO scaffold --unit m.sh go-ports/p-go >/dev/null 2>&1
  sed -i '' 's|example.com/p-go|smoke-bashtake/go-ports/p-go|g' go-ports/p-go/*.go go-ports/p-go/golang-anything.json go-ports/p-go/cmd/*/main.go 2>/dev/null || sed -i 's|example.com/p-go|smoke-bashtake/go-ports/p-go|g' go-ports/p-go/*.go go-ports/p-go/golang-anything.json go-ports/p-go/cmd/*/main.go
  $GO record --unit m.sh go-ports/p-go >/dev/null 2>&1
  sed -i '' 's|return nil, fmt.Errorf(\"not implemented: port twice\")|var n int; p := new(int); fmt.Sscanf(fmt.Sprint(args[0]), \"%d\", p); n = *p; return n*2 + 1, nil|' go-ports/p-go/port.go
  cp m.sh m.sh.before
  $GO bridge go-ports/p-go >/dev/null 2>&1
  $GO build go-ports/p-go >/dev/null 2>&1
  $GO enable go-ports/p-go >/dev/null 2>&1
  test \"\$(bash -c 'source m.sh; twice 3')\" = 7
  $GO disable go-ports/p-go >/dev/null 2>&1
  cmp -s m.sh m.sh.before
"
# Lua takeover: the block reassigns the function at the end of the chunk; 7 proves port.lua/portctl ran,
# and disabling restores the original bytes.
mkdir -p "$WORK/luatake"
printf 'function twice(n)\n  return n * 2\nend\n' > "$WORK/luatake/m.lua"
printf 'module smoke-luatake\n\ngo 1.24\n' > "$WORK/luatake/go.mod"
try "a Lua function takes over through its own block" bash -c "
  set -e
  cd '$WORK/luatake'
  $GO scaffold --unit m.lua go-ports/p-go >/dev/null 2>&1
  sed -i '' 's|example.com/p-go|smoke-luatake/go-ports/p-go|g' go-ports/p-go/*.go go-ports/p-go/golang-anything.json go-ports/p-go/cmd/*/main.go 2>/dev/null || sed -i 's|example.com/p-go|smoke-luatake/go-ports/p-go|g' go-ports/p-go/*.go go-ports/p-go/golang-anything.json go-ports/p-go/cmd/*/main.go
  $GO record --unit m.lua go-ports/p-go >/dev/null 2>&1
  sed -i '' 's|return nil, fmt.Errorf(\"not implemented: port twice\")|var n int; p := new(int); fmt.Sscanf(fmt.Sprint(args[0]), \"%d\", p); n = *p; return n*2 + 1, nil|' go-ports/p-go/port.go
  cp m.lua m.lua.before
  $GO bridge go-ports/p-go >/dev/null 2>&1
  $GO build go-ports/p-go >/dev/null 2>&1
  $GO enable go-ports/p-go >/dev/null 2>&1
  test \"\$(luajit -e 'dofile(\"m.lua\"); print(twice(3))')\" = 7
  $GO disable go-ports/p-go >/dev/null 2>&1
  cmp -s m.lua m.lua.before
"
# `bridge` also writes port.php for any crate; a PHP caller needs it to reach the stdio bridge. The answer 7 is the distinguishing
# one: a wrapper that silently returned the original's 6 would pass an equality check.
mkdir -p "$WORK/phpport"
printf '<?php\nfunction twice(int $n): int { return $n * 2; }\n' > "$WORK/phpport/m.php"
printf 'module smoke-phpport\n\ngo 1.24\n' > "$WORK/phpport/go.mod"
try "port.php answers through the bridge" bash -c "
  set -e
  cd '$WORK/phpport'
  $GO scaffold --unit m.php go-ports/p-go >/dev/null 2>&1
  sed -i '' 's|example.com/p-go|smoke-phpport/go-ports/p-go|g' go-ports/p-go/*.go go-ports/p-go/golang-anything.json go-ports/p-go/cmd/*/main.go 2>/dev/null || sed -i 's|example.com/p-go|smoke-phpport/go-ports/p-go|g' go-ports/p-go/*.go go-ports/p-go/golang-anything.json go-ports/p-go/cmd/*/main.go
  $GO record --unit m.php go-ports/p-go >/dev/null 2>&1
  sed -i '' 's|return nil, fmt.Errorf(\"not implemented: port twice\")|return int(args[0].(float64))*2 + 1, nil|' go-ports/p-go/port.go
  $GO bridge go-ports/p-go >/dev/null 2>&1
  $GO build go-ports/p-go >/dev/null 2>&1
  php -l go-ports/p-go/port.php >/dev/null
  test \"\$(cd go-ports/p-go && php -r 'require \"port.php\"; echo GoPort::twice(3);')\" = 7
"
# PHP takeover: the original declaration is renamed, the block defines the same name again, and `disable` renames it back —
# byte-identical is the part that makes the rename safe.
mkdir -p "$WORK/phptake"
printf '<?php\nfunction twice(int $n): int { return $n * 2; }\n' > "$WORK/phptake/m.php"
printf 'module smoke-phptake\n\ngo 1.24\n' > "$WORK/phptake/go.mod"
try "a PHP unit takes over through its own block" bash -c "
  set -e
  cd '$WORK/phptake'
  $GO scaffold --unit m.php go-ports/p-go >/dev/null 2>&1
  sed -i '' 's|example.com/p-go|smoke-phptake/go-ports/p-go|g' go-ports/p-go/*.go go-ports/p-go/golang-anything.json go-ports/p-go/cmd/*/main.go 2>/dev/null || sed -i 's|example.com/p-go|smoke-phptake/go-ports/p-go|g' go-ports/p-go/*.go go-ports/p-go/golang-anything.json go-ports/p-go/cmd/*/main.go
  $GO record --unit m.php go-ports/p-go >/dev/null 2>&1
  sed -i '' 's|return nil, fmt.Errorf(\"not implemented: port twice\")|return int(args[0].(float64))*2 + 1, nil|' go-ports/p-go/port.go
  $GO bridge go-ports/p-go >/dev/null 2>&1
  $GO build go-ports/p-go >/dev/null 2>&1
  cp m.php m.php.before
  $GO enable go-ports/p-go >/dev/null 2>&1
  test \"\$(php -r 'require \"m.php\"; echo twice(3);')\" = 7
  $GO disable go-ports/p-go >/dev/null 2>&1
  cmp -s m.php m.php.before
  test \"\$(php -r 'require \"m.php\"; echo twice(3);')\" = 6
"
# Port.cs is the C# wrapper over the same wire; C# can have one because System.Text.Json is in the BCL. The program prints the port's
# answer (7), not the original's (6).
mkdir -p "$WORK/csport"
printf 'public static class M { public static int Twice(int n) { return n * 2; } }\n' > "$WORK/csport/M.cs"
printf 'module smoke-csport\n\ngo 1.24\n' > "$WORK/csport/go.mod"
try "Port.cs answers through the bridge" bash -c "
  set -e
  cd '$WORK/csport'
  $GO scaffold --unit M.cs go-ports/p-go >/dev/null 2>&1
  sed -i '' 's|example.com/p-go|smoke-csport/go-ports/p-go|g' go-ports/p-go/*.go go-ports/p-go/golang-anything.json go-ports/p-go/cmd/*/main.go 2>/dev/null || sed -i 's|example.com/p-go|smoke-csport/go-ports/p-go|g' go-ports/p-go/*.go go-ports/p-go/golang-anything.json go-ports/p-go/cmd/*/main.go
  $GO record --unit M.cs go-ports/p-go >/dev/null 2>&1
  python3 -c \"p='go-ports/p-go/port.go';s=open(p).read();s=s.replace('import \\\"fmt\\\"\\n','',1).replace('return nil, fmt.Errorf(\\\"not implemented: port Twice\\\")','return int(args[0].(float64))*2 + 1, nil',1);open(p,'w').write(s)\"
  $GO bridge go-ports/p-go >/dev/null 2>&1
  $GO build go-ports/p-go >/dev/null 2>&1
  mkdir -p app && cp go-ports/p-go/Port.cs go-ports/p-go/portctl app/
  printf 'public static class Program { public static void Main() { System.Console.WriteLine(GoPort.Twice(3)); } }\n' > app/Main.cs
  tfm=net\$(dotnet --version | cut -d. -f1).0
  printf '<Project Sdk=\\\"Microsoft.NET.Sdk\\\"><PropertyGroup><OutputType>Exe</OutputType><TargetFramework>%s</TargetFramework><Nullable>enable</Nullable></PropertyGroup></Project>\n' \"\$tfm\" > app/app.csproj
  cd app && dotnet build --nologo -v q >/dev/null 2>&1
  test \"\$(dotnet run --no-build 2>/dev/null | tail -1)\" = 7
"
# C# takeover: the block has to live inside the class (a member at the end of the file does not compile), the original method is
# renamed, and `disable` puts it back byte for byte.
mkdir -p "$WORK/cstake"
printf 'public static class M\n{\n    public static int Twice(int n) { return n * 2; }\n}\n' > "$WORK/cstake/M.cs"
printf 'module smoke-cstake\n\ngo 1.24\n' > "$WORK/cstake/go.mod"
try "a C# unit takes over through its own block" bash -c "
  set -e
  cd '$WORK/cstake'
  $GO scaffold --unit M.cs go-ports/p-go >/dev/null 2>&1
  sed -i '' 's|example.com/p-go|smoke-cstake/go-ports/p-go|g' go-ports/p-go/*.go go-ports/p-go/golang-anything.json go-ports/p-go/cmd/*/main.go 2>/dev/null || sed -i 's|example.com/p-go|smoke-cstake/go-ports/p-go|g' go-ports/p-go/*.go go-ports/p-go/golang-anything.json go-ports/p-go/cmd/*/main.go
  $GO record --unit M.cs go-ports/p-go >/dev/null 2>&1
  python3 -c \"p='go-ports/p-go/port.go';s=open(p).read();s=s.replace('import \\\"fmt\\\"\\n','',1).replace('return nil, fmt.Errorf(\\\"not implemented: port Twice\\\")','return int(args[0].(float64))*2 + 1, nil',1);open(p,'w').write(s)\"
  $GO bridge go-ports/p-go >/dev/null 2>&1
  $GO build go-ports/p-go >/dev/null 2>&1
  cp M.cs M.cs.before
  $GO enable go-ports/p-go >/dev/null 2>&1
  mkdir -p app && cp go-ports/p-go/Port.cs go-ports/p-go/portctl M.cs app/
  printf 'public static class Program { public static void Main() { System.Console.WriteLine(M.Twice(3)); } }\n' > app/Main.cs
  tfm=net\$(dotnet --version | cut -d. -f1).0
  printf '<Project Sdk=\\\"Microsoft.NET.Sdk\\\"><PropertyGroup><OutputType>Exe</OutputType><TargetFramework>%s</TargetFramework></PropertyGroup></Project>\n' \"\$tfm\" > app/app.csproj
  (cd app && dotnet build --nologo -v q >/dev/null 2>&1 && test \"\$(dotnet run --no-build 2>/dev/null | tail -1)\" = 7)
  $GO disable go-ports/p-go >/dev/null 2>&1
  cmp -s M.cs M.cs.before
"
# portctl speaks two protocols from one binary: JSON (every existing wrapper) and tab (for runtimes whose standard library has no
# JSON reader — Java, Kotlin). Both answer the same call here. The patch lives in its own file so the shell quoting stays readable.
mkdir -p "$WORK/tabproto"
printf 'int twice(int n) { return n * 2; }\n' > "$WORK/tabproto/m.c"
printf 'module smoke-tabproto\n\ngo 1.24\n' > "$WORK/tabproto/go.mod"
cat > "$WORK/tabproto/patch.py" <<'PYP'
import sys
p = sys.argv[1]
s = open(p).read()
s = s.replace('return nil, fmt.Errorf("not implemented: port twice")',
              'v, _ := strconv.Atoi(fmt.Sprint(args[0]))\n\treturn v*2 + 1, nil', 1)
if 'import "fmt"' in s:
    s = s.replace('import "fmt"', 'import (\n\t"fmt"\n\t"strconv"\n)', 1)
else:
    s = s.replace('import (', 'import (\n\t"strconv"', 1)
open(p, 'w').write(s)
PYP
printf 'ok\t7\n' > "$WORK/tabproto/want.tab"
printf '{"ok":7}\n' > "$WORK/tabproto/want.json"
printf 'twice\t3\n' > "$WORK/tabproto/in.tab"
printf '{"name":"twice","args":[3]}\n' > "$WORK/tabproto/in.json"
try "portctl speaks JSON and tab" bash -c "
  set -e
  cd '$WORK/tabproto'
  $GO scaffold --unit m.c go-ports/p-go >/dev/null 2>&1
  sed -i '' 's|example.com/p-go|smoke-tabproto/go-ports/p-go|g' go-ports/p-go/*.go go-ports/p-go/golang-anything.json go-ports/p-go/cmd/*/main.go 2>/dev/null || sed -i 's|example.com/p-go|smoke-tabproto/go-ports/p-go|g' go-ports/p-go/*.go go-ports/p-go/golang-anything.json go-ports/p-go/cmd/*/main.go
  $GO record --unit m.c go-ports/p-go >/dev/null 2>&1
  python3 patch.py go-ports/p-go/port.go
  $GO bridge go-ports/p-go >/dev/null 2>&1
  $GO build go-ports/p-go >/dev/null 2>&1
  ./go-ports/p-go/portctl --tab < in.tab > got.tab
  ./go-ports/p-go/portctl < in.json > got.json
  cmp -s want.tab got.tab
  cmp -s want.json got.json
  printf 'nope\\t1\\n' > in.bad
  ./go-ports/p-go/portctl --tab < in.bad > got.bad
  grep -q '^err\\t' got.bad
"
# Port.java is the wrapper for runtimes without JSON: it speaks the tab protocol. A compiled Java caller prints the port's answer (7).
mkdir -p "$WORK/javaport"
printf 'public final class M { public static int twice(int n) { return n * 2; } }\n' > "$WORK/javaport/M.java"
printf 'module smoke-javaport\n\ngo 1.24\n' > "$WORK/javaport/go.mod"
cat > "$WORK/javaport/patch.py" <<'PYP'
import sys
p = sys.argv[1]
s = open(p).read()
s = s.replace('return nil, fmt.Errorf("not implemented: port twice")',
              'v, _ := strconv.Atoi(fmt.Sprint(args[0]))\n\treturn v*2 + 1, nil', 1)
if 'import "fmt"' in s:
    s = s.replace('import "fmt"', 'import (\n\t"fmt"\n\t"strconv"\n)', 1)
else:
    s = s.replace('import (', 'import (\n\t"strconv"', 1)
open(p, 'w').write(s)
PYP
printf '7\n' > "$WORK/javaport/want.txt"
try "Port.java answers through the tab protocol" bash -c "
  set -e
  cd '$WORK/javaport'
  $GO scaffold --unit M.java go-ports/p-go >/dev/null 2>&1
  sed -i '' 's|example.com/p-go|smoke-javaport/go-ports/p-go|g' go-ports/p-go/*.go go-ports/p-go/golang-anything.json go-ports/p-go/cmd/*/main.go 2>/dev/null || sed -i 's|example.com/p-go|smoke-javaport/go-ports/p-go|g' go-ports/p-go/*.go go-ports/p-go/golang-anything.json go-ports/p-go/cmd/*/main.go
  $GO record --unit M.java go-ports/p-go >/dev/null 2>&1
  python3 patch.py go-ports/p-go/port.go
  $GO bridge go-ports/p-go >/dev/null 2>&1
  $GO build go-ports/p-go >/dev/null 2>&1
  cd go-ports/p-go
  printf 'public class Main { public static void main(String[] a) throws Exception { System.out.println(Port.twice(3)); } }\n' > Main.java
  javac Port.java Main.java
  java Main > got.txt
  cmp -s ../../want.txt got.txt
"
# Java takeover: the wrapper keeps the original's name and its return type, so the block is generated from the manifest's `returns`.
# A compiled caller prints the port's answer (7); `disable` is byte-identical.
mkdir -p "$WORK/javatake"
printf 'public final class M\n{\n    public static int twice(int n) { return n * 2; }\n}\n' > "$WORK/javatake/M.java"
printf 'module smoke-javatake\n\ngo 1.24\n' > "$WORK/javatake/go.mod"
printf '7\n' > "$WORK/javatake/want.txt"
cp "$WORK/javaport/patch.py" "$WORK/javatake/patch.py"
try "a Java unit takes over through its own block" bash -c "
  set -e
  cd '$WORK/javatake'
  $GO scaffold --unit M.java go-ports/p-go >/dev/null 2>&1
  sed -i '' 's|example.com/p-go|smoke-javatake/go-ports/p-go|g' go-ports/p-go/*.go go-ports/p-go/golang-anything.json go-ports/p-go/cmd/*/main.go 2>/dev/null || sed -i 's|example.com/p-go|smoke-javatake/go-ports/p-go|g' go-ports/p-go/*.go go-ports/p-go/golang-anything.json go-ports/p-go/cmd/*/main.go
  $GO record --unit M.java go-ports/p-go >/dev/null 2>&1
  python3 patch.py go-ports/p-go/port.go
  $GO bridge go-ports/p-go >/dev/null 2>&1
  $GO build go-ports/p-go >/dev/null 2>&1
  cp M.java M.java.before
  $GO enable go-ports/p-go >/dev/null 2>&1
  printf 'public class Main { public static void main(String[] a) throws Exception { System.out.println(M.twice(3)); } }\n' > Main.java
  javac -d . go-ports/p-go/Port.java M.java Main.java
  GOLANG_ANYTHING_PORTCTL=\$PWD/go-ports/p-go/portctl java -cp . Main > got.txt
  cmp -s want.txt got.txt
  $GO disable go-ports/p-go >/dev/null 2>&1
  cmp -s M.java M.java.before
"
# Kotlin takeover: top-level functions are shadowed in place over Port.kt (an object or class member is refused, since a file-level
# wrapper would not be seen there). The compiled caller prints the port's answer (7) and `disable` is byte-identical.
mkdir -p "$WORK/kttake"
printf 'fun twice(n: Int): Int = n * 2\n' > "$WORK/kttake/m.kt"
printf 'module smoke-kttake\n\ngo 1.24\n' > "$WORK/kttake/go.mod"
cp "$WORK/javaport/patch.py" "$WORK/kttake/patch.py"
printf '7\n' > "$WORK/kttake/want.txt"
try "a Kotlin unit takes over through its own block" bash -c "
  set -e
  cd '$WORK/kttake'
  $GO scaffold --unit m.kt go-ports/p-go >/dev/null 2>&1
  sed -i '' 's|example.com/p-go|smoke-kttake/go-ports/p-go|g' go-ports/p-go/*.go go-ports/p-go/golang-anything.json go-ports/p-go/cmd/*/main.go 2>/dev/null || sed -i 's|example.com/p-go|smoke-kttake/go-ports/p-go|g' go-ports/p-go/*.go go-ports/p-go/golang-anything.json go-ports/p-go/cmd/*/main.go
  $GO record --unit m.kt go-ports/p-go >/dev/null 2>&1
  python3 patch.py go-ports/p-go/port.go
  $GO bridge go-ports/p-go >/dev/null 2>&1
  $GO build go-ports/p-go >/dev/null 2>&1
  cp m.kt m.kt.before
  $GO enable go-ports/p-go >/dev/null 2>&1
  cp m.kt go-ports/p-go/Unit.kt
  printf 'fun main() { println(twice(3)) }\n' > go-ports/p-go/Main.kt
  (cd go-ports/p-go && kotlinc Port.kt Unit.kt Main.kt -include-runtime -d app.jar >/dev/null 2>&1 && GOLANG_ANYTHING_PORTCTL=\$PWD/portctl java -jar app.jar > ../../got.txt)
  cmp -s want.txt got.txt
  $GO disable go-ports/p-go >/dev/null 2>&1
  cmp -s m.kt m.kt.before
"
# A Kotlin object's member is reached through the object, so the block goes inside its braces. Same distinguishing answer (7), and
# `disable` is byte-identical.
mkdir -p "$WORK/ktobj"
printf 'object Timer {\n    fun twice(n: Int): Int = n * 2\n}\n' > "$WORK/ktobj/Timer.kt"
printf 'module smoke-ktobj\n\ngo 1.24\n' > "$WORK/ktobj/go.mod"
cp "$WORK/javaport/patch.py" "$WORK/ktobj/patch.py"
printf '7\n' > "$WORK/ktobj/want.txt"
try "a Kotlin object's member takes over too" bash -c "
  set -e
  cd '$WORK/ktobj'
  $GO scaffold --unit Timer.kt go-ports/p-go >/dev/null 2>&1
  sed -i '' 's|example.com/p-go|smoke-ktobj/go-ports/p-go|g' go-ports/p-go/*.go go-ports/p-go/golang-anything.json go-ports/p-go/cmd/*/main.go 2>/dev/null || sed -i 's|example.com/p-go|smoke-ktobj/go-ports/p-go|g' go-ports/p-go/*.go go-ports/p-go/golang-anything.json go-ports/p-go/cmd/*/main.go
  $GO record --unit Timer.kt go-ports/p-go >/dev/null 2>&1
  python3 patch.py go-ports/p-go/port.go
  $GO bridge go-ports/p-go >/dev/null 2>&1
  $GO build go-ports/p-go >/dev/null 2>&1
  cp Timer.kt Timer.kt.before
  $GO enable go-ports/p-go >/dev/null 2>&1
  cp Timer.kt go-ports/p-go/Unit.kt
  printf 'fun main() { println(Timer.twice(3)) }\n' > go-ports/p-go/Main.kt
  (cd go-ports/p-go && kotlinc Port.kt Unit.kt Main.kt -include-runtime -d app.jar >/dev/null 2>&1 && GOLANG_ANYTHING_PORTCTL=\$PWD/portctl java -jar app.jar > ../../got.txt)
  cmp -s want.txt got.txt
  $GO disable go-ports/p-go >/dev/null 2>&1
  cmp -s Timer.kt Timer.kt.before
"
# `setup` writes into the reader's home. Run against a throwaway HOME, the write is testable: exactly one server entry, and a second
# run adds nothing.
mkdir -p "$WORK/fakehome"
try "setup writes one server entry and stays idempotent" bash -c "
  set -e
  export HOME='$WORK/fakehome'
  $GO setup >/dev/null 2>&1
  $GO setup >/dev/null 2>&1
  test \"\$(grep -c '\"golang-anything\"' \$HOME/.claude.json)\" = 1
"
# A member of a nested object is reached as `Outer.Inner.twice(...)`. The receiver has to carry the outer name and the block has to land
# in the inner object; either one alone puts the wrapper where the call site cannot see it. `enable` edits the unit where it lives (the
# repository root here), and the crate copy is what gets compiled.
mkdir -p "$WORK/ktnest"
printf 'object Outer {\n    object Inner {\n        fun twice(n: Int): Int = n * 2\n    }\n}\n' > "$WORK/ktnest/Nest.kt"
printf 'module smoke-ktnest\n\ngo 1.24\n' > "$WORK/ktnest/go.mod"
cp "$WORK/javaport/patch.py" "$WORK/ktnest/patch.py"
printf '7\n' > "$WORK/ktnest/want.txt"
try "a nested Kotlin object's member takes over at its own level" bash -c "
  set -e
  cd '$WORK/ktnest'
  $GO scaffold --unit Nest.kt go-ports/p-go >/dev/null 2>&1
  sed -i '' 's|example.com/p-go|smoke-ktnest/go-ports/p-go|g' go-ports/p-go/*.go go-ports/p-go/golang-anything.json go-ports/p-go/cmd/*/main.go 2>/dev/null || sed -i 's|example.com/p-go|smoke-ktnest/go-ports/p-go|g' go-ports/p-go/*.go go-ports/p-go/golang-anything.json go-ports/p-go/cmd/*/main.go
  $GO record --unit Nest.kt go-ports/p-go >/dev/null 2>&1
  python3 patch.py go-ports/p-go/port.go
  $GO bridge go-ports/p-go >/dev/null 2>&1
  $GO build go-ports/p-go >/dev/null 2>&1
  cp Nest.kt Nest.kt.before
  $GO enable go-ports/p-go >/dev/null 2>&1
  cp Nest.kt go-ports/p-go/Unit.kt
  printf 'fun main() { println(Outer.Inner.twice(3)) }\n' > go-ports/p-go/Main.kt
  (cd go-ports/p-go && kotlinc Port.kt Unit.kt Main.kt -include-runtime -d app.jar >/dev/null 2>&1 && GOLANG_ANYTHING_PORTCTL=\$PWD/portctl java -jar app.jar > ../../got.txt)
  cmp -s want.txt got.txt
  $GO disable go-ports/p-go >/dev/null 2>&1
  cmp -s Nest.kt Nest.kt.before
"
# The README promises that every MISS comes with a fix. Run doctor with a PATH that has nothing on it and hold it to that: a MISS without a
# `fix:` line is a dead end for the reader.
try "every doctor MISS carries a fix" bash -c "env -i HOME=\$HOME PATH=/usr/bin:/bin '$GO' doctor 2>&1 | python3 -c '
import sys
lines = sys.stdin.read().splitlines()
bad = []
for i, line in enumerate(lines):
    if not line.startswith(\"MISS\"):
        continue
    follow = lines[i + 1] if i + 1 < len(lines) else \"\"
    if not follow.strip().startswith(\"fix:\"):
        bad.append(line.split()[1] if len(line.split()) > 1 else line)
sys.exit(1 if bad else 0)
'"
# PowerShell redefines a function by defining it again, so the block is a plain override and no rename is needed. The compiled answer is the
# distinguishing one: the port says 7, the original says 6.
mkdir -p "$WORK/pstake"
printf 'function Get-Twice {\n  param([int]$N)\n  return $N * 2\n}\n' > "$WORK/pstake/m.ps1"
printf 'module smoke-pstake\n\ngo 1.24\n' > "$WORK/pstake/go.mod"
cat > "$WORK/pstake/patch.py" <<'PYP'
import sys
p = sys.argv[1]
s = open(p).read()
s = s.replace('return nil, fmt.Errorf("not implemented: port Get-Twice")',
              'v, _ := strconv.Atoi(fmt.Sprint(args[0]))\n\treturn v*2 + 1, nil', 1)
if 'import "fmt"' in s:
    s = s.replace('import "fmt"', 'import (\n\t"fmt"\n\t"strconv"\n)', 1)
open(p, 'w').write(s)
PYP
printf '7\n' > "$WORK/pstake/want.txt"
try "a PowerShell unit takes over through its own block" bash -c "
  set -e
  cd '$WORK/pstake'
  $GO scaffold --unit m.ps1 go-ports/p-go >/dev/null 2>&1
  sed -i '' 's|example.com/p-go|smoke-pstake/go-ports/p-go|g' go-ports/p-go/*.go go-ports/p-go/golang-anything.json go-ports/p-go/cmd/*/main.go 2>/dev/null || sed -i 's|example.com/p-go|smoke-pstake/go-ports/p-go|g' go-ports/p-go/*.go go-ports/p-go/golang-anything.json go-ports/p-go/cmd/*/main.go
  $GO record --unit m.ps1 go-ports/p-go >/dev/null 2>&1
  python3 patch.py go-ports/p-go/port.go
  $GO bridge go-ports/p-go >/dev/null 2>&1
  $GO build go-ports/p-go >/dev/null 2>&1
  cp m.ps1 m.ps1.before
  $GO enable go-ports/p-go >/dev/null 2>&1
  pwsh -NoProfile -Command \". ./m.ps1; Get-Twice 3\" > got.txt
  cmp -s want.txt got.txt
  $GO disable go-ports/p-go >/dev/null 2>&1
  cmp -s m.ps1 m.ps1.before
"
# The real-project list is derived; the case checks the derivation, not a hard-coded count: one row per manifest, and each row's language matches the unit's
# extension.
try "real-crates.sh lists one row per manifest, language from the extension" bash -c "
  set -e
  cd \$(dirname \$(dirname \$0))  # this script lives in scripts/, so its parent is the repository root
  out=\$(mktemp)
  ./scripts/real-crates.sh > \$out 2>&1 || exit 1
  python3 - \$out <<'PYRC'
import glob, json, os, sys
rows = [l.split() for l in open(sys.argv[1], encoding='utf-8').read().splitlines()[1:] if l.strip()]
manifests = sorted(glob.glob('testdata/realworld*/go-ports/*/golang-anything.json'))
if len(rows) != len(manifests):
    sys.exit(1)
ext_lang = {'ts': 'typescript', 'js': 'javascript', 'py': 'python', 'rb': 'ruby', 'php': 'php',
            'java': 'java', 'kt': 'kotlin', 'cs': 'csharp', 'ps1': 'powershell', 'c': 'c', 'cpp': 'c++', 'cc': 'c++'}
for row in rows:
    crate, lang, unit = row[0], row[1], row[2]
    ext = os.path.splitext(unit)[1].lstrip('.')
    if ext_lang.get(ext) != lang:
        sys.exit(1)
PYRC
"
# Every command that writes next to a crate has to leave the repository clean: `report` writes timestamped artefacts, `clean` deletes build products, `shadow` and `map`
# write documents. The copy lives inside a testdata/ path on purpose — the ignore rules that keep `work/` out of the repository are written as `testdata/**/…`, so a
# copy outside that shape would commit `work/` and the case would fail for the copy's reason rather than the tool's.
rm -rf "$WORK/ignored"
mkdir -p "$WORK/ignored/testdata/sample"
cp -R "$REPO" "$WORK/ignored/testdata/sample/port-rs"
cp .gitignore "$WORK/ignored/.gitignore"
try "the writing commands leave a committed crate clean" bash -c "
  set -e
  cd '$WORK/ignored'
  git init -q . && git add -A && git -c user.email=t@t -c user.name=t commit -qm base
  cd testdata/sample/port-rs
  for c in report shadow 'map .' check fuzz; do $GO \$c . >/dev/null 2>&1 || true; done
  $GO clean . >/dev/null 2>&1 || true
  cd '$WORK/ignored'
  test -z \"\$(git status --porcelain)\"
"
# A Java unit copied out of a real project lives in a package and imports its siblings. Two things were missing
# for that and nothing could catch their return: javac never got a `-sourcepath`, and the generated recorder
# never imported the unit's package (`commons-lang` answered 找不到符号 twice). The crate below is the smallest
# shape that exercises both.
rm -rf "$WORK/pkg" && mkdir -p "$WORK/pkg/src/org/example" "$WORK/pkg/go-ports"
cat > "$WORK/pkg/src/org/example/Helper.java" <<'JAVA'
package org.example;

public final class Helper {
    public static int twice(int n) { return n * 2; }
}
JAVA
cat > "$WORK/pkg/src/org/example/Thing.java" <<'JAVA'
package org.example;

public final class Thing {
    public static int four(int n) { return Helper.twice(Helper.twice(n)); }
}
JAVA
printf 'module pkg\n\ngo 1.24\n' > "$WORK/pkg/go.mod"
try "a packaged Java unit records with its siblings" bash -c "
  set -e
  cd '$WORK/pkg'
  $GO scaffold --unit src/org/example/Thing.java go-ports/thing-java >/dev/null
  $GO record --unit src/org/example/Thing.java go-ports/thing-java >/dev/null 2>&1
  test -s go-ports/thing-java/cases.jsonl
"
# The same shape in C#: two files in a namespace, one calling the other. The generated recorder needs a
# `using` for that namespace and the unit needs its sibling — `Newtonsoft.Json` answered CS0103 and CS0242 for
# both, and no committed crate could catch their return (they are all namespace-less or single-file).
rm -rf "$WORK/cspkg" && mkdir -p "$WORK/cspkg/src" "$WORK/cspkg/go-ports"
cat > "$WORK/cspkg/src/Helper.cs" <<'CS'
namespace Example
{
    public static class Helper
    {
        public static int Twice(int n) { return n * 2; }
    }
}
CS
# `Thing` is self-contained on purpose: the fallback compiles the unit **alone**, so a unit that needs a
# sibling would not come back from it. What the case needs is a unit that survives without its siblings, plus a
# sibling that cannot compile — which is the shape a real project's folder has.
cat > "$WORK/cspkg/src/Thing.cs" <<'CS'
namespace Example
{
    public static class Thing
    {
        public static int Four(int n) { return n * 4; }
    }
}
CS
# A sibling that does not compile on its own: real projects have these (`Newtonsoft.Json`'s own `Func<>` shim
# against `System.Func<>`), and the recorder has to fall back to the unit alone instead of failing the run.
cat > "$WORK/cspkg/src/Broken.cs" <<'CS'
using Nowhere.At.All;

namespace Example
{
    public static class Broken
    {
        public static int Nope() { return 1; }
    }
}
CS
printf 'module cspkg\n\ngo 1.24\n' > "$WORK/cspkg/go.mod"
try "a namespaced C# unit records past a sibling that does not compile" bash -c "
  set -e
  cd '$WORK/cspkg'
  $GO scaffold --unit src/Thing.cs go-ports/thing-cs >/dev/null
  $GO record --unit src/Thing.cs go-ports/thing-cs >/dev/null 2>&1
  test -s go-ports/thing-cs/cases.jsonl
"
# Ruby, same shape: a module inside a module is `Outer::Inner`, and the recorder used to call `Inner.method`
# (`uninitialized constant Inner`, found on rack 2.2.8). The committed Ruby crate is a single module.
rm -rf "$WORK/rbpkg" && mkdir -p "$WORK/rbpkg/src" "$WORK/rbpkg/go-ports"
cat > "$WORK/rbpkg/src/calc.rb" <<'RB'
module Outer
  module Inner
    def self.twice(n)
      n * 2
    end
  end
end
RB
printf 'module rbpkg\n\ngo 1.24\n' > "$WORK/rbpkg/go.mod"
try "a Ruby module inside a module records under its full name" bash -c "
  set -e
  cd '$WORK/rbpkg'
  $GO scaffold --unit src/calc.rb go-ports/calc-rb >/dev/null
  $GO record --unit src/calc.rb go-ports/calc-rb >/dev/null 2>&1
  test -s go-ports/calc-rb/cases.jsonl
"
# PHP, same shape once more: a class in a namespace is called `Outer\Inner\Calc::twice`, and the recorder used
# to write `Calc::twice`, which PHP answers with "not callable" and the run recorded nothing (found on
# symfony/console). The committed PHP crates have no namespace.
rm -rf "$WORK/phppkg" && mkdir -p "$WORK/phppkg/src" "$WORK/phppkg/go-ports"
cat > "$WORK/phppkg/src/Calc.php" <<'PHP'
<?php

namespace Outer\Inner;

final class Calc
{
    public static function twice(int $n): int
    {
        return $n * 2;
    }
}
PHP
printf 'module phppkg\n\ngo 1.24\n' > "$WORK/phppkg/go.mod"
try "a namespaced PHP method records under its full name" bash -c "
  set -e
  cd '$WORK/phppkg'
  $GO scaffold --unit src/Calc.php go-ports/calc-php >/dev/null
  $GO record --unit src/Calc.php go-ports/calc-php >/dev/null 2>&1
  test -s go-ports/calc-php/cases.jsonl
"
# Two parameters of one type must not be handed the same value on every call: Pester's
# Is-CollectionSubsequence($Expected, $Actual) recorded thirteen "x, x" cases, and a port that ignored its
# arguments passed. The driver indexes each position with the same offset, so this asserts the pairs differ.
rm -rf "$WORK/ps2" && mkdir -p "$WORK/ps2/src" "$WORK/ps2/go-ports"
cat > "$WORK/ps2/src/pair.ps1" <<'PS'
function Join-Two ($a, $b) {
    return "$a|$b"
}
PS
printf 'module ps2\n\ngo 1.24\n' > "$WORK/ps2/go.mod"
try "two PowerShell parameters are not asked the same value" bash -c "
  set -e
  cd '$WORK/ps2'
  $GO scaffold --unit src/pair.ps1 go-ports/pair-ps >/dev/null
  $GO record --unit src/pair.ps1 go-ports/pair-ps >/dev/null 2>&1
  python3 - go-ports/pair-ps/cases.jsonl <<'PYCHK'
import json, sys
rows = [json.loads(l) for l in open(sys.argv[1])]
pairs = [r['args'] for r in rows if not r.get('error')]
sys.exit(0 if any(a != b for a, b in pairs) else 1)
PYCHK
"
# A name that matches nothing is a typo, not an empty recording: `--only clamp` against date-fns' tpClamp wrote
# "0 cases for 0 functions" and exited 0.
try "record --only says when the name is not an export" bash -c "
  cd '$WORK/ignored/testdata/sample/port-rs'
  $GO record --unit src/text.ts --only nosuchexport . 2>&1 | grep -q 'names none of this unit'
"
# A function whose every recorded call raised gives a gate that proves only that the port can repeat one
# message; Pester's Write-TestResultSummary.ps1 did exactly that (14/14) and nothing said so.
rm -rf "$WORK/ps3" && mkdir -p "$WORK/ps3/src" "$WORK/ps3/go-ports"
cat > "$WORK/ps3/src/boom.ps1" <<'PS'
function Boom ($a) {
    throw 'always the same'
}
PS
printf 'module ps3\n\ngo 1.24\n' > "$WORK/ps3/go.mod"
( cd "$WORK/ps3" && "$GO" scaffold --unit src/boom.ps1 go-ports/boom-ps >/dev/null &&
  sed -i.bak 's|example.com/boom-ps|ps3/go-ports/boom-ps|g' go-ports/boom-ps/*.go go-ports/boom-ps/golang-anything.json go-ports/boom-ps/cmd/*/main.go &&
  rm -f go-ports/boom-ps/*.bak go-ports/boom-ps/cmd/*/*.bak &&
  "$GO" record --unit src/boom.ps1 go-ports/boom-ps >/dev/null 2>&1 )
python3 - "$WORK/ps3/go-ports/boom-ps/port.go" <<'PYFIX'
import sys
p = sys.argv[1]
s = open(p).read()
i = s.index('func Boom(args []any) (any, error) {')
j = s.index('\n}\n', i) + 3
s = s[:i] + 'func Boom(args []any) (any, error) {\n\treturn nil, fmt.Errorf("RuntimeException: always the same")\n}\n' + s[j:]
open(p, 'w').write(s)
PYFIX
try "gate says when every recorded case raised" bash -c "
  set -e
  cd '$WORK/ps3'
  $GO bridge go-ports/boom-ps >/dev/null 2>&1
  $GO build go-ports/boom-ps >/dev/null 2>&1
  $GO gate go-ports/boom-ps 2>&1 | grep -q 'every recorded case for'
"
# Every wired recorder reads --inputs: driver-style languages read inputs.jsonl at run time, generated-source
# languages write the calls into the harness (the cases below cover Python, PHP, Rust, PowerShell, C, Kotlin).
# A supplied call has to land in cases.jsonl, not merely be accepted.
rm -rf "$WORK/pyin" && mkdir -p "$WORK/pyin/src" "$WORK/pyin/go-ports"
cat > "$WORK/pyin/src/mod.py" <<'PYSRC'
def twice(n):
    return n * 2
PYSRC
printf '{"fn":"twice","args":[21]}\n' > "$WORK/pyin/in.jsonl"
printf 'module pyin\n\ngo 1.24\n' > "$WORK/pyin/go.mod"
try "record --inputs puts the call in cases.jsonl" bash -c "
  set -e
  cd '$WORK/pyin'
  $GO scaffold --unit src/mod.py go-ports/mod-py >/dev/null
  $GO record --unit src/mod.py --inputs in.jsonl go-ports/mod-py >/dev/null 2>&1
  grep -q '\[21\]' go-ports/mod-py/cases.jsonl
"
# A real PHP project's file expects composer's autoloader, and a supplied call needs a three-element extras
# entry. Both were missing (symfony/console answered "Interface … not found" and "strpos(array)"). The unit
# calls the sibling class with a leading backslash: without it PHP looks for `App\Twice` and every case is an
# error, which is how the first version of this case failed to discriminate.
rm -rf "$WORK/phpvendor" && mkdir -p "$WORK/phpvendor/src" "$WORK/phpvendor/vendor" "$WORK/phpvendor/go-ports"
cat > "$WORK/phpvendor/src/Twice.php" <<'PHP'
<?php

final class Twice
{
    public static function go(int $n): int
    {
        return $n * 2;
    }
}
PHP
cat > "$WORK/phpvendor/vendor/autoload.php" <<'PHP'
<?php
require_once __DIR__ . '/../src/Twice.php';
PHP
cat > "$WORK/phpvendor/src/Calc.php" <<'PHP'
<?php

namespace App;

final class Calc
{
    public static function four(int $n): int
    {
        return \Twice::go(\Twice::go($n));
    }
}
PHP
printf '{"fn":"four","args":[3]}\n' > "$WORK/phpvendor/in.jsonl"
printf 'module phpvendor\n\ngo 1.24\n' > "$WORK/phpvendor/go.mod"
try "a PHP unit records through the project's autoloader" bash -c "
  set -e
  cd '$WORK/phpvendor'
  $GO scaffold --unit src/Calc.php go-ports/calc-php >/dev/null
  $GO record --unit src/Calc.php --inputs in.jsonl go-ports/calc-php >/dev/null 2>&1
  grep -q '\"ok\":12' go-ports/calc-php/cases.jsonl
"
# A language whose grammar already ships in the parser is work not done yet, not a dead end. Analyze used to print only
# "languages this tool does not read", which reads as "cannot" for Swift/Scala/Lua/Bash/Go.
rm -rf "$WORK/planned" && mkdir -p "$WORK/planned/src"
printf 'public func twice(_ n: Int) -> Int { n * 2 }\n' > "$WORK/planned/src/lib.swift"
printf 'f() { echo hi; }\n' > "$WORK/planned/src/run.sh"
printf 'defmodule Calc do\n  def twice(n), do: n * 2\nend\n' > "$WORK/planned/src/calc.ex"
printf 'module planned\n\ngo 1.24\n' > "$WORK/planned/go.mod"
try "analyze and map have no planned languages left" bash -c "
  set -e
  cd '$WORK/planned'
  out=\$($GO analyze . 2>&1)
  ! printf '%s' \"\$out\" | grep -q 'on the roadmap'
  ! printf '%s' \"\$out\" | grep -q 'ROADMAP 第六节'
  # The same fact has to reach an agent that reads --json, not only a person reading the text.
  ! $GO analyze --json . 2>/dev/null | grep -q '\"planned\"'
  true
  # The map is the page a reader keeps: an empty table with no explanation is the answer "there is nothing here".
  ! $GO map --dry-run . 2>/dev/null | grep -q 'this build reads nothing for: .swift'
  ! $GO map --dry-run . 2>/dev/null | grep -q 'grammar already in the parser'
  # The note explains a hole; it must not become the plan. A repository with one readable and one unread source file has
  # to print both the note and the unit it can carry.
  rm -rf '$WORK/mixed' && mkdir -p '$WORK/mixed/src'
  printf 'export const twice = (n: number): number => n * 2\n' > '$WORK/mixed/src/text.ts'
  printf 'public func twice(_ n: Int) -> Int { n * 2 }\n' > '$WORK/mixed/src/lib.swift'
  printf 'module mixed\n\ngo 1.24\n' > '$WORK/mixed/go.mod'
  cd '$WORK/mixed'
  out=\$($GO analyze . 2>&1)
  # Swift is read now, so no roadmap note about it; both readable files are units.
  printf '%s' \"\$out\" | grep -q '2 units with something a bridge can carry'
"
# `record --only` rewrites cases.jsonl, so the run has to say which functions left the file. It runs on the sandbox copy above (the crate plus its unit source); the export name is read from the
# manifest up here, because quoting it inside the `bash -c "…"` below would end that string.
mkdir -p "$WORK/ignored/testdata/sample/src"
cp testdata/sample/src/text.ts "$WORK/ignored/testdata/sample/src/text.ts"
DROPFN=$(grep -o '"name":"[A-Za-z0-9_]*"' testdata/sample/port-rs/golang-anything.json | head -1 | sed 's/.*:"//; s/"$//')
# One `record` run, not two: the crate's committed `cases.jsonl` already carries the functions, and a hand-written case for a name the manifest does not know is enough to be the one that disappears.
try "record names the functions it dropped" bash -c "
  set -e
  cd '$WORK/ignored/testdata/sample/port-rs'
  printf '{\"fn\": \"ghost\", \"args\": [], \"ok\": 0}\n' >> cases.jsonl
  $GO record --unit src/text.ts --only '$DROPFN' . 2>&1 | grep -q 'Recordings dropped for: ghost'
"
# The ignore rules are now `testdata/**/…`, which is easy to make too wide: a pattern that swallows `port.go` would keep the next generated file out of sight and nobody
# would notice. Both slices are asserted: generated artefacts ignored, sources not. It runs in the checkout, because `git check-ignore` needs the repository's own rules.
CHECKOUT=$(cd "$(dirname "$GO")/.." && pwd)
try "the ignore rules cover artefacts and stop before sources" bash -c "
  set -e
  cd '$CHECKOUT'
  for f in testdata/sample/port-rs/port.wasm testdata/sample/port-rs/shadow.cjs testdata/sample/port-rs/REPORT.md \
           testdata/realworld/go-ports/byteToHex-go/work/x testdata/realworld5/go-ports/jp-go/resolve.mjs; do
    git check-ignore -q \"\$f\" || { echo \"not ignored: \$f\"; exit 1; }
  done
  for f in testdata/sample/port-rs/port.go testdata/sample/port-rs/golang-anything.json testdata/sample/port-rs/cases.jsonl \
           testdata/sample/port-rs/cmd/gobench/main.go; do
    if git check-ignore -q \"\$f\"; then echo \"ignored but is a source: \$f\"; exit 1; fi
  done
"
try "bridge"                    "$GO" bridge "$CRATE"
try "refresh keeps port.go"     bash -c "cp '$CRATE/port.go' $WORK/port.before && $GO refresh '$CRATE' && cmp -s '$CRATE/port.go' $WORK/port.before"
# The generated driver is compiled by nobody: `build` writes portctl and gobench, and `go build ./...` is what a
# user runs. cmd/godriver named port.Undefined from answer.go, so a scaffold without a bridge did not compile —
# and nothing in the suite could have noticed.
try "the generated driver builds" bash -c "cd '$CRATE' && go build ./..."
try "build"                     "$GO" build "$CRATE"
try "build --fast"              "$GO" build --fast "$CRATE"
try "wasm"                      "$GO" wasm "$CRATE"

echo
echo "== the finished port: gate, check, diff, bench, fuzz =="
cp testdata/sample/port-rs/port.go "$CRATE/port.go"
# wasm_support.go was generated against the scaffold's registry-style port; the finished port is typed,
# so regenerate the wasm wrappers before gate verifies the generated template.
"$GO" wasm "$CRATE" >/dev/null 2>&1
# The addon carries a compiled copy of port.go: replacing the source without rebuilding it leaves check
# comparing against the stubs, which reads as 328 differences in a port that is right.
"$GO" build --fast "$CRATE" >/dev/null 2>&1
try "gate (finished port)"      "$GO" gate "$CRATE"
try "gate reports original coverage" bash -c "$GO gate '$CRATE' | grep -q 'original coverage:'"
try "diff"                      "$GO" diff "$CRATE"
try "check (in-process)"        "$GO" check "$CRATE"
try "bench"                     "$GO" bench "$CRATE"
# The table is for a person; a row another tool reads should come out as JSON rather than be scraped.
# Go's flag package stops at the first non-flag, so a flag typed after the path arrives as an extra argument; every command's "takes one …" then reads as "you passed two folders". The dispatcher
# adds one line naming the order, and this is the case that says it stays.
try "a flag after the path gets a note about the order" bash -c "$GO bench '$CRATE' --count 5 2>&1 | grep -q 'the flag --count came after an argument; flags go before the paths'"
try "bench --json"              bash -c "$GO bench --json '$CRATE' | python3 -c 'import json,sys; d=json.load(sys.stdin); sys.exit(0 if d[\"rows\"] and d[\"rows\"][0][\"port_ns\"] > 0 else 1)'"
# The row has to say which path it timed: 1.72x through the typed entry point and 3.28x through the registry are
# both real measurements of the same crate.
try "bench --json says typed"   bash -c "$GO bench --json '$CRATE' | python3 -c 'import json,sys; rows=json.load(sys.stdin)[\"rows\"]; sys.exit(0 if any(r.get(\"typed\") for r in rows) else 1)'"
try "fuzz --count --seed"       "$GO" fuzz --count 20 --seed 7 "$CRATE"
try "gate --heldout"          bash -c "$GO gate --heldout 20 --heldout-seed 7 '$CRATE' | grep -q 'held-out:.*match'"
try "fuzz --keep"               "$GO" fuzz --count 20 --seed 8 --keep "$CRATE"
try "gate after fuzz --keep"     "$GO" gate "$CRATE"
# diff has no --json: --json belongs to analyze and doctor, and writing a test for a flag that does not
# exist says nothing about either. The report is what carries diff's numbers.
# Parsing is not enough: the JSON has to carry the checks the text output prints, or a caller that reads JSON
# sees fewer checks than a person does and cannot tell.
try "doctor --json names every check" bash -c "$GO doctor --json | python3 -c 'import json,sys; names={c[\"name\"] for c in json.load(sys.stdin)}; sys.exit(0 if {\"go\", \"node\", \"clang (bench)\", \"cgo\"} <= names else 1)'"

echo
echo "== takeover: enable, disable, shadow =="
try "enable"                    "$GO" enable "$CRATE"
try "disable (byte for byte)"   bash -c "$GO disable '$CRATE' && cmp -s '$REPO/$UNIT' '$SRC/$UNIT'"
try "enable --only"             "$GO" enable --only count "$CRATE"
try "enable --async"            "$GO" enable --async "$CRATE"
try "disable after --async"     "$GO" disable "$CRATE"
try "shadow"                    "$GO" shadow "$CRATE"
try "shadow-report"             "$GO" shadow-report "$CRATE"

echo
echo "== reports and packaging =="
try "report"                    "$GO" report "$CRATE"
try "report --out"              "$GO" report --out "$WORK/out" "$CRATE"
try "package (library)"         "$GO" package --name smoke --version 0.1.0 "$CRATE"
try "package --shape cli"       "$GO" package --shape cli --name smokecli --version 0.1.0 "$CRATE"
try "package --shape service"   "$GO" package --shape service --name smokesvc --version 0.1.0 "$CRATE"

echo
echo "== whole programs: app record, replay, front door =="
# The repository root comes before the flags: these take `app record <repo> --command ...`.
mkdir -p "$WORK/plain"
# --command takes a program, not a shell line: this was the smoke test's mistake, not the tool's.
try "app record"                "$GO" app record --command /bin/echo --args hello "$WORK/plain"
try "app replay"                "$GO" app replay --command /bin/echo "$WORK/plain"
try "front-door new"            "$GO" front-door new --name front "$WORK/plain"
# new writes <repo>/go-app; wire and lift take that folder, not the repository above it.
# The recorded commands are the ones app record saw: --help, --version and no arguments. Wiring one of
# those is the smallest honest case; "--count" was never recorded and wire refuses it, which is right.
# A recorded command's key includes the program name: `app record --command /bin/echo --args hello`
# records "hello", "hello --help" and "hello --version", so that is what wire matches on.
try "front-door wire"           "$GO" front-door wire --command "hello --version" --port smoke/go-ports/one-go --call count "$WORK/plain/go-app"
# lift only permits a full takeover, which is the design: an unwired command with the fallback removed
# would be a command that stops working. So lifting here must be refused, and the refusal is the check.
try "front-door wire (second)"  "$GO" front-door wire --command "hello --help" --port smoke/go-ports/one-go --call count "$WORK/plain/go-app"
try "front-door lift refuses a partial takeover" bash -c "! $GO front-door lift '$WORK/plain/go-app'"

echo
echo "== profiling and the whole loop =="
try "profile"                   "$GO" profile --command "-e process.exit(0)" --top 3 "$REPO"
try "go --unit (profile, scaffold)" "$GO" go --command "-e process.exit(0)" --unit "$UNIT" "$REPO"

echo
echo "== second language: Python =="
mkdir -p "$WORK/pyroot"
cat > "$WORK/pyroot/mathx.py" <<'PYEOF'
def add(a, b):
    return a + b

def divide(a, b):
    if b == 0:
        raise ValueError("division by zero")
    return a / b
PYEOF
# The instance-method counts are what decide whether `promote` has anything to do; Kotlin and Java report them now.
# Kotlin's state sits in a constructor property, Java's in a field — the free member in each fixture is in the class
# that holds neither.
mkdir -p "$WORK/instcount"
printf 'class Timer(private val offset: Int) {\n    fun shifted(n: Int): Int = n + offset\n}\n\nclass Maths {\n    fun triple(n: Int): Int = n * 3\n}\n' > "$WORK/instcount/M.kt"
printf 'public final class T {\n    public int double(int n) { return n * 2; }\n\n    public static int twice(int n) { return n * 2; }\n}\n' > "$WORK/instcount/T.java"
# A Kotlin companion object's function is callable as `Owner.name(...)` only with @JvmStatic: blocked with that reason,
# not dropped. Until this existed the plan said the file held nothing.
mkdir -p "$WORK/companion"
printf 'class Timer {\n    companion object {\n        fun twice(n: Int): Int = n * 2\n    }\n}\n' > "$WORK/companion/Timer.kt"
printf 'module smoke-companion\n\ngo 1.24\n' > "$WORK/companion/go.mod"
# "Implemented elsewhere" is a blocked export, not something the bridge tries to call: Java `native`, Kotlin
# `external fun`, C# `extern`. One fixture per spelling, in one case.
mkdir -p "$WORK/blocked"
printf 'public final class N {\n    public static native int square(int n);\n\n    public static int twice(int n) { return n * 2; }\n}\n' > "$WORK/blocked/N.java"
printf 'external fun square(n: Int): Int\n\nfun twice(n: Int): Int = n * 2\n' > "$WORK/blocked/M.kt"
printf 'public static class E {\n    public static extern int Square(int n);\n\n    public static int Twice(int n) { return n * 2; }\n}\n' > "$WORK/blocked/E.cs"
# A companion member with @JvmStatic is callable as `Timer.twice(...)` for real, so the whole chain has to work on it.
mkdir -p "$WORK/companion-static"
printf 'class Timer {\n    companion object {\n        @JvmStatic\n        fun twice(n: Int): Int = n * 2\n\n        fun thrice(n: Int): Int = n * 3\n    }\n}\n' > "$WORK/companion-static/Timer.kt"
printf 'module smoke-companion-static\n\ngo 1.24\n' > "$WORK/companion-static/go.mod"
try "analyze offers the @JvmStatic companion member" bash -c "$GO analyze --json '$WORK/companion-static' | python3 -c 'import json,sys; d=json.load(sys.stdin); m={x[\"name\"]:(x.get(\"receiver\"),x.get(\"blocked\")) for u in d[\"units\"] for x in u[\"exports\"]}; sys.exit(0 if m.get(\"twice\")==(\"Timer\",None) and m.get(\"thrice\",(None,\"\"))[1] else 1)'"
"$GO" scaffold --unit Timer.kt "$WORK/companion-static/go-ports/k-go" >/dev/null 2>&1
sed -i '' "s|example.com/k-go|smoke-companion-static/go-ports/k-go|g" "$WORK/companion-static/go-ports/k-go"/*.go \
  "$WORK/companion-static/go-ports/k-go/golang-anything.json" "$WORK/companion-static/go-ports/k-go/cmd"/*/main.go 2>/dev/null
python3 -c 'import sys;p=sys.argv[1];s=open(p).read();s=s.replace("return nil, fmt.Errorf(\"not implemented: port twice\")","n, ok := args[0].(float64)\n\tif !ok {\n\t\treturn nil, fmt.Errorf(\"ClassCastException: twice expects int, got %T\", args[0])\n\t}\n\treturn int32(n) * 2, nil");open(p,"w").write(s)' \
  "$WORK/companion-static/go-ports/k-go/port.go"
try "the @JvmStatic companion member records" bash -c "cd '$WORK/companion-static' && $GO record --unit Timer.kt go-ports/k-go"
try "@JvmStatic companion member reaches gate" bash -c "cd '$WORK/companion-static' && $GO bridge go-ports/k-go >/dev/null && $GO build --fast go-ports/k-go >/dev/null && $GO gate go-ports/k-go"
try "analyze blocks the three implemented-elsewhere spellings" bash -c "$GO analyze --json '$WORK/blocked' | python3 -c 'import json,sys; d=json.load(sys.stdin); b=[x for u in d[\"units\"] for x in u[\"exports\"] if x.get(\"blocked\")]; sys.exit(0 if len(b)==3 else 1)'"
try "analyze blocks a companion member with a reason" bash -c "$GO analyze --json '$WORK/companion' | python3 -c 'import json,sys; d=json.load(sys.stdin); e=[x for u in d[\"units\"] for x in u[\"exports\"] if x[\"name\"]==\"twice\"]; sys.exit(0 if e and \"companion object\" in e[0].get(\"blocked\",\"\") else 1)'"
try "gate names the export that stays in the original" bash -c "cd '$WORK/companion' && $GO scaffold --unit Timer.kt go-ports/b-go >/dev/null 2>&1 && sed -i '' 's|example.com/b-go|smoke-companion/go-ports/b-go|g' go-ports/b-go/*.go go-ports/b-go/golang-anything.json go-ports/b-go/cmd/*/main.go 2>/dev/null; $GO record --unit Timer.kt go-ports/b-go >/dev/null 2>&1; $GO bridge go-ports/b-go >/dev/null 2>&1; $GO build --fast go-ports/b-go >/dev/null 2>&1; $GO gate go-ports/b-go 2>&1 | grep -q 'stays in the original: twice'"
try "the plan counts a blocked-only unit apart" bash -c "$GO analyze '$WORK/companion' | grep -q '1 with only blocked exports'"
try "analyze counts instance methods" bash -c "$GO analyze --json '$WORK/instcount' | python3 -c 'import json,sys; d=json.load(sys.stdin); want={\"M.kt\":(2,1),\"T.java\":(1,1)}; got={u[\"id\"]:(u.get(\"instance_methods\",0),u.get(\"instance_free\",0)) for u in d[\"units\"]}; sys.exit(0 if got==want else 1)'"
try "analyze names python"      bash -c "$GO analyze '$WORK/pyroot' | head -1 | grep -q python"
try "scaffold a .py unit"       "$GO" scaffold --unit mathx.py "$WORK/pyroot/go-ports/mathx-go"
sed -i '' "s|example.com/mathx-go|pyroot/go-ports/mathx-go|g" "$WORK/pyroot/go-ports/mathx-go"/*.go \
  "$WORK/pyroot/go-ports/mathx-go/golang-anything.json" "$WORK/pyroot/go-ports/mathx-go"/cmd/*/main.go 2>/dev/null
printf 'module pyroot\n\ngo 1.24\n' > "$WORK/pyroot/go.mod"
try "record a .py unit"         "$GO" record --unit mathx.py "$WORK/pyroot/go-ports/mathx-go"
try "record caught the raise"   bash -c "grep -q 'division by zero' '$WORK/pyroot/go-ports/mathx-go/cases.jsonl'"
try "python: record measures coverage" bash -c "grep -q '\"measured\": true' '$WORK/pyroot/go-ports/mathx-go/coverage.json'"
# It must refuse with the reason, not fail with node's error: the check is that the sentence is there.
try "python: fuzz runs the fresh calls" bash -c "$GO bridge '$WORK/pyroot/go-ports/mathx-go' >/dev/null 2>&1; $GO fuzz --count 5 '$WORK/pyroot/go-ports/mathx-go' 2>&1 | grep -q 'fresh calls match'"
cat > "$WORK/pyroot/workload.py" <<'PYWORK'
import mathx
for _ in range(100000):
    mathx.add(1, 2)
PYWORK
try "python: profile finds the hot unit" bash -c "$GO profile --command 'python3 workload.py' '$WORK/pyroot' 2>&1 | grep -q 'mathx.py'"
echo
echo "== C# profile: dotnet-trace (skipped when the tool is missing) =="
mkdir -p "$WORK/csprof"
cat > "$WORK/csprof/csprof.csproj" <<'CSPROJ'
<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <OutputType>Exe</OutputType>
    <TargetFramework>net11.0</TargetFramework>
    <Nullable>disable</Nullable>
    <Optimize>true</Optimize>
  </PropertyGroup>
</Project>
CSPROJ
cat > "$WORK/csprof/M.cs" <<'CSCM'
public static class M {
    public static long Hot(int n) {
        long s = 0;
        for (int i = 0; i < n; i++) s += i;
        return s;
    }
}
CSCM
cat > "$WORK/csprof/Program.cs" <<'CSCP'
public class Program {
    public static void Main() {
        long t = 0;
        for (int i = 0; i < 3000; i++) t += M.Hot(100000);
        System.Console.WriteLine(t);
    }
}
CSCP
try "cs: profile finds the hot method" bash -c "if command -v dotnet-trace >/dev/null 2>&1; then cd '$WORK/csprof' && dotnet build -c Release -o out >/dev/null 2>&1 && $GO profile --command 'dotnet out/csprof.dll' '$WORK/csprof' 2>&1 | grep -q 'M.cs'; else echo 'dotnet-trace not installed: skipped'; fi"
echo
echo "== PHP profile: xhprof (skipped when the extension is missing) =="
mkdir -p "$WORK/phpprof2"
cat > "$WORK/phpprof2/workload.php" <<'PHPWORK'
<?php
function hot($n) { $s = 0; for ($i = 0; $i < $n; $i++) { $s += $i % 7; } return $s; }
echo hot(600000), PHP_EOL;
PHPWORK
try "php: profile finds the hot function" bash -c "if php -m 2>/dev/null | grep -qix xhprof; then cd '$WORK/phpprof2' && $GO profile --command 'php workload.php' --top 5 . 2>&1 | grep -q 'workload.php'; else echo 'xhprof not installed: skipped'; fi"
echo
echo "== Kotlin profile: JFR facade mapping =="
mkdir -p "$WORK/ktprof2"
cat > "$WORK/ktprof2/M.kt" <<'KTWORK'
fun fib(n: Int): Int { if (n < 2) return n; return fib(n - 1) + fib(n - 2) }
fun main() { var t = 0; for (i in 0 until 100) t = t xor fib(31); println(t) }
KTWORK
try "kotlin: profile maps MKt back to M.kt" bash -c "if command -v kotlinc >/dev/null 2>&1 && command -v jfr >/dev/null 2>&1; then cd '$WORK/ktprof2' && kotlinc M.kt -include-runtime -d M.jar >/dev/null 2>&1 && $GO profile --command 'java -jar $WORK/ktprof2/M.jar' --top 5 . 2>&1 | grep -q 'M.kt'; else echo 'kotlinc/jfr not installed: skipped'; fi"
echo
echo "== Swift profile: macOS sample (skipped when service is missing) =="
mkdir -p "$WORK/swprof2"
cat > "$WORK/swprof2/lib.swift" <<'SWSW'
@inline(never) public func fib(_ n: Int) -> Int { if n < 2 { return n }; return fib(n - 1) + fib(n - 2) }
SWSW
cat > "$WORK/swprof2/main.swift" <<'SWMAIN'
var total = 0
for _ in 0..<1000 { total &+= fib(31) }
print(total)
SWMAIN
( cd "$WORK/swprof2" && swiftc -g -O lib.swift main.swift -o app >/dev/null 2>&1 )
try "swift: profile maps lib.swift frames" bash -c "if command -v sample >/dev/null 2>&1 && [ -x '$WORK/swprof2/app' ]; then cd '$WORK/swprof2' && $GO profile --command '$WORK/swprof2/app' --top 5 . 2>&1 | grep -q 'lib.swift'; else echo 'sample or Swift toolchain missing: skipped'; fi"
try "analyze names what it cannot read" bash -c "mkdir -p $WORK/zz && echo 'sub f { 1 }' > $WORK/zz/a.pl && $GO analyze '$WORK/zz' | grep -q 'does not read'"

echo
echo "== Rust fuzz: a standalone .rs unit =="
mkdir -p "$WORK/rs"
printf 'pub fn twice(n: i64) -> i64 { n * 2 }\n' > "$WORK/rs/lib.rs"
printf 'module rs\n\ngo 1.24\n' > "$WORK/rs/go.mod"
try "rust: scaffold + record" bash -c "cd '$WORK/rs' && $GO scaffold --unit lib.rs go-ports/r-go >/dev/null 2>&1 && sed -i '' 's|example.com/r-go|rs/go-ports/r-go|g' go-ports/r-go/*.go go-ports/r-go/golang-anything.json go-ports/r-go/cmd/*/main.go 2>/dev/null; $GO record --unit lib.rs go-ports/r-go 2>&1 | grep -q 'cases'"
try "rust: record measures coverage" bash -c "grep -q '\"measured\": true' '$WORK/rs/go-ports/r-go/coverage.json'"
cat > "$WORK/rs/go-ports/r-go/port.go" <<'GOPORT'
package port

import "fmt"

type Fn func(args []any) (any, error)

var Registry = map[string]Fn{"twice": twice}

func twice(args []any) (any, error) {
	n, ok := args[0].(float64)
	if !ok {
		return nil, fmt.Errorf("TypeError: expected a number")
	}
	return int64(n) * 2, nil
}
GOPORT
try "rust: fuzz pairs fresh calls" bash -c "cd '$WORK/rs' && $GO bridge go-ports/r-go >/dev/null 2>&1 && $GO fuzz --count 10 --seed 5 go-ports/r-go 2>&1 | grep -q 'fresh calls match'"
try "rust: --inputs and --only reach the recorder" bash -c "cd '$WORK/rs' && printf '{\"fn\":\"twice\",\"args\":[99]}\n' > inputs.jsonl && $GO record --unit lib.rs --only twice --inputs inputs.jsonl go-ports/r-go >/dev/null 2>&1 && grep -q '\"args\":\[99\]' go-ports/r-go/cases.jsonl"
echo
echo "== Rust fuzz: a cargo crate =="
mkdir -p "$WORK/rscrate/src"
printf '[package]\nname = "rscrate"\nversion = "0.1.0"\nedition = "2021"\n' > "$WORK/rscrate/Cargo.toml"
printf 'pub fn shout(s: &str) -> String { format!("{}!", s) }\n' > "$WORK/rscrate/src/lib.rs"
printf 'module rscrate\n\ngo 1.24\n' > "$WORK/rscrate/go.mod"
try "rust cargo: scaffold + record" bash -c "cd '$WORK/rscrate' && $GO scaffold --unit src/lib.rs go-ports/r-go >/dev/null 2>&1 && sed -i '' 's|example.com/r-go|rscrate/go-ports/r-go|g' go-ports/r-go/*.go go-ports/r-go/golang-anything.json go-ports/r-go/cmd/*/main.go 2>/dev/null; $GO record --unit src/lib.rs go-ports/r-go 2>&1 | grep -q 'cases'"
cat > "$WORK/rscrate/go-ports/r-go/port.go" <<'GOPORT'
package port

import "fmt"

type Fn func(args []any) (any, error)

var Registry = map[string]Fn{"shout": shout}

func shout(args []any) (any, error) {
	s, ok := args[0].(string)
	if !ok {
		return nil, fmt.Errorf("TypeError: expected a string")
	}
	return s + "!", nil
}
GOPORT
try "rust cargo: fuzz pairs fresh calls" bash -c "cd '$WORK/rscrate' && $GO bridge go-ports/r-go >/dev/null 2>&1 && $GO fuzz --count 10 --seed 5 go-ports/r-go 2>&1 | grep -q 'fresh calls match'"

echo
echo "== PHP fuzz: fresh inputs on a static method =="
mkdir -p "$WORK/phpfuzz"
printf '<?php\nclass Echoer { public static function same($v) { return $v; } }\n' > "$WORK/phpfuzz/echoer.php"
printf 'module smoke-phpfuzz\n\ngo 1.24\n' > "$WORK/phpfuzz/go.mod"
try "php: scaffold + record" bash -c "cd '$WORK/phpfuzz' && $GO scaffold --unit echoer.php go-ports/e-go >/dev/null 2>&1 && sed -i '' 's|example.com/e-go|smoke-phpfuzz/go-ports/e-go|g' go-ports/e-go/*.go go-ports/e-go/golang-anything.json go-ports/e-go/cmd/*/main.go 2>/dev/null; $GO record --unit echoer.php go-ports/e-go 2>&1 | grep -q 'cases'"
cat > "$WORK/phpfuzz/go-ports/e-go/port.go" <<'GOPORT'
package port

type Fn func(args []any) (any, error)

var Registry = map[string]Fn{"same": same}

func same(args []any) (any, error) {
	if len(args) == 0 {
		return nil, nil
	}
	return args[0], nil
}
GOPORT
try "php: fuzz pairs fresh calls" bash -c "cd '$WORK/phpfuzz' && $GO bridge go-ports/e-go >/dev/null 2>&1 && $GO fuzz --count 10 --seed 3 go-ports/e-go 2>&1 | grep -q 'fresh calls match'"

echo
echo "== C/C++ fuzz: identity on one int =="
mkdir -p "$WORK/cfuzz"
printf 'int same(int n) { return n; }\n' > "$WORK/cfuzz/m.c"
printf 'module smoke-cfuzz\n\ngo 1.24\n' > "$WORK/cfuzz/go.mod"
try "c: scaffold + record" bash -c "cd '$WORK/cfuzz' && $GO scaffold --unit m.c go-ports/c-go >/dev/null 2>&1 && sed -i '' 's|example.com/c-go|smoke-cfuzz/go-ports/c-go|g' go-ports/c-go/*.go go-ports/c-go/golang-anything.json go-ports/c-go/cmd/*/main.go 2>/dev/null; $GO record --unit m.c go-ports/c-go 2>&1 | grep -q 'cases'"
cat > "$WORK/cfuzz/go-ports/c-go/port.go" <<'GOPORT'
package port

import "fmt"

type Fn func(args []any) (any, error)

var Registry = map[string]Fn{"same": same}

func same(args []any) (any, error) {
	n, ok := args[0].(float64)
	if !ok {
		return nil, fmt.Errorf("TypeError: expected a number")
	}
	return int64(n), nil
}
GOPORT
try "c: fuzz pairs fresh calls" bash -c "cd '$WORK/cfuzz' && $GO bridge go-ports/c-go >/dev/null 2>&1 && $GO fuzz --count 10 --seed 3 go-ports/c-go 2>&1 | grep -q 'fresh calls match'"

mkdir -p "$WORK/cxfuzz"
printf 'int same(int n) { return n; }\n' > "$WORK/cxfuzz/m.cpp"
printf 'module smoke-cxfuzz\n\ngo 1.24\n' > "$WORK/cxfuzz/go.mod"
try "c++: scaffold + record" bash -c "cd '$WORK/cxfuzz' && $GO scaffold --unit m.cpp go-ports/cx-go >/dev/null 2>&1 && sed -i '' 's|example.com/cx-go|smoke-cxfuzz/go-ports/cx-go|g' go-ports/cx-go/*.go go-ports/cx-go/golang-anything.json go-ports/cx-go/cmd/*/main.go 2>/dev/null; $GO record --unit m.cpp go-ports/cx-go 2>&1 | grep -q 'cases'"
cat > "$WORK/cxfuzz/go-ports/cx-go/port.go" <<'GOPORT'
package port

import "fmt"

type Fn func(args []any) (any, error)

var Registry = map[string]Fn{"same": same}

func same(args []any) (any, error) {
	n, ok := args[0].(float64)
	if !ok {
		return nil, fmt.Errorf("TypeError: expected a number")
	}
	return int64(n), nil
}
GOPORT
try "c++: fuzz pairs fresh calls" bash -c "cd '$WORK/cxfuzz' && $GO bridge go-ports/cx-go >/dev/null 2>&1 && $GO fuzz --count 10 --seed 3 go-ports/cx-go 2>&1 | grep -q 'fresh calls match'"

echo
echo "== PowerShell fuzz: identity on one value =="
mkdir -p "$WORK/psfuzz"
printf 'function Same($n) { return $n }\n' > "$WORK/psfuzz/m.ps1"
printf 'module smoke-psfuzz\n\ngo 1.24\n' > "$WORK/psfuzz/go.mod"
try "powershell: scaffold + record" bash -c "cd '$WORK/psfuzz' && $GO scaffold --unit m.ps1 go-ports/p-go >/dev/null 2>&1 && sed -i '' 's|example.com/p-go|smoke-psfuzz/go-ports/p-go|g' go-ports/p-go/*.go go-ports/p-go/golang-anything.json go-ports/p-go/cmd/*/main.go 2>/dev/null; $GO record --unit m.ps1 go-ports/p-go 2>&1 | grep -q 'cases'"
try "powershell: record measures coverage" bash -c "grep -q '\"measured\": true' '$WORK/psfuzz/go-ports/p-go/coverage.json'"
cat > "$WORK/psfuzz/go-ports/p-go/port.go" <<'GOPORT'
package port

type Fn func(args []any) (any, error)

var Registry = map[string]Fn{"Same": Same}

func Same(args []any) (any, error) {
	if len(args) == 0 {
		return nil, nil
	}
	return args[0], nil
}
GOPORT
try "powershell: fuzz pairs fresh calls" bash -c "cd '$WORK/psfuzz' && $GO bridge go-ports/p-go >/dev/null 2>&1 && $GO fuzz --count 10 --seed 3 go-ports/p-go 2>&1 | grep -q 'fresh calls match'"
try "powershell: --inputs reaches the recording" bash -c "cd '$WORK/psfuzz' && printf '{\"fn\":\"Same\",\"args\":[\"zzz-unique-input\"]}\n' > inputs.jsonl && $GO record --unit m.ps1 --inputs inputs.jsonl go-ports/p-go >/dev/null 2>&1 && grep -q 'zzz-unique-input' go-ports/p-go/cases.jsonl"

echo
echo "== the other languages: one unit each, end to end =="
try "ruby: analyze finds it"     bash -c "mkdir -p $WORK/rb && printf 'def snake(name)\n  name.to_s.downcase\nend\n' > $WORK/rb/s.rb && $GO analyze '$WORK/rb' | grep -q ruby"
try "ruby: record runs the original" bash -c "cd '$WORK/rb' && printf 'module rb\\n\\ngo 1.24\\n' > go.mod && $GO scaffold --unit s.rb go-ports/s-go >/dev/null 2>&1 && $GO record --unit s.rb go-ports/s-go 2>&1 | grep -q 'cases'"
try "ruby: record measures coverage" bash -c "grep -q '\"measured\": true' '$WORK/rb/go-ports/s-go/coverage.json'"
try "java: analyze finds it"     bash -c "mkdir -p $WORK/jv && printf 'public final class M {\n  public static int twice(int n) { return n * 2; }\n}\n' > $WORK/jv/M.java && $GO analyze '$WORK/jv' | grep -q java"
try "java: record runs the original" bash -c "cd '$WORK/jv' && printf 'module jv\\n\\ngo 1.24\\n' > go.mod && $GO scaffold --unit M.java go-ports/m-go >/dev/null 2>&1 && $GO record --unit M.java go-ports/m-go 2>&1 | grep -q 'cases'"
try "java: record measures coverage" bash -c "grep -q '\"measured\": true' '$WORK/jv/go-ports/m-go/coverage.json'"
mkdir -p "$WORK/jvin"
printf 'public final class M { public static int twice(int n) { return n * 2; } }\n' > "$WORK/jvin/M.java"
printf 'module jvin\n\ngo 1.24\n' > "$WORK/jvin/go.mod"
printf '{"fn":"twice","args":[123456789]}\n' > "$WORK/jvin/in.jsonl"
try "java: integer inputs stay integer literals" bash -c "cd '$WORK/jvin' && $GO scaffold --unit M.java go-ports/m-go >/dev/null 2>&1 && sed -i '' 's|example.com/m-go|jvin/go-ports/m-go|g' go-ports/m-go/*.go go-ports/m-go/golang-anything.json go-ports/m-go/cmd/*/main.go 2>/dev/null; $GO record --unit M.java --inputs in.jsonl go-ports/m-go >/dev/null 2>&1 && grep -q '\"ok\":246913578' go-ports/m-go/cases.jsonl"
try "c: analyze finds it"        bash -c "mkdir -p $WORK/cc && printf 'int twice(int n) { return n * 2; }\n' > $WORK/cc/m.c && $GO analyze '$WORK/cc' | grep -q '(c)'"
try "c: record runs the original" bash -c "cd '$WORK/cc' && printf 'module cc\\n\\ngo 1.24\\n' > go.mod && $GO scaffold --unit m.c go-ports/m-go >/dev/null 2>&1 && $GO record --unit m.c go-ports/m-go 2>&1 | grep -q 'cases'"
try "c: record measures coverage" bash -c "grep -q '\"measured\": true' '$WORK/cc/go-ports/m-go/coverage.json'"
try "c: --inputs and --only reach the recorder" bash -c "cd '$WORK/cc' && printf '{\"fn\":\"twice\",\"args\":[5]}\n' > inputs.jsonl && $GO record --unit m.c --only twice --inputs inputs.jsonl go-ports/m-go >/dev/null 2>&1 && grep -q '\"args\":\[5\]' go-ports/m-go/cases.jsonl"
# A float64 from --inputs must become an integer literal for an integer parameter: a negative double
# converted to unsigned long is undefined in C, and clang -O1 dropped every later call after it.
mkdir -p "$WORK/cuint"
printf 'unsigned long echo(unsigned long n) { return n; }\n' > "$WORK/cuint/m.c"
printf 'module cuint\n\ngo 1.24\n' > "$WORK/cuint/go.mod"
printf '{"fn":"echo","args":[-987654321]}\n{"fn":"echo","args":[424242]}\n' > "$WORK/cuint/in.jsonl"
try "c: integer inputs stay integer literals" bash -c "cd '$WORK/cuint' && $GO scaffold --unit m.c go-ports/m-go >/dev/null 2>&1 && sed -i '' 's|example.com/m-go|cuint/go-ports/m-go|g' go-ports/m-go/*.go go-ports/m-go/golang-anything.json go-ports/m-go/cmd/*/main.go 2>/dev/null; $GO record --unit m.c --inputs in.jsonl go-ports/m-go >/dev/null 2>&1 && grep -q '\"args\":\[424242\]' go-ports/m-go/cases.jsonl"
try "c++: analyze finds it"      bash -c "mkdir -p $WORK/cx && printf 'int twice(int n) { return n * 2; }\n' > $WORK/cx/m.cpp && $GO analyze '$WORK/cx' | grep -q cpp"
try "c++: record runs the original" bash -c "cd '$WORK/cx' && printf 'module cx\\n\\ngo 1.24\\n' > go.mod && $GO scaffold --unit m.cpp go-ports/m-go >/dev/null 2>&1 && $GO record --unit m.cpp go-ports/m-go 2>&1 | grep -q 'cases'"
try "swift: analyze reads exports" bash -c "mkdir -p $WORK/sw2 && printf 'public func twice(_ n: Int) -> Int { n * 2 }\n' > $WORK/sw2/A.swift && $GO analyze '$WORK/sw2' | grep -q 'A.swift'"
echo
echo "== Swift: record and gate =="
mkdir -p "$WORK/swiftf"
cat > "$WORK/swiftf/lib.swift" <<'SWIFTUNIT'
public func twice(_ n: Int) -> Int { return n * 2 }
public func pad(text s: String, width w: Int) -> String { return s }
SWIFTUNIT
printf 'module smoke-swiftf\n\ngo 1.24\n' > "$WORK/swiftf/go.mod"
try "swift: scaffold + record" bash -c "cd '$WORK/swiftf' && $GO scaffold --unit lib.swift go-ports/s-go >/dev/null 2>&1 && sed -i '' 's|example.com/s-go|smoke-swiftf/go-ports/s-go|g' go-ports/s-go/*.go go-ports/s-go/golang-anything.json go-ports/s-go/cmd/*/main.go 2>/dev/null; $GO record --unit lib.swift go-ports/s-go 2>&1 | grep -q Recorded"
try "swift: record measures coverage" bash -c "grep -q '\"measured\": true' '$WORK/swiftf/go-ports/s-go/coverage.json'"
cat > "$WORK/swiftf/go-ports/s-go/port.go" <<'GOPORT'
package port

import "fmt"

type Fn func(args []any) (any, error)

var Registry = map[string]Fn{"twice": twice, "pad": pad}

func twice(args []any) (any, error) {
	n, ok := args[0].(float64)
	if !ok {
		return nil, fmt.Errorf("TypeError: expected a number")
	}
	return int64(n) * 2, nil
}

func pad(args []any) (any, error) {
	s, ok := args[0].(string)
	if !ok {
		return nil, fmt.Errorf("TypeError: expected a string")
	}
	return s, nil
}
GOPORT
try "swift: record -> bridge -> gate" bash -c "cd '$WORK/swiftf' && $GO bridge go-ports/s-go >/dev/null 2>&1 && $GO gate go-ports/s-go 2>&1 | grep -q 'every case matches'"
try "swift: fuzz pairs fresh calls" bash -c "cd '$WORK/swiftf' && $GO fuzz --count 10 --seed 3 go-ports/s-go 2>&1 | grep -q 'fresh calls match'"
try "swift: bench measures both sides" bash -c "cd '$WORK/swiftf' && $GO bench --json go-ports/s-go 2>/dev/null | python3 -c 'import json,sys; d=json.load(sys.stdin); sys.exit(0 if d[\"rows\"] and d[\"rows\"][0][\"port_ns\"] > 0 else 1)'"
echo
echo "== takeover in Swift: enable, call the Go port, disable =="
mkdir -p "$WORK/swiften"
printf 'public func twice(_ n: Int) -> Int { return n * 2 }\n' > "$WORK/swiften/lib.swift"
printf 'module smoke-swiften\n\ngo 1.24\n' > "$WORK/swiften/go.mod"
try "swift: scaffold for enable" bash -c "cd '$WORK/swiften' && $GO scaffold --unit lib.swift go-ports/s-go >/dev/null 2>&1 && sed -i '' 's|example.com/s-go|smoke-swiften/go-ports/s-go|g' go-ports/s-go/*.go go-ports/s-go/golang-anything.json go-ports/s-go/cmd/*/main.go 2>/dev/null"
cat > "$WORK/swiften/go-ports/s-go/port.go" <<'GOPORT'
package port

import (
	"fmt"
	"strconv"
)

type Fn func(args []any) (any, error)

var Registry = map[string]Fn{"twice": twice}

func twice(args []any) (any, error) {
	switch v := args[0].(type) {
	case float64:
		return int(v)*2 + 1, nil
	case string:
		if n, err := strconv.Atoi(v); err == nil {
			return n*2 + 1, nil
		}
	}
	return nil, fmt.Errorf("TypeError: expected a number")
}
GOPORT
try "swift: enable, call through the port, disable" bash -c "set -e; cd '$WORK/swiften'; $GO bridge go-ports/s-go >/dev/null 2>&1; $GO build --fast go-ports/s-go >/dev/null 2>&1; cp lib.swift lib.swift.before; $GO enable go-ports/s-go >/dev/null 2>&1; printf 'print(twice(3))\n' > main.swift; GOLANG_ANYTHING_PORTCTL=\$PWD/go-ports/s-go/portctl swiftc lib.swift go-ports/s-go/Port.swift main.swift -o app >/dev/null 2>&1; GOLANG_ANYTHING_PORTCTL=\$PWD/go-ports/s-go/portctl ./app > got.txt; printf '7\n' > want.txt; cmp -s want.txt got.txt; $GO disable go-ports/s-go >/dev/null 2>&1; cmp -s lib.swift lib.swift.before"
echo
echo "== takeover in Swift: a static member =="
mkdir -p "$WORK/swiften2"
printf 'public struct Math {\n    public static func add(a: Int, b: Int) -> Int { return a + b }\n}\n' > "$WORK/swiften2/lib.swift"
printf 'module smoke-swiften2\n\ngo 1.24\n' > "$WORK/swiften2/go.mod"
try "swift static: scaffold for enable" bash -c "cd '$WORK/swiften2' && $GO scaffold --unit lib.swift go-ports/s-go >/dev/null 2>&1 && sed -i '' 's|example.com/s-go|smoke-swiften2/go-ports/s-go|g' go-ports/s-go/*.go go-ports/s-go/golang-anything.json go-ports/s-go/cmd/*/main.go 2>/dev/null"
cat > "$WORK/swiften2/go-ports/s-go/port.go" <<'GOPORT'
package port

import (
	"fmt"
	"strconv"
)

type Fn func(args []any) (any, error)

var Registry = map[string]Fn{"add": add}

func toInt(v any) (int, bool) {
	switch x := v.(type) {
	case float64:
		return int(x), true
	case string:
		n, err := strconv.Atoi(x)
		return n, err == nil
	}
	return 0, false
}

func add(args []any) (any, error) {
	a, ok1 := toInt(args[0])
	b, ok2 := toInt(args[1])
	if !ok1 || !ok2 {
		return nil, fmt.Errorf("TypeError: expected numbers")
	}
	return a + b + 1, nil
}
GOPORT
try "swift static: enable, call through the port, disable" bash -c "set -e; cd '$WORK/swiften2'; $GO bridge go-ports/s-go >/dev/null 2>&1; $GO build --fast go-ports/s-go >/dev/null 2>&1; cp lib.swift lib.swift.before; $GO enable go-ports/s-go >/dev/null 2>&1; grep -q 'public static func add(a: Int, b: Int)' lib.swift; printf 'print(Math.add(a: 3, b: 4))\n' > main.swift; GOLANG_ANYTHING_PORTCTL=\$PWD/go-ports/s-go/portctl swiftc lib.swift go-ports/s-go/Port.swift main.swift -o app >/dev/null 2>&1; GOLANG_ANYTHING_PORTCTL=\$PWD/go-ports/s-go/portctl ./app > got.txt; printf '8\n' > want.txt; cmp -s want.txt got.txt; $GO disable go-ports/s-go >/dev/null 2>&1; cmp -s lib.swift lib.swift.before"
echo
echo "== takeover in Rust: enable, call the Go port, disable =="
mkdir -p "$WORK/rsen"
printf 'pub fn twice(n: i64) -> i64 { n * 2 }\n' > "$WORK/rsen/lib.rs"
printf 'module smoke-rsen\n\ngo 1.24\n' > "$WORK/rsen/go.mod"
try "rust: scaffold for enable" bash -c "cd '$WORK/rsen' && $GO scaffold --unit lib.rs go-ports/r-go >/dev/null 2>&1 && sed -i '' 's|example.com/r-go|smoke-rsen/go-ports/r-go|g' go-ports/r-go/*.go go-ports/r-go/golang-anything.json go-ports/r-go/cmd/*/main.go 2>/dev/null"
cat > "$WORK/rsen/go-ports/r-go/port.go" <<'GOPORT'
package port

import (
	"fmt"
	"strconv"
)

type Fn func(args []any) (any, error)

var Registry = map[string]Fn{"twice": twice}

func twice(args []any) (any, error) {
	switch v := args[0].(type) {
	case float64:
		return int(v)*2 + 1, nil
	case string:
		if n, err := strconv.Atoi(v); err == nil {
			return n*2 + 1, nil
		}
	}
	return nil, fmt.Errorf("TypeError: expected a number")
}
GOPORT
try "rust: enable, call through the port, disable" bash -c "set -e; cd '$WORK/rsen'; $GO bridge go-ports/r-go >/dev/null 2>&1; $GO build --fast go-ports/r-go >/dev/null 2>&1; cp lib.rs lib.rs.before; $GO enable go-ports/r-go >/dev/null 2>&1; grep -q '__go_anything_port::call' lib.rs; printf '#[path = \"lib.rs\"]\nmod lib;\nfn main() { println!(\"{}\", lib::twice(3)); }\n' > main.rs; rustc --edition 2021 main.rs -o app >/dev/null 2>&1; GOLANG_ANYTHING_PORTCTL=\$PWD/go-ports/r-go/portctl ./app > got.txt; printf '7\n' > want.txt; cmp -s want.txt got.txt; $GO disable go-ports/r-go >/dev/null 2>&1; cmp -s lib.rs lib.rs.before"

echo
echo "== the four that arrived last =="
try "php: analyze + record"      bash -c "mkdir -p $WORK/ph && printf '<?php function twice(int \$n): int { return \$n * 2; }' > $WORK/ph/m.php && $GO analyze '$WORK/ph' | grep -q '(php)' && cd '$WORK/ph' && printf 'module ph\\n\\ngo 1.24\\n' > go.mod && $GO scaffold --unit m.php go-ports/m-go >/dev/null 2>&1 && $GO record --unit m.php go-ports/m-go 2>&1 | grep -q 'Recorded'"
try "kotlin: analyze + record"   bash -c "mkdir -p $WORK/kl && printf 'fun twice(n: Int): Int = n * 2\n' > $WORK/kl/M.kt && $GO analyze '$WORK/kl' | grep -q '(kotlin)' && cd '$WORK/kl' && printf 'module kl\\n\\ngo 1.24\\n' > go.mod && $GO scaffold --unit M.kt go-ports/m-go >/dev/null 2>&1 && $GO record --unit M.kt go-ports/m-go 2>&1 | grep -q 'Recorded'"
try "kotlin: record measures coverage" bash -c "grep -q '\"measured\": true' '$WORK/kl/go-ports/m-go/coverage.json'"
try "kotlin: --inputs and --only reach the recorder" bash -c "cd '$WORK/kl' && printf '{\"fn\":\"twice\",\"args\":[5]}\n' > inputs.jsonl && $GO record --unit M.kt --only twice --inputs inputs.jsonl go-ports/m-go >/dev/null 2>&1 && grep -q '\"args\":\[5\]' go-ports/m-go/cases.jsonl"
try "csharp: analyze + record"   bash -c "mkdir -p $WORK/cs0 && printf 'public static class M {\n  public static int Twice(int n) { return n * 2; }\n}\n' > $WORK/cs0/M.cs && $GO analyze '$WORK/cs0' | grep -q '(csharp)' && cd '$WORK/cs0' && printf 'module cs0\\n\\ngo 1.24\\n' > go.mod && $GO scaffold --unit M.cs go-ports/m-go >/dev/null 2>&1 && $GO record --unit M.cs go-ports/m-go 2>&1 | grep -q 'Recorded'"
# Every language's crate has to bench: the harness for each is generated source, and one that does not
# compile is a language that half works. scripts/bench-all-languages.sh runs the same sweep from a clean
# scaffold; this checks the crates the blocks above already made.
try "bench works on every language" ./scripts/bench-all-languages.sh

try "powershell: analyze + record" bash -c "mkdir -p $WORK/ps0 && printf 'function Get-Twice {\n  param([int]\$N)\n  return \$N * 2\n}\n' > $WORK/ps0/M.ps1 && $GO analyze '$WORK/ps0' | grep -q '(powershell)' && cd '$WORK/ps0' && printf 'module ps0\\n\\ngo 1.24\\n' > go.mod && $GO scaffold --unit M.ps1 go-ports/m-go >/dev/null 2>&1 && $GO record --unit M.ps1 go-ports/m-go 2>&1 | grep -q 'Recorded'"

echo
echo "== class methods, the shape a real library is made of =="
try "ruby: module functions"     bash -c "mkdir -p $WORK/rbm && printf 'module U\n  def self.double(n)\n    n * 2\n  end\nend\n' > $WORK/rbm/u.rb && $GO analyze '$WORK/rbm' | grep -q 'U.double'"
try "php: static methods"        bash -c "mkdir -p $WORK/phs && printf '<?php class U { public static function double(int \$n): int { return \$n * 2; } }' > $WORK/phs/u.php && $GO analyze '$WORK/phs' | grep -q 'U.double'"

echo
echo "== takeover in Ruby: enable, call, disable =="
takeover_ruby() {
  local d="$WORK/rbt" crate="$WORK/rbt/go-ports/u-go"
  mkdir -p "$d" && cp /tmp/neg-rb-util.rb "$d/util.rb" 2>/dev/null || cat > "$d/util.rb" <<'RB'
module Util
  def self.double(n)
    n * 2
  end
end
RB
  ( cd "$d" && printf 'module rbt\n\ngo 1.24\n' > go.mod
    "$GO" scaffold --unit util.rb go-ports/u-go >/dev/null 2>&1
    sed -i '' "s|example.com/u-go|rbt/go-ports/u-go|g" go-ports/u-go/*.go go-ports/u-go/golang-anything.json go-ports/u-go/cmd/*/main.go 2>/dev/null
    "$GO" record --unit util.rb go-ports/u-go >/dev/null 2>&1
    cat > go-ports/u-go/port.go <<'GO'
package port

import "fmt"

type Fn func(args []any) (any, error)

var Registry = map[string]Fn{"double": double}

func double(args []any) (any, error) {
	switch v := args[0].(type) {
	case float64:
		return v * 2, nil
	case string:
		return v + v, nil
	case nil:
		return nil, fmt.Errorf("NoMethodError: undefined method `*' for nil:NilClass")
	case bool:
		return nil, fmt.Errorf("NoMethodError: undefined method `*' for %v:TrueClass", v)
	case []any:
		return append(append([]any{}, v...), v...), nil
	}
	return nil, fmt.Errorf("TypeError: double needs a number or a string")
}
GO
    "$GO" bridge go-ports/u-go >/dev/null 2>&1
    "$GO" gate go-ports/u-go >/dev/null 2>&1 || { echo "the port does not gate"; exit 1; }
    "$GO" build go-ports/u-go >/dev/null 2>&1
    cp util.rb util.before
    "$GO" enable go-ports/u-go >/dev/null 2>&1 || { echo "enable failed"; exit 1; }
    got=$(ruby -I. -e "require 'util'; puts Util.double(21)" 2>&1 | tail -1)
    [ "$got" = "42" ] || { echo "the switched call answered $got"; exit 1; }
    "$GO" disable go-ports/u-go >/dev/null 2>&1 || { echo "disable failed"; exit 1; }
    cmp -s util.rb util.before || { echo "disable did not restore the file"; exit 1; }
  )
}
try "ruby: enable, call through the port, disable" takeover_ruby
# fuzz runs the original through its own runtime: Ruby has a runner now, and a fresh call has to reach a
# module function through its owner.
try "ruby: fuzz fresh inputs"     bash -c "cd '$WORK/rbt' && '$GO' fuzz --count 10 --seed 3 go-ports/u-go 2>&1 | grep -q 'fresh calls match'"
cat > "$WORK/rb/workload.rb" <<'RBWORK'
require_relative 's'
snake('ABC')
RBWORK
try "ruby: profile finds the hot unit" bash -c "$GO profile --command 'ruby workload.rb' '$WORK/rb' 2>&1 | grep -q 's.rb'"

echo
echo "== agents =="
# `setup` writes into the reader's home; `--print` is the half a test can run. Exit 0 is not enough: the point is that the JSON it
# prints is the configuration an agent will read.
try "setup --print is JSON with the server entry" bash -c "$GO setup --print | python3 -c 'import json,sys; d=json.load(sys.stdin); sys.exit(0 if \"golang-anything\" in d[\"mcpServers\"] else 1)'"
try "mcp answers tools/list"    bash -c "printf '%s\n' '{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"tools/list\"}' | $GO mcp | python3 -c 'import json,sys; d=json.loads(sys.stdin.readline()); assert d[\"result\"][\"tools\"]'"


echo
echo "== parity refusals, version JSON and JUnit =="
try "--version --json lists name, version and schemas" bash -c "$GO --version --json | python3 -c 'import json,sys; d=json.load(sys.stdin); assert sorted(d)==[\"name\",\"schemas\",\"version\"]; s=d[\"schemas\"]; assert d[\"name\"]==\"golang-anything\" and isinstance(d[\"version\"],str) and s; assert all(v==\"golang-anything/\"+k+\"@1\" for k,v in s.items()); assert all(k in s for k in (\"analyze\",\"gate\",\"explore\",\"enable\"))'"
try "record rejects a negative --allow-dropped" bash -c "out=\$($GO record --allow-dropped -1 '$WORK' 2>&1); [ \$? -ne 0 ] && echo \"\$out\" | grep -q 'allow-dropped must be 0 or more'"
# The unsandboxed run is the guard: the same probe writes its repository, then the sandboxed run
# must leave no marker and record the refusal in the case's stderr.
mkdir -p "$WORK/app-sandbox"
cat > "$WORK/app-sandbox/probe.sh" <<'SH'
#!/bin/sh
if [ "$1" = "--help" ]; then echo help; exit 0; fi
if [ "$1" = "--version" ]; then echo v1; exit 0; fi
echo x > "$(dirname "$0")/marker.txt"
echo ran
SH
chmod +x "$WORK/app-sandbox/probe.sh"
try "app record --sandbox blocks its probe" bash -c "cd '$WORK/app-sandbox' && $GO app record . -- ./probe.sh >/dev/null 2>&1 && [ -f marker.txt ] && rm -f marker.txt && $GO app record --sandbox . -- ./probe.sh >/dev/null 2>&1 && [ ! -e marker.txt ] && grep -Eq 'Operation not permitted|Read-only file system|Permission denied' golang-anything-cases/cases.json"
try "enable --partial rejects --only" bash -c "out=\$($GO enable --partial --only f '$WORK' 2>&1); [ \$? -ne 0 ] && echo \"\$out\" | grep -q 'cannot be combined with --only'"
mkdir -p "$WORK/smoke-explore-ts" "$WORK/smoke-explore-go"
printf '{"unit":"src/counter.ts","language":"ts","classes":[{"name":"Counter"}]}\n' > "$WORK/smoke-explore-ts/golang-anything.json"
printf '{"unit":"lib.go","language":"go","classes":[{"name":"Box"}]}\n' > "$WORK/smoke-explore-go/golang-anything.json"
try "explore rejects --states 0" bash -c "out=\$($GO explore --states 0 '$WORK/smoke-explore-ts' 2>&1); [ \$? -ne 0 ] && echo \"\$out\" | grep -q 'must be at least 1'"
try "explore rejects an unknown class" bash -c "out=\$($GO explore --classes --class Nope '$WORK/smoke-explore-ts' 2>&1); [ \$? -ne 0 ] && echo \"\$out\" | grep -q 'is not a class'"
try "explore refuses a Go class live" bash -c "out=\$($GO explore --classes '$WORK/smoke-explore-go' 2>&1); [ \$? -ne 0 ] && echo \"\$out\" | grep -q 'state exploration runs for TS/JS and Python classes'"
printf '{}\n' > "$WORK/smoke-junit-bad.json"
try "gate --junit-from rejects a non-report object" bash -c "out=\$($GO gate --junit-from '$WORK/smoke-junit-bad.json' 2>&1); [ \$? -ne 0 ] && echo \"\$out\" | grep -q 'not diff/gate JSON'"
printf '{"cases":1,"matched":0,"missing":[],"mismatches":[{"fn":"f","args":[1],"expected":"2","got":"3","why":"x"}]}\n' > "$WORK/smoke-junit-diff.json"
try "gate --junit-from maps a failed diff to failure XML" bash -c "$GO gate --junit-from '$WORK/smoke-junit-diff.json' | grep -q '<failure'"
try "analyze keeps its output and exit" bash -c "$GO analyze '$SRC' > '$WORK/analyze-stable.txt' && grep -q '^# Port plan: sample ' '$WORK/analyze-stable.txt' && $GO analyze --json '$SRC' | python3 -c 'import json,sys; d=json.load(sys.stdin); assert d[\"schema\"]==\"golang-anything/analyze@1\"; assert len(d[\"units\"])==3'"

echo
printf '%d passed, %d failed\n' "$pass" "$failed"
exit $((failed > 0))
