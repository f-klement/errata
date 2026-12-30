package toolconfig

import "testing"

// RuboCop's configuration as rubocop --show-cops read each of these in a
// pod (RuboCop 1.93.0): inherit_from merged under the file, a later
// inherited file over an earlier, a list replaced, the nearest .rubocop.yml
// alone, and YAML 1.1's 0x10 and off read as other values. Planted breaks:
// load merging the file under its inherited files, which took base.yml's
// Exclude; inherited files merged in the other order, which took 111.
func TestRubocopInheritsAsRubocopDoes(t *testing.T) {
	a := files(".rubocop.yml", "inherit_from: base.yml\nLayout/LineLength:\n  Exclude:\n    - b.rb\n",
		"base.yml", "Layout/LineLength:\n  Max: 100\n  Exclude:\n    - a.rb\nAllCops:\n  TargetRubyVersion: 3.1\n",
		"sub/.rubocop.yml", "Layout/LineLength:\n  Max: 77\n")
	want(t, "inherited", got(t, "rubocop", "Layout/LineLength.Max", "", a...), "base.yml:2=100")
	want(t, "replaced list", got(t, "rubocop", "Layout/LineLength.Exclude", "", a...), ".rubocop.yml:4=b.rb")
	want(t, "a float", got(t, "rubocop", "AllCops.TargetRubyVersion", "", a...), "base.yml:6=3.1")
	want(t, "nearest alone", got(t, "rubocop", "Layout/LineLength.Max", "sub", a...), "sub/.rubocop.yml:2=77")
	want(t, "unset", got(t, "rubocop", "Layout/LineLength.Exclude", "sub", a...), "no value: sub/.rubocop.yml, which rubocop reads, does not set")
	c := files(".rubocop.yml", "inherit_from:\n  - one.yml\n  - two.yml\nLayout/IndentationWidth:\n  Width: 4\n",
		"one.yml", "Layout/LineLength:\n  Max: 111\nLayout/IndentationWidth:\n  Width: 3\n", "two.yml", "Layout/LineLength:\n  Max: 122\n")
	want(t, "later inherited", got(t, "rubocop", "Layout/LineLength.Max", "", c...), "two.yml:2=122")
	want(t, "own over inherited", got(t, "rubocop", "Layout/IndentationWidth.Width", "", c...), ".rubocop.yml:5=4")
	b := files(".rubocop.yml", "Layout/LineLength:\n  Max: 0x10\nStyle/StringLiterals:\n  Enabled: off\nStyle/X:\n  Enabled: pending\n  Max: ~\n")
	want(t, "0x10", got(t, "rubocop", "Layout/LineLength.Max", "", b...), ".rubocop.yml:2=0x10!")
	want(t, "off", got(t, "rubocop", "Style/StringLiterals.Enabled", "", b...), ".rubocop.yml:4=off!")
	want(t, "pending", got(t, "rubocop", "Style/X.Enabled", "", b...), ".rubocop.yml:6=pending!")
	want(t, "null", got(t, "rubocop", "Style/X.Max", "", b...), "no value: .rubocop.yml: line 7: Style/X.Max is null, which unsets it")
}

// RuboCop's search stops at the project's root, the topmost Gemfile's
// directory, and then reads that root's .config files. Planted break:
// rubocopFile walking past the project root, which read the root's file.
func TestRubocopSearchStopsAtTheProjectRoot(t *testing.T) {
	fs := files(".rubocop.yml", "A/B:\n  Max: 1\n", "app/Gemfile", "", "app/.config/rubocop/config.yml", "A/B:\n  Max: 2\n", "app/lib/x.rb", "")
	want(t, "project .config", got(t, "rubocop", "A/B.Max", "app/lib", fs...), "app/.config/rubocop/config.yml:2=2")
	fs = append(fs, files("Gemfile", "")...)
	want(t, "topmost Gemfile", got(t, "rubocop", "A/B.Max", "app/lib", fs...), ".rubocop.yml:2=1")
	want(t, "none", got(t, "rubocop", "A/B.Max", "x"), "no value: no .rubocop.yml")
}

// What RuboCop reads otherwise than the cop's own value, or what errata
// cannot see, is refused.
func TestRubocopRefusals(t *testing.T) {
	for _, c := range []struct{ name, data, key, want string }{
		{"erb", "A/B:\n  Max: <%= 1 %>\n", "A/B.Max", "error: .rubocop.yml: line 2: <%, which RuboCop runs as ERB"},
		{"gem", "inherit_gem:\n  g: x.yml\n", "A/B.Max", "error: .rubocop.yml: line 2: inherit_gem reads a file from an installed gem"},
		{"remote", "inherit_from: https://x/y.yml\n", "A/B.Max", "error: .rubocop.yml: line 1: inherit_from names \"https://x/y.yml\", a remote file"},
		{"not sent", "inherit_from: base.yml\n", "A/B.Max", "error: .rubocop.yml: line 1: inherit_from names base.yml; list it in the entry's files"},
		{"outside", "inherit_from: ../base.yml\n", "A/B.Max", "error: .rubocop.yml: line 1: inherit_from: the path \"../base.yml\" names a file outside the repository"},
		{"cycle", "inherit_from: .rubocop.yml\n", "A/B.Max", "error: .rubocop.yml: the file inherits from itself"},
		{"mode", "inherit_mode:\n  merge:\n    - Exclude\nA/B:\n  Exclude: [x]\n", "A/B.Exclude", "error: .rubocop.yml: line 3: inherit_mode names Exclude"},
		{"department", "Layout:\n  Enabled: false\nLayout/LineLength:\n  Enabled: true\n", "Layout/LineLength.Enabled", "error: .rubocop.yml: line 2: the department Layout sets Enabled too"},
		{"cop alone", "A/B:\n  Max: 1\n", "A/B", "error: key \"A/B\" names a cop or a department"},
		{"tag", "A/B:\n  Max: !ruby/regexp /x/\n", "A/B.Max", "error: .rubocop.yml: line 2: the tag !ruby/regexp"},
		{"second document", "A/B:\n  Max: 1\n---\nA/B:\n  Max: 2\n", "A/B.Max", "error: .rubocop.yml: line 3: a second document"},
		{"twice", "A/B:\n  Max: 1\n  Max: 2\n", "A/B.Max", "error: .rubocop.yml: line 3: the key \"Max\" twice"},
		{"merge key", "x: &x\n  Max: 1\nA/B:\n  <<: *x\n", "A/B.Max", "error: .rubocop.yml: line 4: a merge key"},
		{"list file", "- a\n", "A/B.Max", "error: .rubocop.yml: line 1: the file is not a mapping"},
	} {
		fs := files(".rubocop.yml", c.data, ".rubocop2.yml", "")
		want(t, c.name, got(t, "rubocop", c.key, "", fs...), c.want)
	}
	cycle := files(".rubocop.yml", "inherit_from: a.yml\n", "a.yml", "inherit_from: .rubocop.yml\n")
	want(t, "cycle through another", got(t, "rubocop", "A/B.Max", "", cycle...), "error: .rubocop.yml: the file inherits from itself")
}

// An Include or Exclude path RuboCop resolves against another directory
// than dir is not literal: one from a .rubocop* file of another directory.
func TestRubocopPathsOfAnotherDirectory(t *testing.T) {
	fs := files("sub/.rubocop.yml", "inherit_from: ../.rubocop.yml\nA/B:\n  Max: 1\n", ".rubocop.yml", "A/B:\n  Exclude:\n    - x.rb\n    - /abs.rb\n    - '**/y.rb'\n")
	want(t, "moved", got(t, "rubocop", "A/B.Exclude", "sub", fs...), ".rubocop.yml:3=x.rb! .rubocop.yml:4=/abs.rb .rubocop.yml:5=**/y.rb")
	want(t, "same directory", got(t, "rubocop", "A/B.Exclude", "", fs...), ".rubocop.yml:3=x.rb .rubocop.yml:4=/abs.rb")
}

// golangci-lint's search and layouts, as golangci-lint 2.15.0 config path
// read them in a pod: .json, .toml, .yaml, .yml in that order, up the tree;
// a key of one layout read in the other where the migration moved it.
// Planted break: golangciKey without the linters-settings move.
func TestGolangciLayouts(t *testing.T) {
	v1 := files(".golangci.yml", "Linters-Settings:\n  lll:\n    line-length: 99\n  gofmt:\n    simplify: false\n")
	want(t, "v1 key", got(t, "golangci-lint", "linters-settings.lll.line-length", "", v1...), ".golangci.yml:3=99")
	want(t, "v2 key on v1", got(t, "golangci-lint", "linters.settings.lll.line-length", "", v1...), ".golangci.yml:3=99")
	want(t, "v2 formatter key on v1", got(t, "golangci-lint", "formatters.settings.gofmt.simplify", "", v1...), ".golangci.yml:5=false")
	want(t, "v2 only", got(t, "golangci-lint", "linters.default", "", v1...), "error: .golangci.yml: the file is in v1's layout")
	v2 := files("a/.golangci.yaml", "version: \"2\"\nlinters:\n  settings:\n    lll:\n      line-length: 98\nformatters:\n  settings:\n    gofmt:\n      simplify: true\n", "a/.golangci.yml", "version: \"2\"\n")
	want(t, "yaml before yml, walk", got(t, "golangci-lint", "linters.settings.lll.line-length", "a/b", v2...), "a/.golangci.yaml:5=98")
	want(t, "v1 key on v2", got(t, "golangci-lint", "linters-settings.lll.line-length", "a", v2...), "a/.golangci.yaml:5=98")
	want(t, "v1 formatter key on v2", got(t, "golangci-lint", "linters-settings.gofmt.simplify", "a", v2...), "a/.golangci.yaml:9=true")
	want(t, "formatter as a linter", got(t, "golangci-lint", "linters.settings.gofmt.simplify", "a", v2...), "error: a/.golangci.yaml: gofmt is a formatter")
	want(t, "v1 only", got(t, "golangci-lint", "issues.exclude-rules", "a", v2...), "error: a/.golangci.yaml: the file is in v2's layout")
	toml := files(".golangci.toml", "version = \"2\"\n[run]\ntimeout = \"3m\"\n", ".golangci.yml", "version: \"2\"\nrun:\n  timeout: 1m\n")
	want(t, "toml before yml", got(t, "golangci-lint", "run.timeout", "", toml...), ".golangci.toml:3=3m")
	want(t, "json first", got(t, "golangci-lint", "run.timeout", "", append(toml, files(".golangci.json", "{}")...)...), "error: .golangci.json: golangci-lint reads this file first")
	want(t, "folded twice", got(t, "golangci-lint", "run.timeout", "", files(".golangci.yml", "run:\n  timeout: 1m\n  Timeout: 2m\n")...), "error: .golangci.yml: line 3: the key \"Timeout\"")
	want(t, "bad version", got(t, "golangci-lint", "run.timeout", "", files(".golangci.yml", "version: 3\n")...), "error: .golangci.yml: line 1: version is not \"2\"")
	// golangci-lint's own example; Psych and yaml.v3 read 5m as a string.
	if g := got(t, "golangci-lint", "run.timeout", "", files(".golangci.yml", "version: \"2\"\nrun:\n  timeout: 5m\n")...); g != ".golangci.yml:3=5m" {
		t.Errorf("a duration: got %s", g)
	}
}

// PHPStan's file and includes, as phpstan dump-parameters showed them in a
// pod (PHPStan 2.4.1): phpstan.neon, then phpstan.neon.dist, then
// phpstan.dist.neon; an included file's lists joined before the file's;
// the file's level over the included one's. Planted break: resolvePHPStan
// merging with listsReplace, which lost lib.
func TestPHPStanIncludes(t *testing.T) {
	fs := files("phpstan.neon", "includes:\n\t- base.neon\nparameters:\n\tlevel: 3\n\tpaths:\n\t\t- src\n",
		"base.neon", "parameters:\n  level: 8\n  paths: [lib]\n  tmpDir: /tmp/x\n  ignoreErrors:\n    - message: '#foo#'\n      path: x.php\n")
	want(t, "level", got(t, "phpstan", "level", "", fs...), "phpstan.neon:4=3")
	want(t, "paths", got(t, "phpstan", "paths", "", fs...), "base.neon:3=lib phpstan.neon:6=src")
	want(t, "tmpDir", got(t, "phpstan", "tmpDir", "", fs...), "base.neon:4=/tmp/x")
	want(t, "list of maps", got(t, "phpstan", "ignoreErrors", "", fs...), "error: base.neon: line 6: ignoreErrors holds a list or a table")
	order := files("phpstan.dist.neon", "parameters:\n  level: 7\n", "phpstan.neon.dist", "parameters:\n  level: 6\n")
	want(t, "neon.dist before dist.neon", got(t, "phpstan", "level", "", order...), "phpstan.neon.dist:2=6")
	want(t, "parameter", got(t, "phpstan", "tmpDir", "", files("phpstan.neon", "parameters:\n  tmpDir: %rootDir%/tmp\n")...), "phpstan.neon:2=%rootDir%/tmp!")
	moved := files("phpstan.neon", "includes:\n  - conf/base.neon\n", "conf/base.neon", "parameters:\n  paths: [src, /abs]\n")
	want(t, "a path of another directory", got(t, "phpstan", "paths", "", moved...), "conf/base.neon:2=src! conf/base.neon:2=/abs")
	want(t, "replace", got(t, "phpstan", "paths", "", files("phpstan.neon", "parameters:\n  paths!: [a]\n")...), "error: phpstan.neon: line 2: paths!, which replaces")
	want(t, "include not sent", got(t, "phpstan", "level", "", files("phpstan.neon", "includes:\n  - vendor/x.neon\n")...), "error: phpstan.neon: line 2: includes names vendor/x.neon; list it")
	want(t, "include of a parameter", got(t, "phpstan", "level", "", files("phpstan.neon", "includes:\n  - %rootDir%/x.neon\n")...), "error: phpstan.neon: line 2: includes names something other than a file")
	want(t, "unset", got(t, "phpstan", "level", "", files("phpstan.neon", "parameters:\n  level:\n")...), "no value: phpstan.neon, which phpstan reads, does not set level")
	want(t, "none", got(t, "phpstan", "level", "a"), "no value: no phpstan.neon or phpstan.neon.dist or phpstan.dist.neon in a;")
	// PHPStan 2.4.1's dump-parameters put its own items first: [php, zzz]
	// for fileExtensions: [zzz], and so for each of phpstanDefaults.
	defaults := files("phpstan.neon", "parameters:\n  fileExtensions: [zzz]\n  exceptions:\n    uncheckedExceptionClasses: [zzz]\n")
	want(t, "a list PHPStan joins to its own", got(t, "phpstan", "fileExtensions", "", defaults...), "error: phpstan.neon: PHPStan joins its own items of fileExtensions")
	want(t, "a table that holds one", got(t, "phpstan", "exceptions", "", defaults...), "error: phpstan.neon: PHPStan joins its own items of exceptions.uncheckedExceptionClasses")
}

// PHPUnit's file in dir, as PHPUnit 13.5.5 took it in a pod: phpunit.xml,
// then phpunit.dist.xml, then phpunit.xml.dist; a root attribute, and an
// element of <php>.
func TestPHPUnit(t *testing.T) {
	fs := files("phpunit.xml.dist", `<phpunit bootstrap="c.php"/>`, "phpunit.dist.xml", "<?xml version=\"1.0\"?>\n<phpunit\n  colors=\"true\"\n  bootstrap=\"b.php\">\n<php>\n  <ini name=\"memory_limit\" value=\"-1\"/>\n  <env name=\"APP_ENV\" value=\"testing\" force=\"true\"/>\n</php>\n</phpunit>\n")
	want(t, "dist.xml before xml.dist", got(t, "phpunit", "bootstrap", "", fs...), "phpunit.dist.xml:4=b.php")
	want(t, "ini", got(t, "phpunit", "php.ini.memory_limit", "", fs...), "phpunit.dist.xml:6=-1")
	want(t, "env", got(t, "phpunit", "php.env.APP_ENV", "", fs...), "phpunit.dist.xml:7=testing")
	want(t, "unset", got(t, "phpunit", "cacheDirectory", "", fs...), "no value: phpunit.dist.xml, which phpunit reads, does not set cacheDirectory")
	first := append(files("phpunit.xml", `<phpunit bootstrap="a.php"/>`), fs...)
	want(t, "xml first", got(t, "phpunit", "bootstrap", "", first...), "phpunit.xml:1=a.php")
	// An attribute's name inside another's value is not the attribute;
	// PHPUnit 13.5.5 ran b.php for the first. Planted break: attrNode
	// finding the name with a regex over the tag again.
	inValue := files("phpunit.xml", "<?xml version=\"1.0\"?>\n<phpunit cacheDirectory=\" bootstrap=x\"\n  bootstrap=\"b.php\"/>")
	want(t, "name inside a value", got(t, "phpunit", "bootstrap", "", inValue...), "phpunit.xml:3=b.php")
	quotes := files("phpunit.xml", "<phpunit\ta='\" bootstrap=\"'\n bootstrap = 'c.php' ><php><ini\nvalue='v\nname=\"x\"'\n name='x'/></php></phpunit>")
	want(t, "single quotes", got(t, "phpunit", "bootstrap", "", quotes...), "phpunit.xml:2=c.php")
	want(t, "value before name", got(t, "phpunit", "php.ini.x", "", quotes...), "phpunit.xml:3=v")
	for _, c := range []struct{ name, data, key, want string }{
		{"root", `<other/>`, "bootstrap", "error: phpunit.xml: line 1: the root element is <other>"},
		{"twice", "<phpunit><php>\n<ini name=\"a\" value=\"1\"/>\n<ini name=\"a\" value=\"2\"/></php></phpunit>", "php.ini.a", "error: phpunit.xml: line 3: a second element that sets php.ini.a"},
		{"doctype", "<!DOCTYPE x [<!ENTITY e \"1\">]><phpunit/>", "bootstrap", "error: phpunit.xml: line 1: a <!...> declaration"},
		{"no value", `<phpunit><php><ini name="a"/></php></phpunit>`, "php.ini.a", "error: phpunit.xml: line 1: <ini name=\"a\"> has no value attribute"},
		{"key", `<phpunit/>`, "php.ini", "error: key \"php.ini\" is neither"},
		{"broken", "<phpunit>\n<php>", "bootstrap", "error: phpunit.xml: line 2:"},
	} {
		want(t, c.name, got(t, "phpunit", c.key, "", files("phpunit.xml", c.data)...), c.want)
	}
}

// PHPUnit reads an attribute as libxml normalizes it and trims a root
// path; it passes over <php> and its elements in a namespace. Each row is
// what PHPUnit 13.5.6's Loader gave in a pod. Planted breaks: attrValue
// returning Go's value, rootAttr not trimming, and start taking <php> by
// its local name alone.
func TestPHPUnitReadsAsLibxml(t *testing.T) {
	for _, c := range []struct{ name, data, key, want string }{
		{"tab", "<phpunit bootstrap=\"a\tb.php\"/>", "bootstrap", "phpunit.xml:1=a b.php"},
		{"LF", "<phpunit bootstrap=\"a\nb.php\"/>", "bootstrap", "phpunit.xml:1=a b.php"},
		{"CRLF", "<phpunit bootstrap='a\r\nb.php'/>", "bootstrap", "phpunit.xml:1=a b.php"},
		{"reference", "<phpunit bootstrap=\"a&#10;b&#9;&amp;.php\"/>", "bootstrap", "phpunit.xml:1=a\nb\t&.php"},
		{"both", "<phpunit bootstrap=\"a&#9;\tb.php\"/>", "bootstrap", "phpunit.xml:1=a\t b.php"},
		{"trimmed", "<phpunit bootstrap=\"  b.php  \"/>", "bootstrap", "phpunit.xml:1=b.php!"},
		{"CR trimmed", "<phpunit cacheDirectory=\"c&#13;\" bootstrap=\"b.php\r\"/>", "bootstrap", "phpunit.xml:1=b.php!"},
		{"reference trimmed", "<phpunit cacheDirectory=\"c&#13;\"/>", "cacheDirectory", "phpunit.xml:1=c!"},
		{"not a path", "<phpunit colors=\" true\"/>", "colors", "phpunit.xml:1= true"},
		{"ini tab", "<phpunit><php><ini name=\"memory_limit\" value=\"1\t2\"/></php></phpunit>", "php.ini.memory_limit", "phpunit.xml:1=1 2"},
		{"default namespace", "<phpunit xmlns=\"urn:x\" bootstrap=\"b.php\"><php><ini name=\"memory_limit\" value=\"-1\"/></php></phpunit>", "php.ini.memory_limit", "no value: phpunit.xml"},
		{"root attribute under it", "<phpunit xmlns=\"urn:x\" bootstrap=\"b.php\"/>", "bootstrap", "phpunit.xml:1=b.php"},
		{"prefixed php", "<phpunit xmlns:x=\"urn:x\"><x:php><ini name=\"memory_limit\" value=\"-1\"/></x:php></phpunit>", "php.ini.memory_limit", "no value: phpunit.xml"},
		{"prefixed ini", "<phpunit><php><x:ini xmlns:x=\"urn:x\" name=\"memory_limit\" value=\"-1\"/></php></phpunit>", "php.ini.memory_limit", "no value: phpunit.xml"},
	} {
		want(t, c.name, got(t, "phpunit", c.key, "", files("phpunit.xml", c.data)...), c.want)
	}
}

// PHPStan files the plugin cannot layer are refused, naming the file.
func TestPHPStanRefusals(t *testing.T) {
	for _, c := range []struct{ name, data, want string }{
		{"cycle", "includes:\n  - phpstan.neon\n", "error: phpstan.neon: the file includes itself"},
		{"list", "- a\n", "error: phpstan.neon: line 1: the file is not a mapping"},
		{"includes", "includes: x.neon\n", "error: phpstan.neon: line 1: includes is not a list"},
		{"parse", "a: [\n", "error: phpstan.neon: line 2: unexpected end"},
		{"outside", "includes:\n  - ../x.neon\n", "error: phpstan.neon: line 2: includes: the path \"../x.neon\" names a file outside the repository"},
	} {
		want(t, c.name, got(t, "phpstan", "level", "", files("phpstan.neon", c.data)...), c.want)
	}
	// PHPStan 2.4.1's dump-parameters gave each of these items the file
	// did not write.
	for _, key := range []string{"parametersNotInvalidatingCache", "additionalConfigFiles", "allConfigFiles", "composerAutoloaderProjectPaths"} {
		want(t, key, got(t, "phpstan", key, "", files("phpstan.neon", "parameters:\n  "+key+": [x]\n")...), "error: phpstan.neon: PHPStan joins its own items of "+key)
	}
}

// golangci-lint's case folding reaches into lists, where a mapping may
// sit, and refuses a fold that collides there too.
func TestGolangciFoldsKeysInLists(t *testing.T) {
	fs := files(".golangci.yml", "version: \"2\"\nlinters:\n  exclusions:\n    rules:\n      - Path: x.go\n        LINTERS: [lll]\n")
	want(t, "list of mappings", got(t, "golangci-lint", "linters.exclusions.rules", "", fs...), "error: .golangci.yml: line 5: linters.exclusions.rules holds a list or a table")
	twice := files(".golangci.yml", "version: \"2\"\nlinters:\n  exclusions:\n    rules:\n      - path: x.go\n        Path: y.go\n")
	want(t, "fold in a list", got(t, "golangci-lint", "linters.default", "", twice...), "error: .golangci.yml: line 6: the key \"Path\"")
	want(t, "none", got(t, "golangci-lint", "run.timeout", "a"), "no value: no .golangci.json or .golangci.toml or .golangci.yaml or .golangci.yml in a or a directory above it")
	want(t, "unset", got(t, "golangci-lint", "run.timeout", "", files(".golangci.yml", "run: {}\n")...), "no value: .golangci.yml, which golangci-lint reads, does not set run.timeout")
	want(t, "toml that does not parse", got(t, "golangci-lint", "run.timeout", "", files(".golangci.toml", "a = \n")...), "error: .golangci.toml: line 1:")
}
