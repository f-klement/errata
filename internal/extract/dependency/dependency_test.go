package dependency

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/extract/json"
	"github.com/f-klement/errata/internal/extract/toml"
	"github.com/f-klement/errata/internal/extract/yaml"
)

// parsers are the facade's: the json, toml and yaml readers' own.
var parsers = Parsers{
	JSON: json.Parse,
	TOML: toml.Parse,
	// Noted reads Chart.yaml and Chart.lock, noting the plain scalars.
	Noted: yaml.ParseNoted,
	YAML: func(data []byte, expanded int) ([]*core.Node, int, error) {
		return yaml.ParseNoted(data, expanded, nil)
	},
}

// build is Build with the facade's parsers.
func build(s Spec) (check.Extractor, error) { return Build(s, parsers) }

// marked writes each value as text@file:line [origin], with a ! after the
// text of a value marked not literal.
func marked(vs []check.Value) string {
	var out []string
	for _, v := range vs {
		mark := ""
		if v.NotLiteral {
			mark = "!"
		}
		out = append(out, v.Text+mark+"@"+v.At.File+":"+strconv.Itoa(v.At.Line)+" ["+v.Origin+"]")
	}
	return strings.Join(out, "; ")
}

// values is what s extracts from a git repository of files, marked.
func values(t *testing.T, files map[string]string, s Spec) string {
	t.Helper()
	return marked(extracttest.MustRun(t, build, s, extracttest.Tracked(t, files)))
}

// refusal is the error s gives on a git repository of files.
func refusal(t *testing.T, files map[string]string, s Spec) string {
	t.Helper()
	got, err := extracttest.Run(t, build, s, extracttest.Tracked(t, files))
	if err == nil {
		t.Fatalf("no error, values %s", marked(got))
	}
	return err.Error()
}

// of is a spec of name over files.
func of(name string, files ...string) Spec { return Spec{Name: name, Files: files} }

// readCase is one file read for one package, and the values it gives.
type readCase struct {
	what, pkg, file, body, want string
}

// run reads each case alone through files:.
func run(t *testing.T, cases []readCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.what, func(t *testing.T) {
			if got := values(t, map[string]string{c.file: c.body}, of(c.pkg, c.file)); got != c.want {
				t.Errorf("got  %s\nwant %s", got, c.want)
			}
		})
	}
}

// go.mod gives a require's version and a replace's, and a replace by a
// directory or by a fork as not literal, and none for a replace of a
// version the file does not require; go.work gives its replaces. Planted
// breaks: replaces taking the old path's version, replaces counting a
// replace of a version nobody requires, replaces taking a fork's version
// as literal; a value after a lone CR numbered by modfile's line; a value
// in a directive a lone CR splits at the line the directive starts on.
func TestDependencyReadsGo(t *testing.T) {
	gomod := "module example.com/m\n\ngo 1.22\n\nrequire (\n\tgolang.org/x/mod v0.42.0\n\tgolang.org/x/net v0.62.0 // indirect\n)\n\nreplace golang.org/x/mod v0.42.0 => golang.org/x/mod v0.42.1\n"
	run(t, []readCase{
		{"require and replace", "golang.org/x/mod", "go.mod", gomod,
			"v0.42.0@go.mod:6 [go.mod require (resolved)]; v0.42.1@go.mod:10 [go.mod replace (resolved)]"},
		{"an indirect require", "golang.org/x/net", "tools/go.mod", gomod, "v0.62.0@tools/go.mod:7 [go.mod require (resolved)]"},
		{"another package", "golang.org/x/text", "go.mod", gomod, ""},
		{"the module's own path is no require", "example.com/m", "go.mod", gomod, ""},
		{"a replace by a directory", "example.com/lib", "go.mod", "module m\nrequire example.com/lib v1.0.0\nreplace example.com/lib => ../lib\n",
			"v1.0.0@go.mod:2 [go.mod require (resolved)]; ../lib!@go.mod:3 [go.mod replace (resolved)]"},
		{"a replace of a version the file does not require", "x", "go.mod", "module m\nrequire x v1.2.0\nreplace x v1.1.0 => x v1.0.0\n",
			"v1.2.0@go.mod:2 [go.mod require (resolved)]"},
		{"a replace by a fork", "x", "go.mod", "module m\nrequire x v1.2.0\nreplace x => github.com/fork/x v0.5.0\n",
			"v1.2.0@go.mod:2 [go.mod require (resolved)]; v0.5.0!@go.mod:3 [go.mod replace (resolved)]"},
		{"go.work", "example.com/lib", "go.work", "go 1.22\n\nuse ./a\n\nreplace example.com/lib v1.0.0 => example.com/lib v1.0.2\n",
			"v1.0.2@go.work:5 [go.work replace (resolved)]"},
		// modfile reads a lone CR as a blank, the line is errata's.
		{"a require after a lone CR", "x", "go.mod", "\rrequire x v1.0.0\n", "v1.0.0@go.mod:2 [go.mod require (resolved)]"},
		{"a require after a lone CR on line 2", "x", "go.mod", "module m\n\rrequire x v1.0.0\n", "v1.0.0@go.mod:3 [go.mod require (resolved)]"},
		{"a require a lone CR leaves in a comment", "x", "go.mod", "module m\n// c\rrequire x v1.0.0\n", ""},
		// A lone CR inside a directive is a blank to modfile and to the go
		// command, so the directive is whole; its value is at the line of
		// the token that holds it, past the lone CR, not where the
		// directive starts.
		{"a replace a lone CR splits", "x", "go.mod", "require x v1.2\nreplace x v1.2\r=> x v13",
			"v1.2!@go.mod:1 [go.mod require (resolved)]; v13!@go.mod:3 [go.mod replace (resolved)]"},
		{"a require a lone CR splits", "x", "go.mod", "module m\nrequire x\rv1.0.0\n", "v1.0.0@go.mod:3 [go.mod require (resolved)]"},
		{"a block's require a lone CR splits", "x", "go.mod", "require (\n\tx\rv1.0.0\n)\n", "v1.0.0@go.mod:3 [go.mod require (resolved)]"},
		{"a block's replace a lone CR splits", "x", "go.mod", "require x v1.0.0\nreplace (\n\tx v1.0.0\r=>\ry v2.0.0\n)\n",
			"v1.0.0@go.mod:1 [go.mod require (resolved)]; v2.0.0!@go.mod:5 [go.mod replace (resolved)]"},
		{"an escaped version a lone CR splits", "x", "go.mod", "module m\nrequire x\r\"v1.0.\\x30\"\n", "v1.0.0@go.mod:3 [go.mod require (resolved)]"},
		{"a replace by a directory a lone CR splits", "x", "go.mod", "replace x =>\r../x\n", "../x!@go.mod:2 [go.mod replace (resolved)]"},
		{"a go.work replace a lone CR splits", "x", "go.work", "go 1.22\nreplace x v1.0.0 =>\rx\rv1.0.1\n", "v1.0.1@go.work:4 [go.work replace (resolved)]"},
	})
}

// A version a go.mod or go.work writes in a form that is not canonical is
// the text as written and not literal: the go command resolves v1 in a
// go.mod as a query, to the latest v1 release, and modfile alone would give
// v1.0.0, which the line does not hold. A replace whose version or required
// version is such a query may apply, so it is not literal either. Planted
// breaks: readGoMod and replaces without the Canonical test; replaces
// skipping a replace of a version a query may resolve to.
func TestDependencyReadsGoVersionsAsWritten(t *testing.T) {
	run(t, []readCase{
		{"a canonical version", "x", "go.mod", "module m\nrequire x v1.2.3\n", "v1.2.3@go.mod:2 [go.mod require (resolved)]"},
		{"a major alone", "x", "go.mod", "require x v1", "v1!@go.mod:1 [go.mod require (resolved)]"},
		{"a major and minor", "x", "go.mod", "module m\nrequire x v1.2\n", "v1.2!@go.mod:2 [go.mod require (resolved)]"},
		{"a pseudo-version with build metadata", "x", "go.mod", "module m\nrequire x v0.0.0-20200101000000-abcdef123456+meta\n",
			"v0.0.0-20200101000000-abcdef123456+meta!@go.mod:2 [go.mod require (resolved)]"},
		{"a replace by a short version", "x", "go.mod", "module m\nrequire x v1.2.3\nreplace x => x v1.3\n",
			"v1.2.3@go.mod:2 [go.mod require (resolved)]; v1.3!@go.mod:3 [go.mod replace (resolved)]"},
		{"a replace of the query required", "x", "go.mod", "module m\nrequire x v1\nreplace x v1 => x v1.0.1\n",
			"v1!@go.mod:2 [go.mod require (resolved)]; v1.0.1@go.mod:3 [go.mod replace (resolved)]"},
		{"a replace of a version a query may resolve to", "x", "go.mod", "module m\nrequire x v1\nreplace x v1.5.0 => x v1.0.1\n",
			"v1!@go.mod:2 [go.mod require (resolved)]; v1.0.1!@go.mod:3 [go.mod replace (resolved)]"},
		{"a replace of a query", "x", "go.mod", "module m\nrequire x v1.0.0\nreplace x v1 => x v1.0.1\n",
			"v1.0.0@go.mod:2 [go.mod require (resolved)]; v1.0.1!@go.mod:3 [go.mod replace (resolved)]"},
		{"a replace of another canonical version", "x", "go.mod", "module m\nrequire x v1.0.0\nreplace x v1.5.0 => x v1.0.1\n",
			"v1.0.0@go.mod:2 [go.mod require (resolved)]"},
		{"a replace of a query the file does not require", "x", "go.mod", "module m\nreplace x v1 => x v1.0.1\n", ""},
		{"go.work", "x", "go.work", "go 1.22\nreplace x v1 => x v1.2\n", "v1.2!@go.work:2 [go.work replace (resolved)]"},
	})
}

// module: true gives the path a go.mod's module directive declares, and
// refuses a name beside it and any file that is no go.mod. Planted breaks:
// readGoMod reading requires under module: true; the path at the line its
// directive starts on.
func TestDependencyModulePath(t *testing.T) {
	repo := map[string]string{"go.mod": "// c\nmodule github.com/f-klement/errata\n\nrequire golang.org/x/mod v0.42.0\n", "tools/go.mod": "go 1.22\n"}
	if got := values(t, repo, Spec{Module: true, Files: []string{"go.mod", "tools/go.mod"}}); got != "github.com/f-klement/errata@go.mod:2 [go.mod module]" {
		t.Errorf("got %s", got)
	}
	// A lone CR inside the directive is a blank to modfile: the path is
	// at the line past it.
	if got := values(t, map[string]string{"go.mod": "module\rm\n"}, Spec{Module: true, Files: []string{"go.mod"}}); got != "m@go.mod:2 [go.mod module]" {
		t.Errorf("a module directive a lone CR splits: got %s", got)
	}
	for _, c := range []struct {
		spec Spec
		want string
	}{
		{Spec{Module: true, Name: "x", Files: []string{"go.mod"}}, "dependency: module: true returns each go.mod's module path, so it takes no name"},
		{Spec{Module: true, Only: Range, Files: []string{"go.mod"}}, "dependency: only keeps ranges or resolved versions, and a module path is neither"},
		{Spec{Module: true, Files: []string{"go.work"}}, `dependency: module: true reads the module path of a go.mod, and "go.work" is no go.mod`},
	} {
		_, err := build(c.spec)
		extracttest.WantError(t, err, c.want)
	}
	got := refusal(t, map[string]string{"a/go.mod": "module a\n", "a/package.json": "{}"}, Spec{Module: true, Files: []string{"a/*"}})
	if !strings.HasPrefix(got, `dependency: module: true reads the module path of a go.mod, and "a/package.json" is no go.mod`) {
		t.Errorf("a glob's file that is no go.mod: %s", got)
	}
}

// package.json gives the range of each section; one npm resolves from
// elsewhere is not literal. package-lock.json gives the version of each
// copy installed, and the package's own; pnpm and Yarn give theirs. An
// alias answers to the package it installs. Planted breaks: npmrange.NotLiteral
// marking v1.2 and x.1 not literal, the lock reading node_modules/@a/x as x,
// pnpm's file: key read as literal, an alias read by its key, a Yarn link
// read as a version.
func TestDependencyReadsNpm(t *testing.T) {
	pkg := `{
  "name": "web",
  "version": "1.0.0",
  "dependencies": {"lodash": "^4.17.21", "left": "latest"},
  "devDependencies": {"lodash": "v4.17.21"},
  "peerDependencies": {"lodash": "x.4"},
  "optionalDependencies": {"lodash": "workspace:*"}
}`
	lock := `{
  "name": "web",
  "version": "1.0.0",
  "lockfileVersion": 3,
  "packages": {
    "": {"name": "web", "version": "1.0.0", "dependencies": {"lodash": "^4.17.21"}},
    "node_modules/lodash": {"version": "4.17.21"},
    "node_modules/a/node_modules/lodash": {"version": "3.10.1"},
    "node_modules/@scope/lodash": {"version": "9.9.9"},
    "packages/lodash": {"name": "lodash", "version": "0.1.0"},
    "node_modules/b": {"link": true, "resolved": "packages/b"}
  }
}`
	lockV1 := `{"name": "web", "lockfileVersion": 1, "dependencies": {
  "lodash": {"version": "4.17.21"},
  "a": {"version": "1.0.0", "dependencies": {"lodash": {"version": "git+https://example.com/l.git#abc"}}}
}}`
	run(t, []readCase{
		{"package.json", "lodash", "package.json", pkg,
			"^4.17.21@package.json:4 [package.json dependencies (range)]; v4.17.21@package.json:5 [package.json devDependencies (range)]; x.4@package.json:6 [package.json peerDependencies (range)]; workspace:*!@package.json:7 [package.json optionalDependencies (range)]"},
		{"a dist-tag", "left", "package.json", pkg, "latest!@package.json:4 [package.json dependencies (range)]"},
		{"the package's own version is package_version's", "web", "package.json", pkg, ""},
		{"an empty range", "a", "package.json", `{"dependencies": {"a": ""}}`, `""!@package.json:1 [package.json dependencies (range)]`},
		{"package-lock.json", "lodash", "package-lock.json", lock,
			"4.17.21@package-lock.json:7 [package-lock.json packages (resolved)]; 3.10.1@package-lock.json:8 [package-lock.json packages (resolved)]; 0.1.0@package-lock.json:10 [package-lock.json packages (resolved)]"},
		{"a scoped package", "@scope/lodash", "package-lock.json", lock, "9.9.9@package-lock.json:9 [package-lock.json packages (resolved)]"},
		{"the package's own entry", "web", "package-lock.json", lock,
			"1.0.0@package-lock.json:3 [package-lock.json version (resolved)]; 1.0.0@package-lock.json:6 [package-lock.json packages (resolved)]"},
		{"lockfile version 1", "lodash", "npm-shrinkwrap.json", lockV1,
			"4.17.21@npm-shrinkwrap.json:2 [npm-shrinkwrap.json dependencies (resolved)]; git+https://example.com/l.git#abc!@npm-shrinkwrap.json:3 [npm-shrinkwrap.json dependencies (resolved)]"},
		{"pnpm 9", "@types/node", "pnpm-lock.yaml", "lockfileVersion: '9.0'\nimporters:\n  .:\n    dependencies:\n      '@types/node':\n        specifier: ^20\n        version: 20.11.5\npackages:\n  '@types/node@20.11.5':\n    resolution: {integrity: x}\n  'other@1.0.0': {}\n",
			"20.11.5@pnpm-lock.yaml:9 [pnpm-lock.yaml packages (resolved)]"},
		{"pnpm 6", "react-dom", "pnpm-lock.yaml", "lockfileVersion: '6.0'\npackages:\n  /react-dom@18.2.0(react@18.2.0):\n    dev: false\n",
			"18.2.0@pnpm-lock.yaml:3 [pnpm-lock.yaml packages (resolved)]"},
		{"pnpm 5", "@a/b", "pnpm-lock.yaml", "lockfileVersion: 5.4\npackages:\n  /@a/b/1.2.3_react@18.2.0:\n    dev: true\n",
			"1.2.3@pnpm-lock.yaml:3 [pnpm-lock.yaml packages (resolved)]"},
		{"pnpm, a package from a path", "foo", "pnpm-lock.yaml", "lockfileVersion: '9.0'\npackages:\n  foo@file:../foo:\n    resolution: {directory: ../foo}\n",
			"file:../foo!@pnpm-lock.yaml:3 [pnpm-lock.yaml packages (resolved)]"},
		{"an alias in package.json", "zod", "package.json", `{"dependencies": {"zod-old": "npm:zod@^3.20.0", "zod": "npm:other@1"}}`,
			"^3.20.0@package.json:1 [package.json dependencies (range)]"},
		{"an alias in package-lock.json", "zod", "package-lock.json", "{\"packages\": {\n\"node_modules/zod-old\": {\"name\": \"zod\", \"version\": \"3.20.2\"}}}",
			"3.20.2@package-lock.json:2 [package-lock.json packages (resolved)]"},
		{"an alias in a version 1 lockfile", "zod", "package-lock.json", "{\"dependencies\": {\n\"zod-old\": {\"version\": \"npm:zod@3.20.2\"}}}",
			"3.20.2@package-lock.json:2 [package-lock.json dependencies (resolved)]"},
		{"package-lock v1, an entry with no version", "x", "package-lock.json", `{"dependencies": {"x": {"resolved": "file:x"}}}`, ""},
		{"package-lock v1, the key is an alias of another package", "x", "package-lock.json", `{"dependencies": {"x": {"version": "npm:y@1.0.0"}}}`, ""},
		{"an alias in yarn.lock", "zod", "yarn.lock", "\"zod-old@npm:zod@^3.20.0\":\n  version \"3.20.2\"\n",
			"3.20.2@yarn.lock:2 [yarn.lock (resolved)]"},
		{"yarn berry, a link", "foo", "yarn.lock", "__metadata:\n  version: 8\n\n\"foo@link:../foo::locator=app%40workspace%3A.\":\n  version: 0.0.0-use.local\n", ""},
		{"yarn 1", "@babel/core", "yarn.lock", "# yarn lockfile v1\n\n\n\"@babel/core@^7.0.0\", \"@babel/core@^7.12.3\":\n  version \"7.23.0\"\n  resolved \"https://x\"\n  dependencies:\n    version \"9\"\n\nother@^1:\n  version \"1.0.0\"\n",
			"7.23.0@yarn.lock:5 [yarn.lock (resolved)]"},
		{"yarn 1 unquoted", "lodash", "yarn.lock", "lodash@^4.17.0, lodash@^4.17.21:\r\n  version \"4.17.21\"\r\n", "4.17.21@yarn.lock:2 [yarn.lock (resolved)]"},
		{"yarn berry", "lodash", "yarn.lock", "__metadata:\n  version: 8\n\n\"lodash@npm:^4.17.0, lodash@npm:^4.17.21\":\n  version: 4.17.21\n  resolution: \"lodash@npm:4.17.21\"\n\n\"lodash@workspace:packages/lodash\":\n  version: 0.0.0-use.local\n",
			"4.17.21@yarn.lock:5 [yarn.lock (resolved)]"},
		// Planted break: readYarnBerry leaving the node's mark out.
		{"yarn berry, a version under a tag errata does not know", "lodash", "yarn.lock", "__metadata:\n  version: 8\n\n\"lodash@npm:^4.17.0\":\n  version: !Ref Version\n",
			"Version!@yarn.lock:5 [yarn.lock (resolved)]"},
		// A version below a mapping under a tag errata does not know.
		{"yarn berry, an entry under a tag errata does not know", "lodash", "yarn.lock", "__metadata:\n  version: 8\n\n\"lodash@npm:^4.17.0\": !If\n  version: 4.17.21\n",
			"4.17.21!@yarn.lock:5 [yarn.lock (resolved)]"},
	})
}

// pyproject.toml gives the specifiers of each PEP 508 list and Poetry's
// tables, names compared as PEP 503 folds them; a requirements file gives
// its lines' specifiers, a pin of one version as resolved; poetry.lock and
// uv.lock their versions. Planted breaks: python comparing names as
// written, readRequirements reading a --hash option into the range, option
// seeing a space alone before an option, a pin read as a range, a .in
// file's pin read as resolved, readerFor
// passing over a requirements directory.
func TestDependencyReadsPython(t *testing.T) {
	pyproject := `[build-system]
requires = ["setuptools>=68", "wheel"]

[project]
dependencies = [
  "Requests[socks] >=2.31,<3 ; python_version >= '3.8'",
  "requests_oauthlib (>=1.3)",
  "flask @ https://example.com/flask.zip",
]

[project.optional-dependencies]
dev = ["requests==2.31.0"]

[dependency-groups]
test = ["requests>=2", {include-group = "dev"}]

[tool.poetry.dependencies]
python = "^3.11"
requests = "^2.31"

[tool.poetry.group.dev.dependencies]
Requests = { version = "^2.30", extras = ["socks"] }
other = { git = "https://example.com/o.git" }
`
	run(t, []readCase{
		{"pyproject.toml", "requests", "pyproject.toml", pyproject,
			">=2.31,<3@pyproject.toml:6 [pyproject.toml project.dependencies (range)]; ==2.31.0@pyproject.toml:12 [pyproject.toml project.optional-dependencies (range)]; >=2@pyproject.toml:15 [pyproject.toml dependency-groups (range)]; ^2.31@pyproject.toml:19 [pyproject.toml tool.poetry.dependencies (range)]; ^2.30@pyproject.toml:22 [pyproject.toml tool.poetry.group (range)]"},
		{"parentheses and a normalized name", "Requests-OAuthlib", "pyproject.toml", pyproject, ">=1.3@pyproject.toml:7 [pyproject.toml project.dependencies (range)]"},
		{"a URL", "flask", "pyproject.toml", pyproject, "https://example.com/flask.zip!@pyproject.toml:8 [pyproject.toml project.dependencies (range)]"},
		{"build-system", "setuptools", "pyproject.toml", pyproject, ">=68@pyproject.toml:2 [pyproject.toml build-system.requires (range)]"},
		{"no specifier and no version", "other", "pyproject.toml", pyproject, ""},
		{"requirements", "requests", "requirements-dev.txt", "# pinned\n-r base.txt\nrequests==2.31.0 \\\n    --hash=sha256:abc\nflask>=3 # web\n-e git+https://x#egg=requests\n",
			"2.31.0@requirements-dev.txt:3 [requirements (resolved)]"},
		{"a tab before the options", "requests", "requirements.txt", "requests==2.31.0\t--hash=sha256:abc\nflask>=3 \\\n\t--hash=sha256:def\n",
			"2.31.0@requirements.txt:1 [requirements (resolved)]"},
		{"a tab before a continued option", "flask", "requirements.txt", "requests==2.31.0\t--hash=sha256:abc\nflask>=3 \\\n\t--hash=sha256:def\n",
			">=3@requirements.txt:2 [requirements (range)]"},
		{"a requirements directory", "django", "requirements/base.txt", "Django>=5.0,<5.1\n", ">=5.0,<5.1@requirements/base.txt:1 [requirements (range)]"},
		{"pip-tools' input", "django", "requirements.in", "django~=5.0\n", "~=5.0@requirements.in:1 [requirements (range)]"},
		{"a pin in pip-tools' input is a request", "django", "requirements/base.in", "django==5.0.1\n", "==5.0.1@requirements/base.in:1 [requirements (range)]"},
		{"a wildcard pin is a range", "django", "requirements.txt", "django==5.0.*\n", "==5.0.*@requirements.txt:1 [requirements (range)]"},
		{"a variable pip expands", "django", "requirements.txt", "django==${DJANGO_VERSION}\n", "==${DJANGO_VERSION}!@requirements.txt:1 [requirements (range)]"},
		{"uv's dev-dependencies", "pytest", "pyproject.toml", "[tool.uv]\ndev-dependencies = [\"pytest>=8\"]\n", ">=8@pyproject.toml:2 [pyproject.toml tool.uv.dev-dependencies (range)]"},
		{"PDM's dev-dependencies", "pytest", "pyproject.toml", "[tool.pdm.dev-dependencies]\ntest = [\"pytest>=8\"]\n", ">=8@pyproject.toml:2 [pyproject.toml tool.pdm.dev-dependencies (range)]"},
		{"constraints", "flask", "constraints.txt", "Flask >= 3.0 ; python_version > '3'\n", ">= 3.0@constraints.txt:1 [requirements (range)]"},
		// A requirement a backslash joins over lines is at the line its
		// value starts on.
		{"a specifier on the line after the name", "x", "constraints.txt", "a==1\nx \\\n  >=1 ; os_name == 'nt'\n", ">=1@constraints.txt:3 [requirements (range)]"},
		{"a name after a joined blank line", "x", "constraints.txt", "\\\nx!\n", "!@constraints.txt:2 [requirements (range)]"},
		{"a pin's version on the line after the ==", "x", "requirements.txt", "x== \\\r\n1.0 \\\r\n --hash=sha256:0\r\n", "1.0@requirements.txt:2 [requirements (resolved)]"},
		{"a URL on the line after the @", "x", "requirements.txt", "x @\\\n https://h/x.zip\n", "https://h/x.zip!@requirements.txt:2 [requirements (range)]"},
		{"a URL on the line after the @, a marker after it", "x", "requirements.txt", "x @\\\n https://h/x.zip \\\n; os_name == 'nt'\n", "https://h/x.zip!@requirements.txt:2 [requirements (range)]"},
		{"parentheses over lines", "x", "requirements.txt", "x (\\\n>=1)\n", ">=1@requirements.txt:2 [requirements (range)]"},
		{"a specifier pip joins with nothing between", "x", "requirements.txt", "x>=1\\\n.0,\\\n<2\n", ">=1.0,<2@requirements.txt:1 [requirements (range)]"},
		{"a marker on a later line", "x", "requirements.txt", "x[a]~=3.1 \\\nX >= 2 ; python_version > '3'", "~=3.1 X >= 2@requirements.txt:1 [requirements (range)]"},
		{"a pin and a marker on later lines", "x", "requirements.txt", "x ==\\\n 1.0 \\\n; os_name == 'nt'\n", "1.0@requirements.txt:2 [requirements (resolved)]"},
		{"parentheses with a blank inside", "x", "requirements.txt", "x ( >=1 ) ; os_name == 'nt'\n", ">=1@requirements.txt:1 [requirements (range)]"},
		// Each expected reading below is pip's own, from req_file's
		// join_lines and ignore_comments run on the input.
		{"a backslash on the last line", "x", "requirements.txt", "x>=1 \\", ">=1@requirements.txt:1 [requirements (range)]"},
		{"a backslash on the last line before its end", "x", "requirements.txt", "a==1\nx>=1 \\\n", ">=1@requirements.txt:2 [requirements (range)]"},
		{"a comment the backslash joins the next line to", "y", "requirements.txt", "x # c \\\ny>=1\n", ""},
		{"a requirement with no specifier", "x", "requirements.txt", "x\nx ; os_name == 'nt'\n", ""},
		{"poetry, a list of constraints", "x", "pyproject.toml", "[tool.poetry.dependencies]\nx = [\n  { version = \"^1\", python = \"<3.8\" },\n  { version = \"^2\", python = \">=3.8\" },\n]\n", "^1@pyproject.toml:3 [pyproject.toml tool.poetry.dependencies (range)]; ^2@pyproject.toml:4 [pyproject.toml tool.poetry.dependencies (range)]"},
		{"a comment line ends a join", "x", "requirements.txt", "x>=1 \\\n# c \\\nx<2\n", ">=1@requirements.txt:1 [requirements (range)]; <2@requirements.txt:3 [requirements (range)]"},
		{"a comment line right after a join", "x", "requirements.txt", "x>=1\\\n# c\n", ">=1@requirements.txt:1 [requirements (range)]"},
		{"every backslash at the end is stripped", "x", "requirements.txt", "x>=1\\\\\n.0\n", ">=1.0@requirements.txt:1 [requirements (range)]"},
		{"poetry.lock", "requests", "poetry.lock", "[[package]]\nname = \"requests\"\nversion = \"2.31.0\"\n\n[[package]]\nname = \"idna\"\nversion = \"3.6\"\n",
			"2.31.0@poetry.lock:3 [poetry.lock (resolved)]"},
		{"uv.lock", "my_app", "uv.lock", "version = 1\n\n[[package]]\nname = \"my-app\"\nversion = \"0.1.0\"\nsource = { editable = \".\" }\n",
			"0.1.0@uv.lock:5 [uv.lock (resolved)]"},
	})
}

// Cargo.toml gives each table's range, a renamed dependency by its
// package, and an inherited one as not literal unless its workspace is the
// same file; Cargo.lock gives every package's version. Planted break:
// cargo.dep adding an inherited version beside the workspace's own.
func TestDependencyReadsCargo(t *testing.T) {
	member := `[package]
name = "cli"

[dependencies]
serde = { version = "1.0.190", features = ["derive"] }
json = { package = "serde_json", version = "1" }
local = { path = "../local" }

[dev-dependencies]
serde = { workspace = true }

[target.'cfg(unix)'.build-dependencies]
serde = "1.0"
`
	root := "[workspace.dependencies]\nserde = \"1.0.200\"\n\n[dependencies]\nserde.workspace = true\n"
	run(t, []readCase{
		{"Cargo.toml", "serde", "crates/cli/Cargo.toml", member,
			"^1.0.190@crates/cli/Cargo.toml:5 [Cargo.toml dependencies (range)]; serde = { workspace = true }!@crates/cli/Cargo.toml:10 [Cargo.toml dev-dependencies (range)]; ^1.0@crates/cli/Cargo.toml:13 [Cargo.toml target build-dependencies (range)]"},
		{"inherits by a dotted key, after a tab", "serde", "Cargo.toml", "[dependencies]\nserde.workspace\t= true # shared\n",
			"serde.workspace\t= true # shared!@Cargo.toml:2 [Cargo.toml dependencies (range)]"},
		{"inherits in a table of its own", "serde", "Cargo.toml", "[dependencies.serde]\n  workspace = true\n  features = [\"derive\"]\n",
			"workspace = true!@Cargo.toml:2 [Cargo.toml dependencies (range)]"},
		{"a renamed dependency", "serde_json", "Cargo.toml", member, "^1@Cargo.toml:6 [Cargo.toml dependencies (range)]"},
		{"a path dependency", "local", "Cargo.toml", member, ""},
		{"values in the order of their lines", "serde", "Cargo.toml", "[dependencies]\nserde = \"1\"\n[workspace.dependencies]\nserde = \"2\"\n",
			"^1@Cargo.toml:2 [Cargo.toml dependencies (range)]; ^2@Cargo.toml:4 [Cargo.toml workspace.dependencies (range)]"},
		{"the workspace's own", "serde", "Cargo.toml", root, "^1.0.200@Cargo.toml:2 [Cargo.toml workspace.dependencies (range)]"},
		{"Cargo.lock", "serde", "Cargo.lock", "\xef\xbb\xbfversion = 3\n\n[[package]]\nname = \"serde\"\nversion = \"1.0.200\"\nsource = \"registry+https://github.com/rust-lang/crates.io-index\"\n",
			"1.0.200@Cargo.lock:5 [Cargo.lock (resolved)]"},
	})
}

// A Gemfile gives each requirement string of the gem's statement, and a
// computed one as not literal; Gemfile.lock gives the version of each
// spec without its platform. Planted breaks: gemStarts taking gem at the
// end of another word, readGemfileLock passing over PATH, other taking a
// constant's line from the start of between, readGemfile losing between at
// the end of the file.
func TestDependencyReadsRuby(t *testing.T) {
	gemfile := `source "https://rubygems.org"
ruby "3.3.0"

gem "rails", "~> 7.1", ">= 7.1.2"
gem 'pg', require: false
gem "puma", # the server
  "~> 6.4"
group :test do
  gem("rspec", RSPEC_VERSION)
end
gem "sidekiq", "#{SIDEKIQ}", "require" => false
x = "gem"; gem "redis", '5.0' # gem "redis", "4"
puts "gem", "rails", "1"
xgem "rails", "9"
`
	lock := `GEM
  remote: https://rubygems.org/
  specs:
    nokogiri (1.16.2-x86_64-linux)
      racc (~> 1.4)
    racc (1.7.3)
    rails (7.1.3)

PLATFORMS
  x86_64-linux

PATH
  remote: .
  specs:
    larder (0.1.0)

DEPENDENCIES
  rails (~> 7.1)
`
	run(t, []readCase{
		{"two requirements", "rails", "Gemfile", gemfile, "~> 7.1@Gemfile:4 [Gemfile (range)]; >= 7.1.2@Gemfile:4 [Gemfile (range)]"},
		{"options only", "pg", "Gemfile", gemfile, ""},
		{"a comment between", "puma", "Gemfile", gemfile, "~> 6.4@Gemfile:7 [Gemfile (range)]"},
		{"a constant", "rspec", "Gemfile", gemfile, "RSPEC_VERSION!@Gemfile:9 [Gemfile (range)]"},
		{"interpolation and a hash key", "sidekiq", "Gemfile", gemfile, "#{SIDEKIQ}!@Gemfile:11 [Gemfile (range)]"},
		{"after a ;", "redis", "Gemfile", gemfile, "==5.0@Gemfile:12 [Gemfile (range)]"},
		{"a constant after a comment", "rails", "Gemfile", "gem \"rails\", # pinned\n  RAILS_VERSION\n", "RAILS_VERSION!@Gemfile:2 [Gemfile (range)]"},
		{"a constant after a comment at the end", "x", "Gemfile", "gem \"x\", # c\n# d\nV", "V!@Gemfile:3 [Gemfile (range)]"},
		{"a lone CR ends the line before a requirement", "rails", "Gemfile", "gem \"rails\",\r  \"~> 7.1\"", "~> 7.1@Gemfile:2 [Gemfile (range)]"},
		{"an exact version", "rails", "Gemfile", "gem \"rails\", \"= 7.1\", \"7.1\"\n", "==7.1@Gemfile:1 [Gemfile (range)]; ==7.1@Gemfile:1 [Gemfile (range)]"},
		{"a scoped constant", "x", "Gemfile", "gem \"x\", Foo::BAR\n", "Foo::BAR!@Gemfile:1 [Gemfile (range)]"},
		{"a colon at the end", "x", "Gemfile", "gem \"x\", Foo:", ""},
		{"a second statement of the package", "x", "Gemfile", "gem \"x\", platforms: :jruby\ngem \"x\", \"~> 1.15\"\n", "~> 1.15@Gemfile:2 [Gemfile (range)]"},
		{"Gemfile.lock", "nokogiri", "Gemfile.lock", lock, "1.16.2@Gemfile.lock:4 [Gemfile.lock specs (resolved)]"},
		{"Gemfile.lock, a spec without a version", "x", "Gemfile.lock", "GEM\n  specs:\n    x\n    x (1.0)\n", "1.0@Gemfile.lock:4 [Gemfile.lock specs (resolved)]"},
		{"a dependency's range is not read", "racc", "Gemfile.lock", lock, "1.7.3@Gemfile.lock:6 [Gemfile.lock specs (resolved)]"},
		{"PATH", "larder", "Gemfile.lock", lock, "0.1.0@Gemfile.lock:15 [Gemfile.lock specs (resolved)]"},
		{"DEPENDENCIES is not read", "rails", "Gemfile.lock", lock, "7.1.3@Gemfile.lock:7 [Gemfile.lock specs (resolved)]"},
	})
	got := refusal(t, map[string]string{"Gemfile": "gem \"a\", \"1\n"}, of("a", "Gemfile"))
	if !strings.HasPrefix(got, "Gemfile: line 1: a string opens here and runs to the end of the file") {
		t.Errorf("a string that runs off: %s", got)
	}
}

// composer.json gives require's and require-dev's ranges, names in any
// case; composer.lock the versions installed.
func TestDependencyReadsComposer(t *testing.T) {
	run(t, []readCase{
		{"composer.json", "monolog/monolog", "composer.json", "{\n  \"require\": {\"php\": \">=8.1\", \"Monolog/Monolog\": \"^3.5\"},\n  \"require-dev\": {\"monolog/monolog\": \"self.version\"}\n}\n",
			"^3.5@composer.json:2 [composer.json require (range)]; self.version!@composer.json:3 [composer.json require-dev (range)]"},
		{"Composer's ranges", "a/b", "composer.json", "{\"require\": {\"a/b\": \"~1.2 | 7.1 || ^3.0@dev | =2.0\"}, \"require-dev\": {\"a/b\": \">= 1.0, <2.0\"}}",
			"~>1.2 || ==7.1 || ^3.0 || ==2.0@composer.json:1 [composer.json require (range)]; >=1.0 <2.0@composer.json:1 [composer.json require-dev (range)]"},
		{"a branch", "a/b", "composer.json", "{\"require\": {\"a/b\": \"dev-main\"}, \"require-dev\": {\"a/b\": \"2.x-dev\"}}",
			"dev-main!@composer.json:1 [composer.json require (range)]; 2.x-dev!@composer.json:1 [composer.json require-dev (range)]"},
		{"a branch installed", "a/b", "composer.lock", "{\"packages\": [{\"name\": \"a/b\", \"version\": \"dev-main\"}]}",
			"dev-main!@composer.lock:1 [composer.lock packages (resolved)]"},
		{"composer.lock", "monolog/monolog", "composer.lock", "{\n  \"packages\": [\n    {\"name\": \"monolog/monolog\", \"version\": \"3.5.0\"}\n  ],\n  \"packages-dev\": [\n    {\"name\": \"monolog/monolog\",\n     \"version\": \"v3.5.0\"}\n  ]\n}\n",
			"3.5.0@composer.lock:3 [composer.lock packages (resolved)]; v3.5.0@composer.lock:7 [composer.lock packages-dev (resolved)]"},
		{"composer.lock, another package and one without a version", "x", "composer.lock", `{"packages": [{"name": "y", "version": "1.0.0"}, {"name": "x"}, {"name": "x", "version": "2.0.0"}]}`, "2.0.0@composer.lock:1 [composer.lock packages (resolved)]"},
	})
}

// pom.xml gives the version of each dependency and managed dependency
// named groupId:artifactId, expanded from the file's own properties and
// fields, a range in brackets as a range; one that reads a parent's
// property, a CI friendly version, or a profile's, and every version under
// a profile, is not literal and as written, and so is a version a profile
// may replace by declaring the same dependency in the same list, matched
// by its key once expanded, an empty classifier dropped in dependencies,
// and any of that list when either key does not expand. In dependencies
// two declarations of one artifact, such as <classifier/> beside none,
// are neither literal, since Maven keeps both and builds with the higher
// version; another type is another artifact, and under
// dependencyManagement the keys stay apart. Maven 3.9.11 agrees on the
// cases it was run on: with the profile active it builds with 9.9, and
// with 4.13.2 whichever groupId is ${jg}, with the higher version of f1,
// f8 and the classifier ${e} that expands to nothing, ${dollar}{b} gives
// ${b}, and it refuses <é:v>. Planted breaks: a
// profile's version read as literal, an undefined property expanded to
// nothing, a profile's dependency left out of the project's, the keys
// compared as written, a key that does not expand passed over, on either
// side, an empty classifier kept in dependencies or dropped under
// dependencyManagement, the classifier compared as written, the grouping
// of the file's dependencies left out, expanded text read again, a POM
// property of basedir taken, the escape \${ expanded, the depth bound
// lifted, and the prefix refusal kept to ASCII.
func TestDependencyReadsPom(t *testing.T) {
	pom := func(body string) string {
		return "<project>\n<groupId>org.example</groupId><version>2.0</version>\n" + body + "</project>\n"
	}
	dep := func(g, a, v string) string {
		return "<dependency><groupId>" + g + "</groupId><artifactId>" + a + "</artifactId><version>" + v + "</version></dependency>\n"
	}
	// profiled is a POM with the project's dependency on junit, groupId
	// projectG, with projectExtra, and an active profile's on
	// profileG:profileA, with profileExtra.
	profiled := func(projectG, projectExtra, profileG, profileA, profileExtra string) string {
		return pom("<properties><jg>junit</jg></properties>\n<dependencies>\n<dependency><groupId>" + projectG + "</groupId><artifactId>junit</artifactId><version>4.12</version>" + projectExtra + "</dependency>\n</dependencies>\n<profiles><profile><id>p</id><activation><activeByDefault>true</activeByDefault></activation><dependencies>\n<dependency><groupId>" + profileG + "</groupId><artifactId>" + profileA + "</artifactId><version>4.13.2</version>" + profileExtra + "</dependency>\n</dependencies></profile></profiles>\n")
	}
	junit := func(v, rest string) string {
		return "<dependency><groupId>junit</groupId><artifactId>junit</artifactId><version>" + v + "</version>" + rest + "</dependency>\n"
	}
	g := "com.google.guava:guava"
	run(t, []readCase{
		{"a version", g, "pom.xml", pom("<dependencies>\n" + dep("com.google.guava", "guava", "33.0-jre") + "</dependencies>\n"),
			"33.0-jre@pom.xml:4 [pom.xml dependencies (resolved)]"},
		{"a property and a range", g, "pom.xml", pom("<properties><g>com.google.guava</g><v>33.0</v><hi>34</hi></properties>\n<dependencyManagement><dependencies>\n" + dep("${g}", "guava", "[${v},${hi})") + "</dependencies></dependencyManagement>\n"),
			"[33.0,34)@pom.xml:5 [pom.xml dependencyManagement (range)]"},
		{"the project's own", "org.example:lib", "pom.xml", pom("<dependencies>\n" + dep("${project.groupId}", "lib", "${project.version}") + "</dependencies>\n"),
			"2.0@pom.xml:4 [pom.xml dependencies (resolved)]"},
		{"a parent's property", g, "pom.xml", pom("<dependencies>\n" + dep("com.google.guava", "guava", "${guava.version}") + "</dependencies>\n"),
			"${guava.version}!@pom.xml:4 [pom.xml dependencies (resolved)]"},
		{"CI friendly", "org.example:lib", "pom.xml", pom("<properties><revision>1</revision></properties>\n<dependencies>\n" + dep("org.example", "lib", "${revision}") + "</dependencies>\n"),
			"${revision}!@pom.xml:5 [pom.xml dependencies (resolved)]"},
		{"a profile", g, "pom.xml", pom("<properties><v>1</v></properties>\n<dependencies>\n" + dep("com.google.guava", "guava", "${v}") + "</dependencies>\n<profiles><profile><id>p</id><properties><v>2</v></properties>\n<dependencies>\n" + dep("com.google.guava", "guava", "3") + "</dependencies></profile></profiles>\n"),
			"${v}!@pom.xml:5 [pom.xml dependencies (resolved)]; 3!@pom.xml:9 [pom.xml profile p dependencies (resolved)]"},
		{"a profile declares it too", g, "pom.xml", pom("<dependencies>\n" + dep("com.google.guava", "guava", "1.0") + "</dependencies>\n<profiles><profile><id>p</id><dependencies>\n" + dep("com.google.guava", "guava", "9.9") + "</dependencies></profile></profiles>\n"),
			"1.0!@pom.xml:4 [pom.xml dependencies (resolved)]; 9.9!@pom.xml:7 [pom.xml profile p dependencies (resolved)]"},
		{"a profile manages it, in another list", g, "pom.xml", pom("<dependencies>\n" + dep("com.google.guava", "guava", "1.0") + "</dependencies>\n<profiles><profile><id>p</id><dependencyManagement><dependencies>\n" + dep("com.google.guava", "guava", "9.9") + "</dependencies></dependencyManagement></profile></profiles>\n"),
			"1.0@pom.xml:4 [pom.xml dependencies (resolved)]; 9.9!@pom.xml:7 [pom.xml profile p dependencyManagement (resolved)]"},
		{"written once, not read again", g, "pom.xml", pom("<properties><dollar>$</dollar><b>33.0</b></properties>\n<dependencies>\n" + dep("com.google.guava", "guava", "${dollar}{b}") + "</dependencies>\n"),
			"${b}@pom.xml:5 [pom.xml dependencies (resolved)]"},
		{"basedir", g, "pom.xml", pom("<properties><basedir>7</basedir></properties>\n<dependencies>\n" + dep("com.google.guava", "guava", "${basedir}") + "</dependencies>\n"),
			"${basedir}!@pom.xml:5 [pom.xml dependencies (resolved)]"},
		{"escaped", g, "pom.xml", pom("<properties><v>1</v></properties>\n<dependencies>\n" + dep("com.google.guava", "guava", `\${v}`) + "</dependencies>\n"),
			`\${v}!@pom.xml:5 [pom.xml dependencies (resolved)]`},
		{"itself", g, "pom.xml", pom("<properties><v>${v}</v></properties>\n<dependencies>\n" + dep("com.google.guava", "guava", "${v}") + "</dependencies>\n"),
			"${v}!@pom.xml:5 [pom.xml dependencies (resolved)]"},
		{"101 deep", g, "pom.xml", pom("<properties>" + chain(101) + "</properties>\n<dependencies>\n" + dep("com.google.guava", "guava", "${p0}") + "</dependencies>\n"),
			"${p0}!@pom.xml:5 [pom.xml dependencies (resolved)]"},
		{"100 deep", g, "pom.xml", pom("<properties>" + chain(100) + "</properties>\n<dependencies>\n" + dep("com.google.guava", "guava", "${p0}") + "</dependencies>\n"),
			"1.0@pom.xml:5 [pom.xml dependencies (resolved)]"},
		{"a profile's key, once expanded", "junit:junit", "pom.xml", profiled("junit", "", "${jg}", "junit", ""),
			"4.12!@pom.xml:5 [pom.xml dependencies (resolved)]; 4.13.2!@pom.xml:8 [pom.xml profile p dependencies (resolved)]"},
		{"the project's key, once expanded", "junit:junit", "pom.xml", profiled("${jg}", "", "junit", "junit", ""),
			"4.12!@pom.xml:5 [pom.xml dependencies (resolved)]; 4.13.2!@pom.xml:8 [pom.xml profile p dependencies (resolved)]"},
		{"a profile's key not known", "junit:junit", "pom.xml", profiled("junit", "", "junit", "junit", "<type>${env.T}</type>"),
			"4.12!@pom.xml:5 [pom.xml dependencies (resolved)]; 4.13.2!@pom.xml:8 [pom.xml profile p dependencies (resolved)]"},
		{"the project's key not known", "junit:junit", "pom.xml", profiled("junit", "<type>${env.T}</type>", "junit", "other", ""),
			"4.12!@pom.xml:5 [pom.xml dependencies (resolved)]"},
		{"an empty classifier, the project's", "junit:junit", "pom.xml", profiled("junit", "<classifier/>", "junit", "junit", ""),
			"4.12!@pom.xml:5 [pom.xml dependencies (resolved)]; 4.13.2!@pom.xml:8 [pom.xml profile p dependencies (resolved)]"},
		{"an empty classifier, the profile's", "junit:junit", "pom.xml", profiled("junit", "", "junit", "junit", "<classifier/>"),
			"4.12!@pom.xml:5 [pom.xml dependencies (resolved)]; 4.13.2!@pom.xml:8 [pom.xml profile p dependencies (resolved)]"},
		{"an empty classifier, managed", "junit:junit", "pom.xml", pom("<dependencyManagement><dependencies>\n" + dep("junit", "junit", "4.12") + "</dependencies></dependencyManagement>\n<profiles><profile><id>p</id><dependencyManagement><dependencies>\n<dependency><groupId>junit</groupId><artifactId>junit</artifactId><version>4.13.2</version><classifier/></dependency>\n</dependencies></dependencyManagement></profile></profiles>\n"),
			"4.12@pom.xml:4 [pom.xml dependencyManagement (resolved)]; 4.13.2!@pom.xml:7 [pom.xml profile p dependencyManagement (resolved)]"},
		{"a classifier that expands to nothing", "junit:junit", "pom.xml", pom("<properties><e></e></properties>\n<dependencies>\n" + junit("4.12", "<classifier>${e}</classifier>") + "</dependencies>\n<profiles><profile><id>p</id><dependencies>\n" + junit("4.13.2", "") + "</dependencies></profile></profiles>\n"),
			"4.12!@pom.xml:5 [pom.xml dependencies (resolved)]; 4.13.2!@pom.xml:8 [pom.xml profile p dependencies (resolved)]"},
		{"f1: plain, then <classifier/>", "junit:junit", "pom.xml", pom("<dependencies>\n" + junit("4.13.2", "") + junit("4.12", "<classifier/>") + "</dependencies>\n"),
			"4.13.2!@pom.xml:4 [pom.xml dependencies (resolved)]; 4.12!@pom.xml:5 [pom.xml dependencies (resolved)]"},
		{"f8: <classifier/>, then plain", "junit:junit", "pom.xml", pom("<dependencies>\n" + junit("4.12", "<classifier/>") + junit("4.13.2", "") + "</dependencies>\n"),
			"4.12!@pom.xml:4 [pom.xml dependencies (resolved)]; 4.13.2!@pom.xml:5 [pom.xml dependencies (resolved)]"},
		{"a classifier that expands to nothing, beside none", "junit:junit", "pom.xml", pom("<properties><e></e></properties>\n<dependencies>\n" + junit("4.13.2", "") + junit("4.12", "<classifier>${e}</classifier>") + "</dependencies>\n"),
			"4.13.2!@pom.xml:5 [pom.xml dependencies (resolved)]; 4.12!@pom.xml:6 [pom.xml dependencies (resolved)]"},
		{"a classifier not known", "junit:junit", "pom.xml", pom("<dependencies>\n" + junit("4.13.2", "") + junit("4.12", "<classifier>${env.C}</classifier>") + "</dependencies>\n"),
			"4.13.2!@pom.xml:4 [pom.xml dependencies (resolved)]; 4.12!@pom.xml:5 [pom.xml dependencies (resolved)]"},
		{"two keys not known", "junit:junit", "pom.xml", pom("<dependencies>\n" + junit("4.13.2", "<type>${env.T}</type>") + junit("4.12", "<classifier>${env.C}</classifier>") + "</dependencies>\n"),
			"4.13.2!@pom.xml:4 [pom.xml dependencies (resolved)]; 4.12!@pom.xml:5 [pom.xml dependencies (resolved)]"},
		{"another type", "junit:junit", "pom.xml", pom("<dependencies>\n" + junit("4.13.2", "") + junit("4.12", "<type>test-jar</type>") + "</dependencies>\n"),
			"4.13.2@pom.xml:4 [pom.xml dependencies (resolved)]; 4.12@pom.xml:5 [pom.xml dependencies (resolved)]"},
		{"<classifier/> beside none, managed", "junit:junit", "pom.xml", pom("<dependencyManagement><dependencies>\n" + junit("4.13.2", "") + junit("4.12", "<classifier/>") + "</dependencies></dependencyManagement>\n"),
			"4.13.2@pom.xml:4 [pom.xml dependencyManagement (resolved)]; 4.12@pom.xml:5 [pom.xml dependencyManagement (resolved)]"},
		{"no version", g, "pom.xml", pom("<dependencies>\n<dependency><groupId>com.google.guava</groupId><artifactId>guava</artifactId></dependency>\n" + dep("com.google.guava", "failureaccess", "1") + "</dependencies>\n"), ""},
	})
	for name, c := range map[string]struct{ body, want string }{
		"unknown groupId":        {pom("<dependencies>\n" + dep("${env.G}", "guava", "1") + "</dependencies>\n"), "pom.xml: line 4: the groupId of the dependency, \"${env.G}\", is not known before Maven runs"},
		"prefixed":               {pom("<m:version xmlns:m='urn:x'/>"), "pom.xml: line 3: an element with a namespace prefix"},
		"prefixed, not in ASCII": {"<project xmlns:é='urn:x'>\n<properties><é:v>6.6.6</é:v></properties>\n</project>\n", "pom.xml: line 2: an element with a namespace prefix"},
		"not a POM":              {"<pom/>", "pom.xml: line 1: the root element is <pom>"},
		"no XML":                 {"<project>", "pom.xml: the file ends before <project>"},
	} {
		if got := refusal(t, map[string]string{"pom.xml": c.body}, of(g, "pom.xml")); !strings.HasPrefix(got, c.want) {
			t.Errorf("%s: %s", name, got)
		}
	}
}

// A pom.xml's dependency stands beside its parents' in the effective POM,
// and Maven merges one of a parent's into it only when their keys agree as
// written; then the child's version is used. When a parent declares the
// artifact under another key, such as with <classifier/>, Maven 3.9.11
// keeps both and builds with the higher version (probes f4 to f7 and r2
// to r9 of the review and fix round 4), so the child's is not literal.
// The reader finds the parent as Maven does: at relativePath, ../pom.xml
// when it is left out, the pom.xml of a directory, \ read as /, with the
// coordinates the parent element names and packaging pom, up the chain.
// It reads the parents only for a literal version, and refuses where
// Maven reads the parent from a repository, a cycle, a chain deeper than
// maxParents and a parent past max_bytes. Planted breaks: the parents not
// read; a parent's declaration of the same key as written counted; a
// parent's profiles left out; a parent's ${...} field taken as known;
// each refusal dropped; the directory's pom.xml, \ and the default
// relativePath each left out; a parent's groupId and version not taken
// from its own parent element; the cache of parents dropped; the bytes
// not counted; the depth bound one deeper; and the parents read for a
// version that is not literal anyway, or for a managed one.
func TestDependencyReadsPomParents(t *testing.T) {
	junit := func(v, rest string) string {
		return "<dependency><groupId>junit</groupId><artifactId>junit</artifactId><version>" + v + "</version>" + rest + "</dependency>\n"
	}
	deps := func(d string) string { return "<dependencies>\n" + d + "</dependencies>\n" }
	// pom is a POM of g:artifact:1, packaging pom, with parentEl and rest.
	pom := func(artifact, parentEl, rest string) string {
		return "<project>\n" + parentEl + "<groupId>g</groupId><artifactId>" + artifact + "</artifactId><version>1</version><packaging>pom</packaging>\n" + rest + "</project>\n"
	}
	parentEl := func(artifact, version, rest string) string {
		return "<parent><groupId>g</groupId><artifactId>" + artifact + "</artifactId><version>" + version + "</version>" + rest + "</parent>\n"
	}
	child := func(parent, d string) string {
		return "<project>\n" + parent + "<artifactId>c</artifactId>\n" + deps(d) + "</project>\n"
	}
	plain := child(parentEl("parent", "1", ""), junit("4.12", ""))
	classified := pom("parent", "", deps(junit("4.13.2", "<classifier/>")))
	const at = " [pom.xml dependencies (resolved)]"
	for _, c := range []struct {
		what  string
		files map[string]string
		want  string
	}{
		{"f4: the child's <classifier/>", map[string]string{"pom.xml": pom("parent", "", deps(junit("4.13.2", ""))), "c/pom.xml": child(parentEl("parent", "1", ""), junit("4.12", "<classifier/>"))}, "4.12!@c/pom.xml:5" + at},
		{"f6: the parent's <classifier/>", map[string]string{"pom.xml": classified, "c/pom.xml": plain}, "4.12!@c/pom.xml:5" + at},
		{"one key as written", map[string]string{"pom.xml": pom("parent", "", deps(junit("4.13.2", ""))), "c/pom.xml": plain}, "4.12@c/pom.xml:5" + at},
		{"another type", map[string]string{"pom.xml": pom("parent", "", deps(junit("4.13.2", "<type>test-jar</type>"))), "c/pom.xml": plain}, "4.12@c/pom.xml:5" + at},
		{"a parent's profile", map[string]string{"pom.xml": pom("parent", "", "<profiles><profile><id>p</id>"+deps(junit("4.13.2", "<classifier/>"))+"</profile></profiles>\n"), "c/pom.xml": plain}, "4.12!@c/pom.xml:5" + at},
		{"a parent's groupId an expression", map[string]string{"pom.xml": pom("parent", "", deps("<dependency><groupId>${jg}</groupId><artifactId>junit</artifactId><version>4.13.2</version></dependency>\n")), "c/pom.xml": plain}, "4.12!@c/pom.xml:5" + at},
		{"a parent's artifactId an expression", map[string]string{"pom.xml": pom("parent", "", deps("<dependency><groupId>x</groupId><artifactId>${a}</artifactId><version>1</version></dependency>\n")), "c/pom.xml": plain}, "4.12!@c/pom.xml:5" + at},
		{"a parent's classifier an expression", map[string]string{"pom.xml": pom("parent", "", deps(junit("4.13.2", "<classifier>${c}</classifier>"))), "c/pom.xml": plain}, "4.12!@c/pom.xml:5" + at},
		{"a parent's type an expression", map[string]string{"pom.xml": pom("parent", "", deps(junit("4.13.2", "<type>${t}</type>"))), "c/pom.xml": plain}, "4.12!@c/pom.xml:5" + at},
		{"the child's classifier an expression", map[string]string{"pom.xml": pom("parent", "", deps(junit("4.13.2", ""))), "c/pom.xml": child(parentEl("parent", "1", ""), junit("4.12", "<classifier>${c}</classifier>"))}, "4.12!@c/pom.xml:5" + at},
		{"a parent's other artifact, its groupId an expression", map[string]string{"pom.xml": pom("parent", "", deps("<dependency><groupId>${g}</groupId><artifactId>other</artifactId><version>1</version></dependency>\n")), "c/pom.xml": plain}, "4.12@c/pom.xml:5" + at},
		{"a directory", map[string]string{"par/pom.xml": classified, "c/pom.xml": child(parentEl("parent", "1", "<relativePath>../par</relativePath>"), junit("4.12", ""))}, "4.12!@c/pom.xml:5" + at},
		{"backslashes", map[string]string{"par/pom.xml": classified, "c/pom.xml": child(parentEl("parent", "1", `<relativePath>..\par\pom.xml</relativePath>`), junit("4.12", ""))}, "4.12!@c/pom.xml:5" + at},
		{"a grandparent, the parent's coordinates its parent element's", map[string]string{
			"pom.xml":       pom("gp", "", deps(junit("4.13.2", "<classifier/>"))),
			"mid/pom.xml":   "<project>\n" + parentEl("gp", "1", "") + "<artifactId>parent</artifactId><packaging>pom</packaging>\n" + deps(junit("4.10", "")) + "</project>\n",
			"mid/c/pom.xml": plain,
		}, "4.12!@mid/c/pom.xml:5" + at},
		{"a managed version, the parent not read", map[string]string{"c/pom.xml": "<project>\n" + parentEl("parent", "1", "") + "<artifactId>c</artifactId>\n<dependencyManagement>" + deps(junit("4.12", "")) + "</dependencyManagement>\n</project>\n"}, "4.12@c/pom.xml:5 [pom.xml dependencyManagement (resolved)]"},
		{"a version errata does not vouch for", map[string]string{"c/pom.xml": child(parentEl("parent", "1", ""), junit("${v}", ""))}, "${v}!@c/pom.xml:5" + at},
	} {
		t.Run(c.what, func(t *testing.T) {
			file := "c/pom.xml"
			if _, ok := c.files[file]; !ok {
				file = "mid/c/pom.xml"
			}
			if got := values(t, c.files, of("junit:junit", file)); got != c.want {
				t.Errorf("got  %s\nwant %s", got, c.want)
			}
		})
	}
	nested := func(n int) map[string]string {
		files := map[string]string{"c/pom.xml": child(parentEl("p1", "1", "<relativePath>../p1</relativePath>"), junit("4.12", ""))}
		for i := 1; i <= n; i++ {
			up := ""
			if i < n {
				up = parentEl(fmt.Sprintf("p%d", i+1), "1", fmt.Sprintf("<relativePath>../p%d</relativePath>", i+1))
			}
			files[fmt.Sprintf("p%d/pom.xml", i)] = pom(fmt.Sprintf("p%d", i), up, "")
		}
		return files
	}
	if got := values(t, nested(maxParents), of("junit:junit", "c/pom.xml")); got != "4.12@c/pom.xml:5"+at {
		t.Errorf("maxParents deep: %s", got)
	}
	const why = "c/pom.xml: line 5: Maven may build this dependency with a version a parent declares, and "
	for _, c := range []struct {
		what  string
		files map[string]string
		want  string
	}{
		{"an empty relativePath", map[string]string{"pom.xml": classified, "c/pom.xml": child(parentEl("parent", "1", "<relativePath/>"), junit("4.12", ""))}, why + "the parent g:parent:1 of c/pom.xml has an empty relativePath"},
		{"a version range", map[string]string{"pom.xml": classified, "c/pom.xml": child(parentEl("parent", "[1,2)", ""), junit("4.12", ""))}, why + "the parent g:parent:[1,2) of c/pom.xml names a version range"},
		{"another parent", map[string]string{"pom.xml": pom("other", "", ""), "c/pom.xml": plain}, why + "the parent element of c/pom.xml names g:parent:1, and pom.xml is g:other:1"},
		{"another version", map[string]string{"pom.xml": strings.Replace(classified, "<version>1</version>", "<version>2</version>", 1), "c/pom.xml": plain}, why + "the parent element of c/pom.xml names g:parent:1, and pom.xml is g:parent:2"},
		{"packaging jar", map[string]string{"pom.xml": strings.Replace(classified, "<packaging>pom</packaging>", "", 1), "c/pom.xml": plain}, why + "the parent pom.xml of c/pom.xml has packaging jar"},
		{"not in the repository", map[string]string{"c/pom.xml": plain}, why + "the parent g:parent:1 of c/pom.xml, at ../pom.xml: is not in the repository"},
		{"outside the repository", map[string]string{"c/pom.xml": child(parentEl("parent", "1", "<relativePath>../../x</relativePath>"), junit("4.12", ""))}, why + "the parent g:parent:1 of c/pom.xml, at ../../x: outside the repository"},
		{"a parent that does not read", map[string]string{"pom.xml": "<project>", "c/pom.xml": plain}, why + "the parent g:parent:1 of c/pom.xml, at ../pom.xml: pom.xml does not read"},
		{"a cycle", map[string]string{
			"a/pom.xml": pom("parent", parentEl("b", "1", "<relativePath>../b</relativePath>"), ""),
			"b/pom.xml": pom("b", parentEl("parent", "1", "<relativePath>../a</relativePath>"), ""),
			"c/pom.xml": child(parentEl("parent", "1", "<relativePath>../a</relativePath>"), junit("4.12", "")),
		}, why + "the parents of c/pom.xml come back to a/pom.xml"},
		{"a cycle back to the child", map[string]string{
			"b/pom.xml": pom("b", parentEl("c", "1", "<relativePath>../c</relativePath>"), ""),
			"c/pom.xml": "<project>\n" + parentEl("b", "1", "<relativePath>../b</relativePath>") + "<artifactId>c</artifactId><packaging>pom</packaging>\n" + deps(junit("4.12", "")) + "</project>\n",
		}, why + "the parents of c/pom.xml come back to c/pom.xml"},
		{"too deep", nested(maxParents + 1), why + "the parents of c/pom.xml go more than 32 deep"},
	} {
		if got := refusal(t, c.files, of("junit:junit", "c/pom.xml")); !strings.HasPrefix(got, c.want) {
			t.Errorf("%s: %s", c.what, got)
		}
	}
	// Two children of one parent read it once: max_bytes holds the three
	// files once, and one byte less refuses.
	files := map[string]string{"pom.xml": classified, "a/pom.xml": plain, "b/pom.xml": plain}
	limit := int64(len(classified) + 2*len(plain))
	if got := values(t, files, Spec{Name: "junit:junit", Files: []string{"a/pom.xml", "b/pom.xml"}, MaxBytes: limit}); got != "4.12!@a/pom.xml:5"+at+"; 4.12!@b/pom.xml:5"+at {
		t.Errorf("a parent of two: %s", got)
	}
	if got := refusal(t, files, Spec{Name: "junit:junit", Files: []string{"a/pom.xml", "b/pom.xml"}, MaxBytes: limit - 1}); !strings.Contains(got, "max_bytes") {
		t.Errorf("past max_bytes: %s", got)
	}
	// So do two children that name it by its directory.
	byDir := child(parentEl("parent", "1", "<relativePath>../par</relativePath>"), junit("4.12", ""))
	files = map[string]string{"par/pom.xml": classified, "a/pom.xml": byDir, "b/pom.xml": byDir}
	limit = int64(len(classified) + 2*len(byDir))
	if got := refusal(t, files, Spec{Name: "junit:junit", Files: []string{"a/pom.xml", "b/pom.xml"}, MaxBytes: limit - 1}); !strings.Contains(got, "max_bytes") {
		t.Errorf("by its directory, past max_bytes: %s", got)
	}
	if got := values(t, files, Spec{Name: "junit:junit", Files: []string{"a/pom.xml", "b/pom.xml"}, MaxBytes: limit}); got != "4.12!@a/pom.xml:5"+at+"; 4.12!@b/pom.xml:5"+at {
		t.Errorf("a parent of two by its directory: %s", got)
	}
	// A parent the rule lists too spends its bytes once, read first as a
	// parent or first as a listed file.
	files = map[string]string{"pom.xml": classified, "a/pom.xml": plain}
	limit = int64(len(classified) + len(plain))
	for _, order := range [][]string{{"a/pom.xml", "pom.xml"}, {"pom.xml", "a/pom.xml"}} {
		if got := refusal(t, files, Spec{Name: "junit:junit", Files: order, MaxBytes: limit - 1}); !strings.Contains(got, "max_bytes") {
			t.Errorf("%v, past max_bytes: %s", order, got)
		}
		if got := values(t, files, Spec{Name: "junit:junit", Files: order, MaxBytes: limit}); !strings.Contains(got, "4.12!@a/pom.xml:5"+at) || !strings.Contains(got, "4.13.2@pom.xml:4") {
			t.Errorf("%v, a parent listed too: %s", order, got)
		}
	}
	// FromData has no tree to read a parent from.
	if _, err := fromData("pom.xml", "junit:junit", plain); err == nil || !strings.Contains(err.Error(), "is not in the repository") {
		t.Errorf("FromData: %v", err)
	}
}

// chain is the properties p0 to p<n-1>, each the next's value, and
// p<n-1> 1.0: ${p0} reads n expressions deep.
func chain(n int) string {
	var b strings.Builder
	for i := range n - 1 {
		fmt.Fprintf(&b, "<p%d>${p%d}</p%d>", i, i+1, i)
	}
	fmt.Fprintf(&b, "<p%d>1.0</p%d>", n-1, n-1)
	return b.String()
}

// One extractor reads a manifest and its lockfile, a glob's files in git's
// order, and only: keeps one role. Planted break: add ignoring only.
func TestDependencyAcrossFiles(t *testing.T) {
	repo := map[string]string{
		"package.json":        `{"dependencies": {"lodash": "^4.17.0"}}`,
		"package-lock.json":   `{"packages": {"node_modules/lodash": {"version": "4.17.21"}}}`,
		"web/package.json":    `{"devDependencies": {"lodash": "^4.16.0"}}`,
		"docs/README.md":      "lodash 4",
		"api/requirements.in": "x",
	}
	all := of("lodash", "package.json", "package-lock.json", "web/*.json")
	want := "^4.17.0@package.json:1 [package.json dependencies (range)]; 4.17.21@package-lock.json:1 [package-lock.json packages (resolved)]; ^4.16.0@web/package.json:1 [package.json devDependencies (range)]"
	if got := values(t, repo, all); got != want {
		t.Errorf("all:\ngot  %s\nwant %s", got, want)
	}
	all.Only = Resolved
	if got := values(t, repo, all); got != "4.17.21@package-lock.json:1 [package-lock.json packages (resolved)]" {
		t.Errorf("only resolved: %s", got)
	}
	all.Only = Range
	if got := values(t, repo, all); strings.Contains(got, "resolved") || !strings.Contains(got, "^4.16.0") {
		t.Errorf("only range: %s", got)
	}
	got := refusal(t, repo, of("lodash", "docs/*"))
	if !strings.HasPrefix(got, `dependency: errata does not know how "docs/README.md" names a package's version; it reads go.mod, go.work, package.json`) {
		t.Errorf("a glob's file no reader reads: %s", got)
	}
}

// A spec that cannot read loads with a message naming why. Each refusal is
// a planted break of its check.
func TestDependencyRefusesSpecs(t *testing.T) {
	for _, c := range []struct {
		spec Spec
		want string
	}{
		{Spec{Files: []string{"go.mod"}}, "dependency: name is required"},
		{Spec{Name: "x"}, "dependency: files is required"},
		{Spec{Name: "a b", Files: []string{"go.mod"}}, `dependency: name "a b" holds a blank`},
		{Spec{Name: "a\x1b", Files: []string{"go.mod"}}, `dependency: name "a\x1b" holds a blank or a character a terminal acts on`},
		{Spec{Name: strings.Repeat("a", maxName+1), Files: []string{"go.mod"}}, "dependency: name is 1025 bytes long, over the limit of 1024"},
		{Spec{Name: strings.Repeat("a", maxName), Files: []string{"go.mod"}}, ""},
		{Spec{Name: "x", Only: "locked", Files: []string{"go.mod"}}, `dependency: only is "locked"; write range`},
		{Spec{Name: "x", Files: []string{"setup.py"}}, `dependency: errata does not know how "setup.py" names a package's version`},
		{Spec{Name: "x", Files: []string{"../go.mod"}}, "dependency: file \"../go.mod\" is outside the repository"},
		{Spec{Name: "x", Files: []string{"go.mod", "./go.mod"}}, "dependency: files names \"./go.mod\" twice"},
	} {
		_, err := build(c.spec)
		if c.want == "" {
			if err != nil {
				t.Errorf("%q: %v, want it to load", c.spec.Name, err)
			}
			continue
		}
		extracttest.WantError(t, err, c.want)
	}
}

// A file that does not parse, or holds a value of the wrong type where its
// tool wants a string, makes the rule unknown with the file and line
// named. Planted break: text taking a number.
func TestDependencyRefusesFiles(t *testing.T) {
	for _, c := range []struct {
		file, body, want string
	}{
		{"package.json", `{"dependencies": {"x": 1}}`, "package.json: line 1: dependencies of the package is a number, not a string"},
		{"package.json", `{"dependencies": `, "package.json: "},
		{"package.json", `[]`, "package.json: line 1: the file is no mapping of keys, as package.json is"},
		{"Cargo.toml", "[dependencies]\nx = { version = 1 }\n", "Cargo.toml: line 2: version is a number, not a string"},
		// A TOML date or time is no string (#168); planted break: text
		// without its FormDateTime refusal, which read the date's text.
		{"Cargo.toml", "[dependencies]\nx = 1979-05-27\n", "Cargo.toml: line 2: dependencies of the package is a date or a time, not a string, which the tool that reads the file refuses"},
		{"Cargo.toml", "[workspace.dependencies]\nx = { version = 1979-05-27 }\n", "Cargo.toml: line 2: version is a date or a time, not a string"},
		{"Cargo.lock", "[[package]]\nname = \"x\"\nversion = 1979-05-27\n", "Cargo.lock: line 3: version is a date or a time, not a string"},
		{"pyproject.toml", "[tool.poetry.dependencies]\nx = 07:32:00\n", "pyproject.toml: line 2: tool.poetry.dependencies of the package is a date or a time, not a string"},
		{"pyproject.toml", "[project]\ndependencies = [1979-05-27]\n", "pyproject.toml: line 2: a requirement of project.dependencies is a date or a time, not a string"},
		{"poetry.lock", "[[package]]\nname = \"x\"\nversion = 1979-05-27 07:32:00\n", "poetry.lock: line 3: version is a date or a time, not a string"},
		{"pyproject.toml", "[project]\ndependencies = \"x\"\n", "pyproject.toml: line 2: project.dependencies is a string, not a list of requirements"},
		{"pyproject.toml", "\xef\xbb\xbf[project]\n", "pyproject.toml: "},
		{"go.mod", "module m\nfrob x\n", "go.mod:2: unknown directive: frob"},
		{"composer.json", `{"require": {"y": "1", "x": 1}}`, "composer.json: line 1: require of the package is a number, not a string"},
		{"go.mod", "module m\nreplace x => \"./a\u202eb\"\n", `go.mod: line 2: the version "./a\u202eb" holds a control character`},
		{"composer.lock", `{"packages": [{"name": "x", "version": ["1"]}]}`, "composer.lock: line 1: version is a list, not a string"},
		{"pnpm-lock.yaml", "- a\n", "pnpm-lock.yaml: line 1: the file is no mapping of keys, as pnpm-lock.yaml is"},
		{"package-lock.json", `{"dependencies": {"a": {"version": "npm:x@1\u001b"}}}`, `package-lock.json: line 1: the version "1\x1b" holds a control character`},
		{"package-lock.json", `{"packages": {"node_modules/x": {"version": "1\u001b"}}}`, `package-lock.json: line 1: the version "1\x1b" holds a control character`},
		{"package-lock.json", `{"packages": {"": {"name": "x", "version": "1\u001b"}}}`, `package-lock.json: line 1: the version "1\x1b" holds a control character`},
		{"pyproject.toml", "[tool.poetry.dependencies]\nx = \"1\\u001b\"\n", `pyproject.toml: line 2: the version "==1\x1b" holds a control character`},
		{"poetry.lock", "[[package]]\nname = \"x\"\nversion = \"1\\u001b\"\n", `poetry.lock: line 3: the version "1\x1b" holds a control character`},
		{"Gemfile.lock", "GEM\n  specs:\n    x (1\x1b)\n", `Gemfile.lock: line 3: the version "1\x1b" holds a control character`},
	} {
		got := refusal(t, map[string]string{c.file: c.body}, of("x", c.file))
		if !strings.HasPrefix(got, c.want) {
			t.Errorf("%s %q:\ngot  %s\nwant %s", c.file, c.body, got, c.want)
		}
	}
}

// The files hold at most max_bytes in all, the node limit holds for each,
// and a go.mod's lines and tokens are held to it. Planted break: Extract
// reading each file to max_bytes alone.
func TestDependencyBounds(t *testing.T) {
	repo := map[string]string{"a/requirements.txt": "x==1\n", "b/requirements.txt": "x==2\n"}
	if got := values(t, repo, Spec{Name: "x", Files: []string{"*/requirements.txt"}, MaxBytes: 10}); !strings.Contains(got, "2@b/requirements.txt") {
		t.Errorf("at the limit: %s", got)
	}
	got := refusal(t, repo, Spec{Name: "x", Files: []string{"*/requirements.txt"}, MaxBytes: 9})
	if !strings.Contains(got, "the files the extractor reads hold at most max_bytes, 9, in all") {
		t.Errorf("over the limit: %s", got)
	}
	// The values may outgrow the file: Composer's bare 1 is ==1, so 100
	// of them make 399 bytes of value from 199 of range.
	composer := map[string]string{"composer.json": `{"require": {"x": "` + strings.TrimSpace(strings.Repeat("1 ", 100)) + `"}}`}
	if got := values(t, composer, Spec{Name: "x", Files: []string{"composer.json"}, MaxBytes: 399}); !strings.Contains(got, "@composer.json:1") {
		t.Errorf("values at the limit: %s", got)
	}
	got = refusal(t, composer, Spec{Name: "x", Files: []string{"composer.json"}, MaxBytes: 398})
	if !strings.Contains(got, `the values of "x" hold more than 398 bytes in all`) {
		t.Errorf("values over the limit: %s", got)
	}
	// One gem statement of core.MaxValues+1 requirements, 500 013 bytes.
	g := "gem \"x\"" + strings.Repeat(", \"1\"", core.MaxValues+1) + "\n"
	got = refusal(t, map[string]string{"Gemfile": g}, Spec{Name: "x", Files: []string{"Gemfile"}, MaxBytes: 1 << 20})
	if want := "the files hold more than " + strconv.Itoa(core.MaxValues) + ` values of "x", the limit`; !strings.Contains(got, want) {
		t.Errorf("value count limit: %s", got)
	}
	got = refusal(t, map[string]string{"package.json": "[[[[[[[[[[[[[[[[[[[[]]]]]]]]]]]]]]]]]]]]"}, Spec{Name: "x", Files: []string{"package.json"}, MaxBytes: 64})
	if !strings.HasPrefix(got, "package.json: the file can hold up to") {
		t.Errorf("node limit: %s", got)
	}
	got = refusal(t, map[string]string{"go.mod": "module m\ngo 1.22\n"}, Spec{Name: "x", Files: []string{"go.mod"}, MaxBytes: 7*64 - 1})
	if !strings.HasPrefix(got, "go.mod: the file can hold up to 7 lines and tokens") {
		t.Errorf("go.mod limit: %s", got)
	}
}

// Place keeps what decides where the extractor reads and sorts the files;
// Resolve writes max_bytes out.
func TestDependencyPlaceAndResolve(t *testing.T) {
	p := Place(Spec{Name: "x", Files: []string{"b/go.mod", "./a/go.mod"}, Only: Range, MaxBytes: 9})
	if strings.Join(p.Files, " ") != "a/go.mod b/go.mod" || p.MaxBytes != 0 || p.Name != "x" || p.Only != Range {
		t.Errorf("Place: %+v", p)
	}
	s := Spec{Name: "x", Files: []string{"go.mod"}}
	r := Resolve(s)
	r.Files[0] = "y"
	if r.MaxBytes != core.DefaultMaxBytes || s.Files[0] != "go.mod" {
		t.Errorf("Resolve: %+v, spec %+v", r, s)
	}
}

// offset maps an index of between back to data through the mark of the piece
// that holds it: an index in the first of two pieces stops at the second
// mark. Only the property test reached that stop, by chance, so the coverage
// of gemfile.offset, and its CRAP score (scripts/crap), changed from run to run.
func TestGemfileOffsetFindsThePieceOfAnIndex(t *testing.T) {
	g := gemfile{marks: []mark{{at: 0, off: 10}, {at: 5, off: 30}}}
	for _, c := range []struct{ i, want int }{{0, 10}, {2, 12}, {5, 30}, {7, 32}} {
		if got := g.offset(c.i); got != c.want {
			t.Errorf("offset(%d) = %d, want %d", c.i, got, c.want)
		}
	}
}

// describe names each shape and type of value a message can meet. Only the
// mapping, the list and the string reached it before, so its CRAP score
// (scripts/crap) hung on which file a test happened to read.
func TestDescribeNamesEachValue(t *testing.T) {
	for _, c := range []struct {
		n    core.Node
		want string
	}{
		{core.Node{Shape: core.Mapping}, "a mapping"},
		{core.Node{Shape: core.Sequence}, "a list"},
		{core.Node{Shape: core.Scalar, Type: core.TypeNumber}, "a number"},
		{core.Node{Shape: core.Scalar, Type: core.TypeBool}, "a boolean"},
		{core.Node{Shape: core.Scalar, Type: core.TypeString, Form: core.FormDateTime}, "a date or a time"},
		{core.Node{Shape: core.Scalar, Type: core.TypeString}, "a string"},
		{core.Node{Shape: core.Scalar, Type: core.TypeNull}, "null"},
	} {
		if got := describe(&c.n); got != c.want {
			t.Errorf("describe(%+v) = %q, want %q", c.n, got, c.want)
		}
	}
}

// A Yarn 2 lock that is no YAML, or gives an empty version, is refused; an
// entry whose version is no scalar gives nothing. No test reached these
// before, so readYarnBerry's CRAP score (scripts/crap) sat at its edge,
// where a block a property reached by chance would move it.
func TestYarnBerryRefusesWhatItCannotRead(t *testing.T) {
	head := "__metadata:\n  version: 8\n\"x@npm:^1\":\n  version: "
	for _, c := range []struct{ body, want string }{
		{"__metadata: [\n", "yarn.lock: yaml: line 1"},
		{head + "\"\"\n", "yarn.lock: line 4: the version is empty"},
	} {
		if got := refusal(t, map[string]string{"yarn.lock": c.body}, of("x", "yarn.lock")); !strings.HasPrefix(got, c.want) {
			t.Errorf("%q: %s, want %s", c.body, got, c.want)
		}
	}
	run(t, []readCase{{"yarn berry, a version that is a list", "x", "yarn.lock", head + "[1]\n", ""}})
}
