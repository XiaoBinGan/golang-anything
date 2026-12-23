package obligations

// This file ports upstream src/obligations/python/packages.rs and the unknown-package evidence
// sites the registry builds from it. A package imported by a literal name that is neither in
// Python's standard library, read or reported by a detector, nor known to declare nothing may
// hide commands, flags, routes or environment reads. It becomes one unresolved site in each of
// those four surface families at the first import in the repository.

import (
	"path/filepath"
	"sort"
	"strconv"
)

// Python 3.13 sys.stdlib_module_names, as upstream STDLIB records it.
var pythonStdlibModules = map[string]bool{
	"__future__": true, "_abc": true, "_aix_support": true, "_android_support": true, "_apple_support": true,
	"_ast": true, "_asyncio": true, "_bisect": true, "_blake2": true, "_bz2": true, "_codecs": true, "_codecs_cn": true,
	"_codecs_hk": true, "_codecs_iso2022": true, "_codecs_jp": true, "_codecs_kr": true, "_codecs_tw": true,
	"_collections": true, "_collections_abc": true, "_colorize": true, "_compat_pickle": true, "_compression": true,
	"_contextvars": true, "_csv": true, "_ctypes": true, "_curses": true, "_curses_panel": true, "_datetime": true,
	"_dbm": true, "_decimal": true, "_elementtree": true, "_frozen_importlib": true, "_frozen_importlib_external": true,
	"_functools": true, "_gdbm": true, "_hashlib": true, "_heapq": true, "_imp": true, "_interpchannels": true,
	"_interpqueues": true, "_interpreters": true, "_io": true, "_ios_support": true, "_json": true, "_locale": true,
	"_lsprof": true, "_lzma": true, "_markupbase": true, "_md5": true, "_multibytecodec": true,
	"_multiprocessing": true, "_opcode": true, "_opcode_metadata": true, "_operator": true, "_osx_support": true,
	"_overlapped": true, "_pickle": true, "_posixshmem": true, "_posixsubprocess": true, "_py_abc": true,
	"_pydatetime": true, "_pydecimal": true, "_pyio": true, "_pylong": true, "_pyrepl": true, "_queue": true,
	"_random": true, "_scproxy": true, "_sha1": true, "_sha2": true, "_sha3": true, "_signal": true,
	"_sitebuiltins": true, "_socket": true, "_sqlite3": true, "_sre": true, "_ssl": true, "_stat": true,
	"_statistics": true, "_string": true, "_strptime": true, "_struct": true, "_suggestions": true, "_symtable": true,
	"_sysconfig": true, "_thread": true, "_threading_local": true, "_tkinter": true, "_tokenize": true,
	"_tracemalloc": true, "_typing": true, "_uuid": true, "_warnings": true, "_weakref": true, "_weakrefset": true,
	"_winapi": true, "_wmi": true, "_zoneinfo": true, "abc": true, "antigravity": true, "argparse": true, "array": true,
	"ast": true, "asyncio": true, "atexit": true, "base64": true, "bdb": true, "binascii": true, "bisect": true,
	"builtins": true, "bz2": true, "cProfile": true, "calendar": true, "cmath": true, "cmd": true, "code": true,
	"codecs": true, "codeop": true, "collections": true, "colorsys": true, "compileall": true, "concurrent": true,
	"configparser": true, "contextlib": true, "contextvars": true, "copy": true, "copyreg": true, "csv": true,
	"ctypes": true, "curses": true, "dataclasses": true, "datetime": true, "dbm": true, "decimal": true,
	"difflib": true, "dis": true, "doctest": true, "email": true, "encodings": true, "ensurepip": true, "enum": true,
	"errno": true, "faulthandler": true, "fcntl": true, "filecmp": true, "fileinput": true, "fnmatch": true,
	"fractions": true, "ftplib": true, "functools": true, "gc": true, "genericpath": true, "getopt": true,
	"getpass": true, "gettext": true, "glob": true, "graphlib": true, "grp": true, "gzip": true, "hashlib": true,
	"heapq": true, "hmac": true, "html": true, "http": true, "idlelib": true, "imaplib": true, "importlib": true,
	"inspect": true, "io": true, "ipaddress": true, "itertools": true, "json": true, "keyword": true, "linecache": true,
	"locale": true, "logging": true, "lzma": true, "mailbox": true, "marshal": true, "math": true, "mimetypes": true,
	"mmap": true, "modulefinder": true, "msvcrt": true, "multiprocessing": true, "netrc": true, "nt": true,
	"ntpath": true, "nturl2path": true, "numbers": true, "opcode": true, "operator": true, "optparse": true, "os": true,
	"pathlib": true, "pdb": true, "pickle": true, "pickletools": true, "pkgutil": true, "platform": true,
	"plistlib": true, "poplib": true, "posix": true, "posixpath": true, "pprint": true, "profile": true, "pstats": true,
	"pty": true, "pwd": true, "py_compile": true, "pyclbr": true, "pydoc": true, "pydoc_data": true, "pyexpat": true,
	"queue": true, "quopri": true, "random": true, "re": true, "readline": true, "reprlib": true, "resource": true,
	"rlcompleter": true, "runpy": true, "sched": true, "secrets": true, "select": true, "selectors": true,
	"shelve": true, "shlex": true, "shutil": true, "signal": true, "site": true, "smtplib": true, "socket": true,
	"socketserver": true, "sqlite3": true, "sre_compile": true, "sre_constants": true, "sre_parse": true, "ssl": true,
	"stat": true, "statistics": true, "string": true, "stringprep": true, "struct": true, "subprocess": true,
	"symtable": true, "sys": true, "sysconfig": true, "syslog": true, "tabnanny": true, "tarfile": true,
	"tempfile": true, "termios": true, "textwrap": true, "this": true, "threading": true, "time": true, "timeit": true,
	"tkinter": true, "token": true, "tokenize": true, "tomllib": true, "trace": true, "traceback": true,
	"tracemalloc": true, "tty": true, "turtle": true, "turtledemo": true, "types": true, "typing": true,
	"unicodedata": true, "unittest": true, "urllib": true, "uuid": true, "venv": true, "warnings": true, "wave": true,
	"weakref": true, "webbrowser": true, "winreg": true, "winsound": true, "wsgiref": true, "xml": true, "xmlrpc": true,
	"zipapp": true, "zipfile": true, "zipimport": true, "zlib": true, "zoneinfo": true,
}

// Packages upstream's Python detector reads or reports with sites of their own.
var pythonHandledPackages = map[string]bool{
	"click": true, "rich_click": true, "asyncclick": true, "typer": true, "pydantic": true, "pydantic_settings": true,
	"rest_framework": true, "flask_restful": true, "flask_restx": true, "flask_restplus": true,
}

// Common packages known to declare no command, flag or route and not to read the environment
// for the application. Upstream deliberately leaves environment, server, parser, plugin and
// configuration loaders out of this list.
var pythonKnownInert = map[string]bool{
	"numpy": true, "scipy": true, "sympy": true, "networkx": true, "PIL": true, "cv2": true, "skimage": true,
	"imageio": true, "jaxlib": true, "numba": true, "Cython": true, "h5py": true, "tables": true, "joblib": true,
	"lightgbm": true, "xgboost": true, "catboost": true, "tokenizers": true, "requests": true, "urllib3": true,
	"httpx": true, "httplib2": true, "certifi": true, "idna": true, "charset_normalizer": true, "chardet": true,
	"requests_toolbelt": true, "websocket": true, "yaml": true, "toml": true, "tomli": true, "tomli_w": true,
	"tomlkit": true, "ujson": true, "orjson": true, "simplejson": true, "rapidjson": true, "msgpack": true,
	"cbor2": true, "bson": true, "xmltodict": true, "lxml": true, "bs4": true, "html5lib": true, "defusedxml": true,
	"markdown": true, "markdown2": true, "mistune": true, "pygments": true, "jinja2": true, "mako": true,
	"markupsafe": true, "chevron": true, "aiosqlite": true, "redis": true, "elasticsearch": true, "cassandra": true,
	"attr": true, "attrs": true, "cattrs": true, "marshmallow": true, "dataclasses_json": true, "msgspec": true,
	"voluptuous": true, "cerberus": true, "jsonschema": true, "pytz": true, "arrow": true, "humanize": true,
	"freezegun": true, "tqdm": true, "colorama": true, "termcolor": true, "tabulate": true, "prettytable": true,
	"rich": true, "blessed": true, "wcwidth": true, "emoji": true, "pyfiglet": true, "halo": true, "yaspin": true,
	"six": true, "typing_extensions": true, "mypy_extensions": true, "packaging": true, "importlib_resources": true,
	"more_itertools": true, "toolz": true, "cytoolz": true, "funcy": true, "boltons": true, "wrapt": true,
	"decorator": true, "cachetools": true, "diskcache": true, "frozendict": true, "sortedcontainers": true,
	"bidict": true, "multidict": true, "yarl": true, "deprecated": true, "deprecation": true, "cryptography": true,
	"nacl": true, "jwt": true, "jose": true, "passlib": true, "bcrypt": true, "Crypto": true, "Cryptodome": true,
	"OpenSSL": true, "rsa": true, "ecdsa": true, "itsdangerous": true, "argon2": true, "oauthlib": true,
	"requests_oauthlib": true, "mock": true, "hypothesis": true, "faker": true, "responses": true, "respx": true,
	"requests_mock": true, "httpretty": true, "regex": true, "unidecode": true, "slugify": true, "inflect": true,
	"inflection": true, "ftfy": true, "phonenumbers": true, "validators": true, "email_validator": true,
	"Levenshtein": true, "rapidfuzz": true, "fuzzywuzzy": true, "thefuzz": true, "psutil": true, "distro": true,
	"filelock": true, "portalocker": true, "watchdog": true, "pathspec": true, "send2trash": true, "magic": true,
	"pika": true, "kafka": true, "confluent_kafka": true, "openpyxl": true, "xlrd": true, "xlwt": true,
	"xlsxwriter": true, "docx": true, "pptx": true, "reportlab": true, "fitz": true, "pypdf": true, "PyPDF2": true,
	"pdfminer": true, "qrcode": true, "tenacity": true, "backoff": true, "retrying": true, "ratelimit": true,
	"zstandard": true, "lz4": true, "brotli": true, "snappy": true, "greenlet": true, "uvloop": true, "sniffio": true,
	"async_timeout": true, "aiofiles": true, "aiodns": true, "structlog": true, "pexpect": true, "ptyprocess": true,
	"pyperclip": true, "pygame": true, "serial": true, "usb": true, "shapely": true, "pyproj": true, "geopy": true,
	"ruamel": true, "pydash": true, "glom": true, "jmespath": true, "jsonpath_ng": true, "jsonpointer": true,
	"jsonpatch": true, "ulid": true, "shortuuid": true, "nanoid": true, "bleach": true, "html2text": true,
	"cssselect": true, "parsel": true, "selenium": true, "playwright": true, "pyparsing": true, "ply": true,
	"lark": true, "parsimonious": true, "sqlparse": true,
}

// The route modules upstream handles or classifies in its own lists.
var pythonRouteModules = []string{"flask", "fastapi", "starlette", "aiohttp", "django", "quart"}

// The reason for an unknown-package site, after "package <name> ".
const pythonUnknownPackageWhy = "is not one rust-anything knows: it may declare commands, flags or routes, or read the environment"

// pythonPackageUse is one literal import of a package in a Python file. Specifier keeps the
// module as written so the resolver can decide whether it names code of the repository.
type pythonPackageUse struct {
	PackageName string
	Specifier   string
	Line        uint32
}

// pythonPackageIsUnknown reports whether an imported head module must become a site. Modules the
// bounded surface reader already follows, reports or relies on are excluded through the same
// parser, environment-helper, server and route lists the surface scan uses.
func pythonPackageIsUnknown(head string) bool {
	if head == "" || pythonStdlibModules[head] || pythonHandledPackages[head] || pythonKnownInert[head] {
		return false
	}
	for _, list := range [][]string{
		pythonUnsupportedParsers, pythonUnsupportedRoutes, pythonUnsupportedEnv, pythonRouteModules,
	} {
		for _, known := range list {
			if head == known {
				return false
			}
		}
	}
	return true
}

// pythonPackageUseMayHideSurface is the per-import guard used by the scanner and by the
// repository assembly.
func pythonPackageUseMayHideSurface(use pythonPackageUse) bool {
	return pythonPackageIsUnknown(use.PackageName)
}

// pythonUnknownPackages is one file's unknown packages at their first line, ordered by package
// name, matching upstream's BTreeMap keyed by module.
func pythonUnknownPackages(scan pythonScan) []pythonPackageUse {
	first := map[string]uint32{}
	for _, use := range scan.PackageUses {
		if !pythonPackageUseMayHideSurface(use) {
			continue
		}
		if line, ok := first[use.PackageName]; !ok || use.Line < line {
			first[use.PackageName] = use.Line
		}
	}
	out := make([]pythonPackageUse, 0, len(first))
	for name, line := range first {
		out = append(out, pythonPackageUse{PackageName: name, Line: line})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PackageName < out[j].PackageName })
	return out
}

// pythonUnknownPackageReason mirrors upstream mod.rs unknown_package_reason and its importer
// count.
func pythonUnknownPackageReason(pkg string, files int) string {
	reason := "package " + pkg + " " + pythonUnknownPackageWhy
	if files > 1 {
		reason += " (imported by " + strconv.Itoa(files) + " files)"
	}
	return reason
}

// pythonPackageResolver supplies the Resolver ownership checks for one repository. Python
// absolute imports are looked up under the repository's package roots and beside each importer,
// so project modules and namespace packages are not reported as unknown packages. Like the TS
// reader, this bounded caller does not run the whole import closure.
func pythonPackageResolver(root string, scans []scannedPython) *Resolver {
	files := make([]string, 0, len(scans))
	for _, scanned := range scans {
		files = append(files, filepath.ToSlash(scanned.path))
	}
	return &Resolver{
		Root:  root,
		Lang:  LangPython,
		Bases: packageRoots(root, LangPython, files),
	}
}

type pythonPackageFileUse struct {
	file  string
	line  uint32
	pkg   string
	specs []string
}

type pythonForeignPackage struct {
	name string
	file string
	line uint32
}

// addPythonUnknownPackages appends one site per unknown package and surface family. Packages
// that resolve inside the repository are skipped. Each package is reported once at its first
// (file, line), with the number of distinct files importing it in the reason.
func addPythonUnknownPackages(inv *Inventory, scans []scannedPython, resolver *Resolver) {
	grouped := map[string]*pythonPackageFileUse{}
	for _, scanned := range scans {
		for _, use := range scanned.scan.PackageUses {
			if !pythonPackageUseMayHideSurface(use) {
				continue
			}
			key := filepath.ToSlash(scanned.path) + "\x00" + use.PackageName
			entry := grouped[key]
			if entry == nil {
				entry = &pythonPackageFileUse{file: filepath.ToSlash(scanned.path), line: use.Line, pkg: use.PackageName}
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
	foreign := make([]pythonForeignPackage, 0, len(grouped))
	for _, use := range grouped {
		if resolver != nil && resolver.Owns(use.file, use.pkg, use.specs) {
			continue
		}
		foreign = append(foreign, pythonForeignPackage{name: use.pkg, file: use.file, line: use.line})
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
	first := map[string]pythonForeignPackage{}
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
		reason := pythonUnknownPackageReason(name, len(importers[name]))
		for _, family := range []Family{FamilyCommand, FamilyFlag, FamilyRoute, FamilyEnv} {
			inv.Sites = append(inv.Sites, Site{Family: family, File: site.file, Line: site.line, Reason: reason})
		}
	}
}
