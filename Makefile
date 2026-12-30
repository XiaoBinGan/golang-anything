# The two commands a person needs: one to build, one to check everything the project claims.
#
# Everything runs from this directory with the toolchain in PATH. On a machine where brew's go and a
# goenv GOROOT disagree, `make GOROOT=... check` is the way to say which one to use.
GO ?= go
BIN ?= bin
ANALYZE_CANDIDATE ?= $(BIN)/golang-anything-analyze
SHELL := /bin/bash

.PHONY: all build test vet check contract evidence matrix smoke perf perf-analyze negative clean hooks gate perf-gate

all: build

build:
	./scripts/build.sh $(BIN)

# The Go half: unit tests for every package, with cgo on so the parser is the real one.
test:
	. ./scripts/env.sh && CGO_ENABLED=1 $(GO) test ./...

# Everything the project claims, in the order a person would check it: the shared rules, then the
# crates, then the claims about the tool as a whole.
# Formatting and vet: every commit in this repository was checked by hand (`gofmt -l`) and by nothing else. Both pass
# today, so this is the cheapest moment to make them a gate rather than a habit. `testdata/` is generated crates, not
# this repository's own source.
vet:
	@unformatted="$$(git ls-files '*.go' | grep -v -e '^testdata/' -e '^benchmarks/fixtures/' | xargs gofmt -l)"; \
	 test -z "$$unformatted" || (echo "gofmt wants to change:"; echo "$$unformatted"; exit 1)
	. ./scripts/env.sh && CGO_ENABLED=1 $(GO) vet ./...

# Opt-in, never part of `check`: a hook that is installed without being asked for is the kind of surprise this repository avoids.
hooks:
	git config core.hooksPath scripts/hooks
	@echo "pre-push hook installed: format, build, docs before every push"

# `matrix` is not a prerequisite: `contract` runs `scripts/matrix.sh` itself and fails when a crate cannot gate, check or build, so running it
# twice in one `make check` only costs time. `make matrix` stays for a person who wants to see the table.
check: build vet test contract evidence smoke
	@echo
	@echo "all checks passed"

contract:
	GO=$(BIN)/golang-anything ./scripts/contract.sh

matrix:
	GO=$(BIN)/golang-anything ./scripts/matrix.sh

# `check` runs contract first and stops when it fails, so evidence is told not to run it a second time (about 20s of the run).
evidence:
	CONTRACT_ALREADY_RAN=1 GO=$(BIN)/golang-anything ./scripts/evidence.sh

# Every command and every flag that changes behaviour, once, on a throwaway copy.
smoke:
	GO=$(BIN)/golang-anything ./scripts/smoke.sh

perf:
	GO=$(BIN)/golang-anything GOLANG_ANYTHING_PARSE=$(BIN)/golang-anything-cgo ./scripts/perf.sh

# Paired analyze A/B regression check (fixture + repository root). ANALYZE_BASELINE is the
# known-good binary from an earlier build; ANALYZE_ARGS adds e.g. --pairs 9 --out FILE.
perf-analyze:
	@test -n "$(ANALYZE_BASELINE)" || { \
	  echo "perf-analyze: set ANALYZE_BASELINE to the known-good analyze binary" >&2; \
	  exit 2; \
	}
	python3 benchmarks/analyze_ab.py --baseline "$(ANALYZE_BASELINE)" --candidate "$(ANALYZE_CANDIDATE)" $(ANALYZE_ARGS)

# The merge decision, in one command: the three gates CONTRIBUTING asks for, in the order it asks for them. Running two of the three is the mistake
# this target exists to make impossible.
gate: check negative perf-gate

perf-gate:
	./scripts/bench-all-languages.sh

# Slow and destructive on purpose: every check is run against a known break and must fail. This is the
# reason to believe `make check`, so it is its own target rather than part of it.
negative:
	./scripts/negative.sh

# `bin` was the only thing this removed, and the crates' own build output (`work/`, `portctl`) is what fills testdata — 131 MB here against 4 MB of tracked files.
clean:
	@for m in $$(git ls-files 'testdata/**/golang-anything.json' 'testdata/**/PORT-MAP.md' | xargs -n1 dirname | sort -u); do \
	  [ -x "$(BIN)/golang-anything" ] && "$(BIN)/golang-anything" clean "$$m" >/dev/null 2>&1 || true; \
	done
	rm -rf $(BIN)
	# And what the per-crate `clean` never touches: `port.wasm`, `libport.dylib`, `package/`, `__pycache__`. `-x` takes ignored files too, `-d` directories; tracked files are kept, so
	# this is "back to what a clone holds" rather than "empty the folder".
	@git clean -Xdfq testdata
	@du -sh testdata 2>/dev/null | awk '{print "testdata now " $$1}' || true
