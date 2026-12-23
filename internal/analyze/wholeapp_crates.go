package analyze

// wholeAppTSCrate is one row of rust-anything's TypeScript crate table (src/crates.toml).
// A package missing from the table stays unknown: the table names a crate to reach for first,
// it never guesses.
type wholeAppTSCrate struct {
	names  []string
	crates string
	fit    string
	note   string
	row    int
}

// wholeAppTSCrates is the whole `[[ts]]` section of the upstream table, in its order.
var wholeAppTSCrates = []wholeAppTSCrate{
	{
		names:  []string{"yaml", "js-yaml"},
		crates: "saphyr, serde_yaml_ng",
		fit:    "partial",
		note:   "Parsing is covered. No crate rewrites YAML while keeping comments and layout.",
	},
	{
		names:  []string{"json5"},
		crates: "json5",
		fit:    "good",
	},
	{
		names:  []string{"jsonc-parser"},
		crates: "jsonc-parser",
		fit:    "good",
		note:   "dprint's crate, with a CST for edits.",
	},
	{
		names:  []string{"oxc-parser", "@babel/parser", "acorn", "espree"},
		crates: "oxc",
		fit:    "good",
		note:   "oxc-parser is already a binding of the Rust crate.",
	},
	{
		names:  []string{"typescript"},
		crates: "oxc",
		fit:    "partial",
		note:   "Parsing is covered. Type checking has no Rust equivalent.",
	},
	{
		names:  []string{"valibot", "zod", "yup", "superstruct"},
		crates: "serde, garde",
		fit:    "partial",
		note:   "Schemas become types plus validation; error messages will differ.",
	},
	{
		names:  []string{"ajv"},
		crates: "jsonschema",
		fit:    "good",
	},
	{
		names:  []string{"picomatch", "minimatch", "micromatch"},
		crates: "globset",
		fit:    "partial",
		note:   "Check brace and extglob edge cases.",
	},
	{
		names:  []string{"tinyglobby", "fast-glob", "globby", "glob"},
		crates: "ignore, globset",
		fit:    "good",
		note:   "globset has no extglobs: `+(a|b).js` finds `a.js` and `b.js` with fast-glob and nothing with globset. Its `*.js` also matches `.hidden.js`, and `sub/a.js` unless `GlobBuilder::literal_separator(true)` is set.",
	},
	{
		names:  []string{"ignore"},
		crates: "ignore",
		fit:    "good",
		note:   "npm `ignore` compares without letter case: the pattern `Foo.TXT` ignores `foo.txt`. The crate does that only with `GitignoreBuilder::case_insensitive(true)`. `Gitignore::matched` does not look at parent folders: `node_modules/` does not match `node_modules/a.js`. `{a,b}.js` matches `a.js` in the crate; in npm the braces are ordinary characters.",
	},
	{
		names:  []string{"chokidar"},
		crates: "notify",
		fit:    "good",
	},
	{
		names:  []string{"cac", "commander", "yargs", "minimist", "citty"},
		crates: "clap",
		fit:    "partial",
		note:   "clap is strict; minimist and yargs accept what clap rejects: record the argument shapes your CLI really gets.",
	},
	{
		names:  []string{"vscode-languageserver"},
		crates: "tower-lsp-server",
		fit:    "good",
	},
	{
		names:  []string{"vscode-languageserver-textdocument"},
		crates: "lsp-textdocument",
		fit:    "partial",
		note:   "LSP positions are UTF-16 by default.",
	},
	{
		names:  []string{"vscode-jsonrpc"},
		crates: "lsp-server, jsonrpsee",
		fit:    "partial",
	},
	{
		names:  []string{"jiti", "tsx", "esbuild-register", "unconfig", "c12"},
		crates: "-",
		fit:    "none",
		note:   "Loads TS/JS config or plugins at runtime. Keep loading in JS and pass data to Rust.",
	},
	{
		names:  []string{"@vue/compiler-sfc", "@vue/compiler-dom"},
		crates: "-",
		fit:    "none",
		note:   "No Rust Vue compiler. Keep SFC parsing in JS or split blocks before the bridge.",
	},
	{
		names:  []string{"svelte"},
		crates: "-",
		fit:    "none",
		note:   "The Svelte compiler is JS only. Keep it in JS.",
	},
	{
		names:  []string{"semver"},
		crates: "node-semver",
		fit:    "good",
		note:   "Use node-semver, not semver: npm range syntax differs from Cargo's.",
	},
	{
		names:  []string{"pathe", "upath"},
		crates: "std::path, camino",
		fit:    "good",
		note:   "Normalize to `/` separators.",
	},
	{
		names:  []string{"picocolors", "chalk", "kleur", "colorette"},
		crates: "owo-colors, anstream",
		fit:    "good",
	},
	{
		names:  []string{"ws"},
		crates: "tokio-tungstenite",
		fit:    "good",
	},
	{
		names:  []string{"express", "fastify", "h3", "hono", "koa"},
		crates: "axum",
		fit:    "partial",
		note:   "Middleware ports by hand.",
	},
	{
		names:  []string{"fast-xml-parser", "xml2js", "sax"},
		crates: "quick-xml",
		fit:    "partial",
		note:   "The first two return JS objects; quick-xml is a pull parser, so the result shape is yours to build.",
	},
	{
		names:  []string{"smol-toml", "toml", "@iarna/toml"},
		crates: "toml",
		fit:    "good",
	},
	{
		names:  []string{"dotenv"},
		crates: "dotenvy",
		fit:    "good",
	},
	{
		names:  []string{"uuid", "nanoid"},
		crates: "uuid, nanoid",
		fit:    "good",
	},
	{
		names:  []string{"dayjs", "date-fns", "luxon", "moment"},
		crates: "jiff",
		fit:    "partial",
		note:   "Format tokens, lenient non-ISO parsing, locales and (moment, dayjs) mutability differ from jiff: port the calls you use and test them.",
	},
	{
		names:  []string{"diff", "jsdiff"},
		crates: "similar",
		fit:    "good",
		note:   "Hunk headers differ for a hunk of one line: `diff` writes `@@ -1,1 +1,1 @@`, similar writes `@@ -1 +1 @@`.",
	},
	{
		names:  []string{"lru-cache", "quick-lru"},
		crates: "lru",
		fit:    "good",
	},
	{
		names:  []string{"p-limit", "p-queue"},
		crates: "tokio::sync::Semaphore",
		fit:    "good",
	},
	{
		names:  []string{"ofetch", "axios", "node-fetch", "undici", "ky"},
		crates: "reqwest",
		fit:    "good",
	},
	{
		names:  []string{"pino", "debug", "consola", "winston"},
		crates: "tracing",
		fit:    "partial",
		note:   "Output format and the DEBUG namespace variable differ from tracing's.",
	},
	{
		names:  []string{"lodash", "lodash-es", "es-toolkit", "radash"},
		crates: "std, itertools",
		fit:    "partial",
		note:   "Only the simple helpers have a std counterpart; merge, get, template, debounce and isEqual have none.",
	},
	{
		names:  []string{"fuse.js"},
		crates: "nucleo, fuzzy-matcher",
		fit:    "partial",
		note:   "Scores and ranking order differ.",
	},
	{
		names:  []string{"magic-string"},
		crates: "string_wizard",
		fit:    "partial",
		note:   "Check source map output.",
	},
	{
		names:  []string{"devframe", "vite", "nuxt", "@nuxt/kit", "vitepress"},
		crates: "-",
		fit:    "none",
		note:   "Dev server or UI framework: keep in JS.",
	},
	{
		names:  []string{"fluent-ffmpeg", "ffmpeg-static", "@ffmpeg/ffmpeg", "@ffmpeg/core"},
		crates: "ffmpeg-next",
		fit:    "partial",
		note:   "Binds the C libraries. For pure Rust, remade-ffmpeg covers a subset of codecs (and has an ffmpeg-compatible CLI): check its codec table.",
	},
	{
		names:  []string{"@discordjs/opus", "opusscript"},
		crates: "opus",
		fit:    "good",
		note:   "Binds libopus. For pure Rust, rusty-opus implements RFC 6716 (encoder and decoder).",
	},
	{
		names:  []string{"lamejs"},
		crates: "rusty_mp3",
		fit:    "partial",
		note:   "Pure-Rust MP3 encoder and decoder; young, so test it on your files. symphonia decodes MP3 if you only need to read.",
	},
	{
		names:  []string{"joi", "@hapi/joi"},
		crates: "garde, validator",
		fit:    "partial",
	},
	{
		names:  []string{"graphql", "@apollo/server", "graphql-yoga", "apollo-server"},
		crates: "async-graphql",
		fit:    "partial",
		note:   "the schema carries; the resolvers are rewritten",
	},
	{
		names:  []string{"mongoose"},
		crates: "mongodb",
		fit:    "partial",
		note:   "an ODM: schemas, middleware and populate do not carry",
	},
	{
		names:  []string{"ioredis", "redis"},
		crates: "redis",
		fit:    "good",
	},
	{
		names:  []string{"rxjs"},
		crates: "futures, tokio-stream",
		fit:    "partial",
		note:   "operators become stream combinators",
	},
	{
		names:  []string{"socket.io", "socket.io-client"},
		crates: "socketioxide",
		fit:    "partial",
	},
	{
		names:  []string{"puppeteer", "puppeteer-core", "playwright", "playwright-core"},
		crates: "chromiumoxide",
		fit:    "partial",
		note:   "drives Chrome over CDP; the page API differs",
	},
	{
		names:  []string{"sharp"},
		crates: "image",
		fit:    "good",
	},
	{
		names:  []string{"bcrypt", "bcryptjs"},
		crates: "argon2, bcrypt",
		fit:    "good",
	},
	{
		names:  []string{"jsonwebtoken", "jose"},
		crates: "jsonwebtoken",
		fit:    "good",
	},
	{
		names:  []string{"execa", "cross-spawn"},
		crates: "std::process, tokio::process",
		fit:    "good",
	},
	{
		names:  []string{"pg", "postgres"},
		crates: "tokio-postgres, sqlx",
		fit:    "good",
	},
	{
		names:  []string{"mysql2", "mysql"},
		crates: "mysql_async, sqlx",
		fit:    "partial",
	},
	{
		names:  []string{"better-sqlite3", "sqlite3"},
		crates: "rusqlite",
		fit:    "good",
	},
	{
		names:  []string{"csv-parse", "papaparse"},
		crates: "csv",
		fit:    "good",
	},
	{
		names:  []string{"cheerio", "node-html-parser"},
		crates: "scraper",
		fit:    "partial",
	},
	{
		names:  []string{"marked", "markdown-it", "remark"},
		crates: "pulldown-cmark, comrak",
		fit:    "partial",
		note:   "The HTML differs by flavour and plugins: compare on your own documents.",
	},
	{
		names:  []string{"helmet", "cors", "compression"},
		crates: "tower-http",
		fit:    "good",
		note:   "middleware moves into the axum layer stack",
	},
	{
		names:  []string{"multer"},
		crates: "multer",
		fit:    "partial",
		note:   "parses multipart bodies (axum's Multipart wraps it); storing the files is up to the handler",
	},
	{
		names:  []string{"inquirer", "prompts", "enquirer"},
		crates: "dialoguer",
		fit:    "good",
	},
	{
		names:  []string{"ora", "listr2", "cli-progress"},
		crates: "indicatif",
		fit:    "partial",
		note:   "indicatif draws progress; listr2 is a task runner and has no counterpart.",
	},
	{
		names:  []string{"@prisma/client", "knex", "drizzle-orm", "sequelize", "typeorm"},
		crates: "sqlx, diesel, sea-orm",
		fit:    "partial",
		note:   "an ORM's dynamic queries need redesign",
	},
}

// wholeAppTSCrateIndex maps every package spelling to the row that names it.
var wholeAppTSCrateIndex = func() map[string]wholeAppTSCrate {
	index := make(map[string]wholeAppTSCrate)
	for i := range wholeAppTSCrates {
		row := wholeAppTSCrates[i]
		row.row = i
		for _, name := range row.names {
			index[name] = row
		}
	}
	return index
}()

// wholeAppTSCrateFor looks up one npm package spelling. The bool is false when the table has no row.
func wholeAppTSCrateFor(name string) (wholeAppTSCrate, bool) {
	row, ok := wholeAppTSCrateIndex[name]
	return row, ok
}
