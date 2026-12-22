package obligations

import (
	"fmt"
	"strings"
)

// This file ports the identifier and semantic-digest helpers of upstream
// src/obligations/code.rs. Source::read there reads bodies, values and aliases from a language
// reader before normalising the tokens of a body. The Go port has a parser-backed reader for Go
// functions here; other languages fall back to upstream's whole-file shape (a file whose owner
// cannot be named is hashed as a whole). Semantic digests let a recorded decision notice that the
// code behind an obligation changed while its stable id stayed the same.

// Fingerprint is the 64-bit FNV-1a hash of data in 16 hexadecimal digits, as upstream's fnv16.
// The value is the same on every platform and Go release, unlike maphash or the unstable hash of
// a runtime structure.
func Fingerprint(data []byte) string {
	const offset64 = uint64(14695981039346656037)
	const prime64 = uint64(1099511628211)
	hash := offset64
	for _, b := range data {
		hash ^= uint64(b)
		hash *= prime64
	}
	return fmt.Sprintf("%016x", hash)
}

// namedID splits an obligation id into its declaring file and the part after '#'. Only export and
// error ids have this shape; surface ids (command, flag, route, env) do not.
func namedID(id string) (file, rest string, ok bool) {
	switch {
	case strings.HasPrefix(id, "export:"):
		rest = id[len("export:"):]
	case strings.HasPrefix(id, "error:"):
		rest = id[len("error:"):]
	default:
		return "", "", false
	}
	file, rest, ok = strings.Cut(rest, "#")
	if !ok {
		return "", "", false
	}
	return file, rest, true
}

// IDOwner is upstream code::owner: the owner written in an obligation id. An export id names its
// export, class, method or namespace; an error id names the function before the first ':'. An id
// without the export:/error: shape is returned unchanged.
func IDOwner(id string) string {
	_, rest, ok := namedID(id)
	if !ok {
		return id
	}
	if strings.HasPrefix(id, "error:") {
		if owner, _, found := strings.Cut(rest, ":"); found {
			return owner
		}
	}
	return rest
}

// codeBody is one declaration body after the language reader and the token normaliser ran. tokens
// already has the semantic shape of Source::tokens; Digest appends the newline upstream adds
// after each body.
type codeBody struct {
	name   string
	tokens []byte
}

// CodeSource is one source file prepared for semantic digests. Identifiers, aliases and bodies
// follow upstream obligations::code::Source. Construct it with ReadCodeSource.
type CodeSource struct {
	lang    Language
	file    string
	text    string
	bodies  []codeBody
	aliases []Alias
}

// ReadCodeSource prepares a file for CodeSource.Digest. Line endings are normalised as upstream
// Source::read does: CRLF becomes LF everywhere, and a lone CR also becomes LF for TS sources.
//
// The Go port's parser-backed body reader covers Go top-level exported functions. Other
// languages, and a build without cgo, keep no bodies: their ids fall back to the whole-file
// digest, which is conservative (any edit to the file changes it) rather than pretending a body
// was read.
func ReadCodeSource(lang Language, file, text string) CodeSource {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if lang == LangTS {
		text = strings.ReplaceAll(text, "\r", "\n")
	}
	return CodeSource{
		lang:   lang,
		file:   file,
		text:   text,
		bodies: readCodeBodies(lang, file, text),
	}
}

// Owner resolves the body an id names, as upstream Source::owner. For an export id whose first
// segment is a local alias, the alias is followed before the body is looked up. A found owner is
// a body name present in the file; ok is false when the id has no nameable body.
func (s CodeSource) Owner(id string) (string, bool) {
	_, rest, ok := namedID(id)
	if !ok {
		return "", false
	}
	if strings.HasPrefix(id, "export:") {
		head := rest
		if i := strings.IndexAny(rest, ".:"); i >= 0 {
			head = rest[:i]
		}
		for i := len(s.aliases) - 1; i >= 0; i-- {
			if s.aliases[i].Name == head {
				return s.within(s.aliases[i].Local + rest[len(head):])
			}
		}
	}
	return s.within(rest)
}

// within finds the longest body name that is a prefix of rest at a name boundary, matching
// upstream Source::within. When no body matches the whole rest, the segment before the first ':'
// is tried without its last dot-separated part: an error inside Class.method is owned by the
// containing method when only its class is a body.
func (s CodeSource) within(rest string) (string, bool) {
	exact := func(rest string) (string, bool) {
		best, found := "", false
		for _, body := range s.bodies {
			if !strings.HasPrefix(rest, body.name) {
				continue
			}
			tail := rest[len(body.name):]
			if tail != "" && !strings.HasPrefix(tail, ":") {
				continue
			}
			if !found || len(body.name) > len(best) {
				best, found = body.name, true
			}
		}
		return best, found
	}
	if owner, found := exact(rest); found {
		return owner, true
	}
	head, _, hasColon := strings.Cut(rest, ":")
	if !hasColon {
		return "", false
	}
	dot := strings.LastIndexByte(head, '.')
	if dot < 0 {
		return "", false
	}
	return exact(head[:dot])
}

// Digest is the semantic digest of the body an id names, as upstream Source::digest. A body is
// normalised by the language's token rules, so formatting and comments do not change it while
// code and literal text do. An id whose owner is not a body is tied to the whole file, as
// upstream does for an export it cannot locate; that digest changes on any file edit.
func (s CodeSource) Digest(id string) string {
	owner, ok := s.Owner(id)
	if !ok {
		return Fingerprint([]byte(s.text))
	}
	var out []byte
	for _, body := range s.bodies {
		if body.name != owner {
			continue
		}
		out = append(out, body.tokens...)
		out = append(out, '\n')
	}
	return Fingerprint(out)
}
