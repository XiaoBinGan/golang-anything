package obligations

// This file is the bounded port of upstream src/obligations/ts/packages.rs and of the
// unknown-package evidence sites built from it in src/obligations/mod.rs. A runtime package
// import that is neither a Node builtin, a project module, a package a detector reads, nor on
// the inert list may declare commands, flags, routes or read the environment. Such a package
// becomes one unresolved site in each of those four families, at its first import in the
// repository. This reader never turns an unknown package into an empty, proven-complete surface.

import (
	"path/filepath"
	"sort"
	"strconv"

	"github.com/XiaoBinGan/golang-anything/internal/ts"
)

// tsNodeBuiltins is upstream ts/packages.rs NODE_BUILTINS (node:x is stripped before lookup).
var tsNodeBuiltins = map[string]bool{
	"assert": true, "async_hooks": true, "buffer": true, "child_process": true, "cluster": true, "console": true, "constants": true, "crypto": true,
	"dgram": true, "diagnostics_channel": true, "dns": true, "domain": true, "events": true, "fs": true, "http": true, "http2": true,
	"https": true, "inspector": true, "module": true, "net": true, "os": true, "path": true, "perf_hooks": true, "process": true,
	"punycode": true, "querystring": true, "readline": true, "repl": true, "stream": true, "string_decoder": true, "sys": true, "timers": true,
	"tls": true, "trace_events": true, "tty": true, "url": true, "util": true, "v8": true, "vm": true, "wasi": true,
	"worker_threads": true, "zlib": true,
}

// tsKnownInert is upstream ts/packages.rs KNOWN_INERT: packages known to declare no command,
// flag or route and not read environment variables for the app.
var tsKnownInert = map[string]bool{
	"@chakra-ui/react": true, "@emotion/css": true, "@emotion/react": true, "@emotion/styled": true, "@headlessui/react": true, "@heroicons/react": true,
	"@hookform/resolvers": true, "@mui/icons-material": true, "@mui/material": true, "@react-three/fiber": true, "@reduxjs/toolkit": true, "@tanstack/react-query": true,
	"@tanstack/react-table": true, "antd": true, "chart.js": true, "class-variance-authority": true, "classnames": true, "clsx": true,
	"d3": true, "formik": true, "framer-motion": true, "i18next": true, "immer": true, "jotai": true,
	"lit": true, "lucide-react": true, "mobx": true, "mobx-react-lite": true, "preact": true, "react": true,
	"react-chartjs-2": true, "react-dom": true, "react-dropzone": true, "react-hook-form": true, "react-hot-toast": true, "react-i18next": true,
	"react-icons": true, "react-markdown": true, "react-redux": true, "react-select": true, "react-toastify": true, "recharts": true,
	"recoil": true, "redux": true, "solid-js": true, "sonner": true, "svelte": true, "swr": true,
	"tailwind-merge": true, "three": true, "vue": true, "zustand": true, "@paralleldrive/cuid2": true, "ajv": true,
	"ajv-formats": true, "big.js": true, "bignumber.js": true, "class-transformer": true, "class-validator": true, "clone-deep": true,
	"date-fns": true, "date-fns-tz": true, "dayjs": true, "decimal.js": true, "deepmerge": true, "dequal": true,
	"fast-deep-equal": true, "fp-ts": true, "fuse.js": true, "immutable": true, "io-ts": true, "joi": true,
	"libphonenumber-js": true, "lodash": true, "lodash-es": true, "luxon": true, "moment": true, "moment-timezone": true,
	"ms": true, "nanoid": true, "neverthrow": true, "numeral": true, "object-hash": true, "ramda": true,
	"rfdc": true, "rxjs": true, "superstruct": true, "ts-pattern": true, "type-fest": true, "ulid": true,
	"underscore": true, "uuid": true, "valibot": true, "validator": true, "yup": true, "zod": true,
	"@iarna/toml": true, "ansi-colors": true, "ansi-styles": true, "boxen": true, "bytes": true, "camelcase": true,
	"change-case": true, "chalk": true, "cheerio": true, "cli-progress": true, "cli-table3": true, "colorette": true,
	"csv-parse": true, "csv-stringify": true, "diff": true, "dompurify": true, "entities": true, "escape-string-regexp": true,
	"exceljs": true, "fast-xml-parser": true, "figures": true, "he": true, "highlight.js": true, "html-entities": true,
	"iconv-lite": true, "isomorphic-dompurify": true, "js-yaml": true, "jsdom": true, "json5": true, "kleur": true,
	"log-symbols": true, "markdown-it": true, "marked": true, "ora": true, "papaparse": true, "pdf-lib": true,
	"pdfkit": true, "picocolors": true, "pluralize": true, "pretty-bytes": true, "pretty-ms": true, "prismjs": true,
	"qrcode": true, "remark": true, "sanitize-html": true, "slugify": true, "smol-toml": true, "string-width": true,
	"strip-ansi": true, "unified": true, "wrap-ansi": true, "xlsx": true, "xml2js": true, "yaml": true,
	"adm-zip": true, "archiver": true, "async": true, "bluebird": true, "chokidar": true, "del": true,
	"eventemitter3": true, "fast-glob": true, "file-type": true, "fs-extra": true, "glob": true, "globby": true,
	"graceful-fs": true, "jszip": true, "lru-cache": true, "micromatch": true, "mime": true, "mime-types": true,
	"minimatch": true, "mitt": true, "mkdirp": true, "p-limit": true, "p-map": true, "p-queue": true,
	"p-retry": true, "picomatch": true, "quick-lru": true, "rimraf": true, "tar": true, "tmp": true,
	"axios": true, "cross-fetch": true, "form-data": true, "got": true, "isomorphic-fetch": true, "ky": true,
	"node-fetch": true, "qs": true, "query-string": true, "socket.io-client": true, "superagent": true, "supertest": true,
	"argon2": true, "bcrypt": true, "bcryptjs": true, "crypto-js": true, "ejs": true, "handlebars": true,
	"jose": true, "jsonwebtoken": true, "mustache": true, "nunjucks": true, "pino": true, "pug": true,
	"winston": true, "better-sqlite3": true, "ioredis": true, "mysql2": true, "redis": true, "sqlite3": true,
	"@babel/runtime": true, "@faker-js/faker": true, "@jest/globals": true, "@testing-library/jest-dom": true, "@testing-library/react": true, "@testing-library/user-event": true,
	"chai": true, "core-js": true, "jest": true, "mocha": true, "nock": true, "reflect-metadata": true,
	"regenerator-runtime": true, "sinon": true, "source-map-support": true, "tslib": true, "vitest": true,
}

// The route packages upstream FRAMEWORKS, OTHER_SERVERS and FILE_ROUTED cover. Manual
// hand-written routing in this port recognises this same set even where API routing is narrower.
var tsKnownReadPackages = map[string]bool{
	"commander": true, "@commander-js/extra-typings": true, "yargs": true,
	"express": true, "koa-router": true, "@koa/router": true, "fastify": true, "hono": true,
	"@tinyhttp/app": true, "restify": true, "polka": true, "itty-router": true, "@hapi/hapi": true,
	"@nestjs/common": true, "@nestjs/core": true, "h3": true, "nitropack": true,
	"@trpc/server": true, "@apollo/server": true, "graphql-yoga": true, "type-graphql": true,
	"socket.io": true, "ws": true, "elysia": true, "moleculer": true,
	"koa": true, "next": true, "nuxt": true, "@sveltejs/kit": true,
}

var tsKnownReadPrefixes = []string{"apollo-server", "@elysiajs/", "@adonisjs/", "@remix-run/"}

// tsUnsupportedServerPackages is upstream OTHER_SERVERS: route frameworks whose declarations
// have no detector. A runtime use, or a side-effect import, becomes a route site.
var tsUnsupportedServerPackages = map[string]bool{
	"@nestjs/common": true, "@nestjs/core": true, "h3": true, "nitropack": true,
	"@trpc/server": true, "@apollo/server": true, "graphql-yoga": true, "type-graphql": true,
	"socket.io": true, "ws": true, "elysia": true, "moleculer": true,
}

var tsUnsupportedServerPrefixes = []string{"apollo-server", "@elysiajs/", "@adonisjs/"}

func tsIsUnsupportedServerPackage(pkg string) bool {
	if tsUnsupportedServerPackages[pkg] {
		return true
	}
	for _, prefix := range tsUnsupportedServerPrefixes {
		if len(pkg) >= len(prefix) && pkg[:len(prefix)] == prefix {
			return true
		}
	}
	return false
}

func tsPackageIsRelative(pkg string) bool {
	return pkg == "" || pkg[0] == '.' || pkg[0] == '/' || pkg[0] == '#'
}

func tsKnownReadPackage(pkg string) bool {
	if tsIsUnsupportedParser(pkg) || tsIsEnvLibrary(pkg) || tsKnownReadPackages[pkg] {
		return true
	}
	for _, prefix := range tsKnownReadPrefixes {
		if len(pkg) >= len(prefix) && pkg[:len(prefix)] == prefix {
			return true
		}
	}
	return false
}

// tsPackageUseMayHideSurface reports whether one runtime package use must become an evidence
// site. node:/bun: specifiers are builtins, not dependencies.
func tsPackageUseMayHideSurface(use tsPackageUse) bool {
	if use.BuiltinPrefix || tsPackageIsRelative(use.PackageName) || tsNodeBuiltins[use.PackageName] {
		return false
	}
	return !tsKnownReadPackage(use.PackageName) && !tsKnownInert[use.PackageName]
}

type tsUnknownPackage struct {
	Name string
	Line uint32
}

// tsUnknownPackages is one file's unknown packages at their first line, in line order.
func tsUnknownPackages(scan tsScan) []tsUnknownPackage {
	first := map[string]uint32{}
	for _, use := range scan.PackageUses {
		if !tsPackageUseMayHideSurface(use) {
			continue
		}
		if line, ok := first[use.PackageName]; !ok || use.Line < line {
			first[use.PackageName] = use.Line
		}
	}
	out := make([]tsUnknownPackage, 0, len(first))
	for name, line := range first {
		out = append(out, tsUnknownPackage{Name: name, Line: line})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Line != out[j].Line {
			return out[i].Line < out[j].Line
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// tsUnknownPackageReason mirrors upstream mod.rs UNKNOWN_PACKAGE and its importer count.
func tsUnknownPackageReason(pkg string, files int) string {
	reason := "package " + pkg + " is not one rust-anything knows: it may declare commands, flags or routes, or read the environment"
	if files > 1 {
		reason += " (imported by " + strconv.Itoa(files) + " files)"
	}
	return reason
}

// tsPackageResolver supplies the Resolver ownership checks for one repository. Workspace
// package names come from the discovered package.json manifests; tsconfig aliases are read by
// Resolver itself. This bounded caller does not run the import closure, so a bundler alias
// not present in tsconfig and not a workspace package can still be reported as unknown.
func tsPackageResolver(root string) *Resolver {
	resolver := &Resolver{Root: root, Lang: LangTS}
	workspace, err := ts.Discover(root)
	if err != nil {
		return resolver
	}
	resolver.Workspace = map[string]bool{}
	for _, pkg := range workspace.Packages {
		if pkg.Name != "" {
			resolver.Workspace[pkg.Name] = true
		}
	}
	return resolver
}

type tsPackageFileUse struct {
	file  string
	line  uint32
	pkg   string
	specs []string
}

type tsForeignPackage struct {
	name string
	file string
	line uint32
}

// addTSUnknownPackages appends one site per unknown package and surface family. Packages that
// resolve inside the repository are skipped. Each package is reported once at its first
// (file, line), with the number of distinct files importing it in the reason.
func addTSUnknownPackages(inv *Inventory, scans []scannedTS, resolver *Resolver) {
	grouped := map[string]*tsPackageFileUse{}
	for _, scanned := range scans {
		for _, use := range scanned.scan.PackageUses {
			if !tsPackageUseMayHideSurface(use) {
				continue
			}
			key := filepath.ToSlash(scanned.path) + "\x00" + use.PackageName
			entry := grouped[key]
			if entry == nil {
				entry = &tsPackageFileUse{file: filepath.ToSlash(scanned.path), line: use.Line, pkg: use.PackageName}
				grouped[key] = entry
			}
			if use.Line < entry.line {
				entry.line = use.Line
			}
			foundSpec := false
			for _, spec := range entry.specs {
				if spec == use.Specifier {
					foundSpec = true
					break
				}
			}
			if !foundSpec {
				entry.specs = append(entry.specs, use.Specifier)
			}
		}
	}
	foreign := make([]tsForeignPackage, 0, len(grouped))
	for _, use := range grouped {
		if resolver != nil && resolver.Owns(use.file, use.pkg, use.specs) {
			continue
		}
		foreign = append(foreign, tsForeignPackage{name: use.pkg, file: use.file, line: use.line})
	}
	sort.Slice(foreign, func(i, j int) bool {
		if foreign[i].file != foreign[j].file {
			return foreign[i].file < foreign[j].file
		}
		if foreign[i].line != foreign[j].line {
			return foreign[i].line < foreign[j].line
		}
		return foreign[i].name < foreign[j].name
	})
	first := map[string]tsForeignPackage{}
	importers := map[string]map[string]bool{}
	for _, p := range foreign {
		if _, ok := first[p.name]; !ok {
			first[p.name] = p
		}
		if importers[p.name] == nil {
			importers[p.name] = map[string]bool{}
		}
		importers[p.name][p.file] = true
	}
	names := make([]string, 0, len(first))
	for name := range first {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		site := first[name]
		reason := tsUnknownPackageReason(name, len(importers[name]))
		for _, family := range []Family{FamilyCommand, FamilyFlag, FamilyRoute, FamilyEnv} {
			inv.Sites = append(inv.Sites, Site{Family: family, File: site.file, Line: site.line, Reason: reason})
		}
	}
}
