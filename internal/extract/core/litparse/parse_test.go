package litparse

import (
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core"
)

// read is what the literal extractor reads at path in src, a file of lang:
// each value as text@line, a computed one after a ~, joined by ", ", or
// "error: " and the message.
func read(t *testing.T, lang, src, path string) string {
	t.Helper()
	l, ok := core.LanguageNamed(lang)
	p, err := core.CheckPath("literal", path)
	if !ok || err != nil {
		t.Fatalf("language %s, path %s: %v", lang, path, err)
	}
	root, err := Parse("f", l, []byte(src))
	if err != nil {
		return "error: " + err.Error()
	}
	vs, err := core.Source{File: "f", Limit: core.DefaultMaxBytes}.Values(p, root)
	if err != nil {
		return "error: " + err.Error()
	}
	out := make([]string, len(vs))
	for i, v := range vs {
		out[i] = v.Text + "@" + strconv.Itoa(v.At.Line)
		if v.NotLiteral {
			out[i] = "~" + out[i]
		}
	}
	return strings.Join(out, ", ")
}

// planted is, for each language the reader reads, a file that assigns X
// once, and writes an assignment of PLANTED, or planted in Elixir, in a
// comment, a block comment where the language has one, a string, and a
// heredoc, or for a language with no heredoc its string over lines. Each
// file also assigns S and H that string and that heredoc.
var planted = map[string]string{
	"python": "X = 1\n# PLANTED = 9\nS = 'PLANTED = 9'\nH = \"\"\"\nPLANTED = 9\n\"\"\"\n",
	"ruby": "X = 1\n# PLANTED = 9\n=begin\nPLANTED = 9\n=end\nS = 'PLANTED = 9'\n" +
		"H = <<~EOS\n  PLANTED = 9\nEOS\n",
	"javascript": "const X = 1\n// PLANTED = 9\n/*\nPLANTED = 9\n*/\nconst S = 'PLANTED = 9'\nconst H = `\nPLANTED = 9\n`\n",
	"typescript": "const X: number = 1\n// PLANTED = 9\n/*\nPLANTED = 9\n*/\nconst S = 'PLANTED = 9'\nconst H = `\nPLANTED = 9\n`\n",
	"php": "<?php\n$X = 1;\n// PLANTED = 9\n# PLANTED = 9\n/*\n$PLANTED = 9;\n*/\n$S = '$PLANTED = 9';\n" +
		"$H = <<<'EOT'\n  $PLANTED = 9;\n  EOT;\n",
	"groovy":     "X = 1\n// PLANTED = 9\n/*\nPLANTED = 9\n*/\nS = 'PLANTED = 9'\nH = '''\nPLANTED = 9\n'''\n",
	"kotlin":     "val X = 1\n// PLANTED = 9\n/*\nPLANTED = 9\n*/\nval S = \"PLANTED = 9\"\nval H = \"\"\"\nPLANTED = 9\n\"\"\"\n",
	"scala":      "val X = 1\n// PLANTED = 9\n/*\nPLANTED = 9\n*/\nval S = \"PLANTED = 9\"\nval H = \"\"\"\nPLANTED = 9\n\"\"\"\n",
	"swift":      "let X = 1\n// PLANTED = 9\n/*\nPLANTED = 9\n*/\nlet S = \"PLANTED = 9\"\nlet H = \"\"\"\n  PLANTED = 9\n  \"\"\"\n",
	"elixir":     "x = 1\n# planted = 9\ns = \"planted = 9\"\nh = \"\"\"\n  planted = 9\n  \"\"\"\n",
	"lua":        "X = 1\n-- PLANTED = 9\n--[[\nPLANTED = 9\n]]\nS = 'PLANTED = 9'\nH = [[\nPLANTED = 9\n]]\n",
	"powershell": "$X = 1\n# $PLANTED = 9\n<#\n$PLANTED = 9\n#>\n$S = '$PLANTED = 9'\n$H = @'\n$PLANTED = 9\n'@\n",
}

// plantedInCode is, for each language that interpolates, a file whose
// string holds code that holds a string, written over lines, with an
// assignment of PLANTED in it: review 1's probes. The outer string is
// computed and the planted name is not read.
var plantedInCode = map[string]string{
	"javascript": "const A = `${ `\nPLANTED = 9\n` }`\nconst X = 1\n",
	"typescript": "export const A = `${ `\nexport const PLANTED = 9\n` }`\nexport const X = 1\n",
	"ruby":       "A = \"#{ \"\nPLANTED = 9\n\" }\"\nX = 1\n",
	"elixir":     "a = \"#{ \"\nplanted = 9\n\" }\"\nx = 1\n",
	"python":     "A = f\"\"\"{ \"\"\"\nPLANTED = 9\n\"\"\" }\"\"\"\nX = 1\n",
	"kotlin":     "val A = \"\"\"${ \"\"\"\nval PLANTED = 9\n\"\"\" }\"\"\"\nval X = 1\n",
	"groovy":     "def A = \"\"\"${ \"\"\"\nPLANTED = 9\n\"\"\" }\"\"\"\nX = 1\n",
	"scala":      "val A = s\"\"\"${ \"\"\"\nval PLANTED = 9\n\"\"\" }\"\"\"\nval X = 1\n",
	"swift":      "let A = \"\"\"\n\\( \"\"\"\n  let PLANTED = 9\n  \"\"\" )\n\"\"\"\nlet X = 1\n",
	"powershell": "$A = @\"\n$( @\"\n$PLANTED = 9\n\"@ )\n\"@\n$X = 1\n",
}

// Each language reads the assignment written as code and none of the ones
// planted in a comment, a string or a heredoc: the planted name is absent,
// and the string and the heredoc are literal strings that hold it. Nor
// does it read one planted in a string inside an interpolation: the string
// around the code is computed. Planted breaks: the tokenizer reading a
// comment's span as code; the lexer's walk of an interpolation skipped.
func TestPlantedLiteralsAreNotRead(t *testing.T) {
	for name, src := range plantedInCode {
		x, a, planted := "X", "A", "PLANTED"
		if name == "elixir" {
			x, a, planted = "x", "a", "planted"
		}
		if got := read(t, name, src, planted); got != "" {
			t.Errorf("%s: %s, planted in a string inside an interpolation, read as %s", name, planted, got)
		}
		if got := read(t, name, src, a); !strings.HasPrefix(got, "~") {
			t.Errorf("%s: %s is %s, want it computed", name, a, got)
		}
		if got := read(t, name, src, x); got != "1@"+strconv.Itoa(strings.Count(src, "\n")) {
			t.Errorf("%s: %s is %s, want 1 on the last line", name, x, got)
		}
	}
	for _, l := range literalRows(false) {
		src, ok := planted[l.Name]
		if !ok {
			t.Errorf("%s: no planted file", l.Name)
			continue
		}
		x, s, h, p := "X", "S", "H", "PLANTED"
		if l.Name == "elixir" {
			x, s, h, p = "x", "s", "h", "planted"
		}
		line := "1"
		if l.Name == "php" {
			line = "2"
		}
		if got := read(t, l.Name, src, x); got != "1@"+line {
			t.Errorf("%s: %s is %s, want 1@%s", l.Name, x, got, line)
		}
		if got := read(t, l.Name, src, p); got != "" {
			t.Errorf("%s: %s, planted in comments and strings, read as %s", l.Name, p, got)
		}
		for _, name := range []string{s, h} {
			got := read(t, l.Name, src, name)
			if strings.HasPrefix(got, "~") || !strings.Contains(got, p+" = 9") {
				t.Errorf("%s: %s is %s, want a literal string that holds the planted assignment", l.Name, name, got)
			}
		}
	}
}

// What each language's literals read as: their text, their line, and
// whether the file computes them; a want of error is any refusal, and one
// that starts error: is a refusal that starts with that text.
func TestValues(t *testing.T) {
	for _, c := range []struct{ lang, src, path, want string }{
		// Python: Django's settings, a call's keyword arguments, prefixes.
		{"python", "DATABASES = {\n  'default': {'ENGINE': 'django.db', 'PORT': 5432},\n}\n", "DATABASES.default.PORT", "5432@2"},
		{"python", "X = os.path.join(BASE, 'a')\n", "X", "~os.path.join(BASE, 'a')@1"},
		{"python", "setup(name='a', version='1.0')\n", "setup[0].version", "1.0@1"},
		{"python", "S = f'{x}'\nT = f'plain'\nR = r'\\d' 'e'\nB = b'x'\n", "$[*]", "~f'{x}'@1, plain@2, \\de@3, x@4"},
		// A raw f-string and Scala's raw decode no escape (Python 3.13,
		// Scala 3.3); s does.
		{"python", "R = rf'a\\\\d'\nF = f'a\\\\d'\n", "$[*]", "a\\\\d@1, a\\d@2"},
		{"scala", "val R = raw\"a\\\\d\"\nval Q = raw\"a\\\"d\"\nval S = s\"a\\\\d\"\n", "$[*]", "a\\\\d@1, a\\\"d@2, a\\d@3"},
		// Scala 3.3.4: $$ is a dollar, and f formats its text.
		{"scala", "val S = s\"$${x}\"\nval R = raw\"a$$b\"\nval D = s\"$$$$\"\nval C = s\"$$x\"\n", "$[*]", "${x}@1, a$b@2, $$@3, $x@4"},
		{"scala", "val F = f\"a%%b\"\n", "F", "~f\"a%%b\"@1"},
		{"python", "L = [1, -2, 3.5, None, True, 0x1F]\n", "L[*]", "1@1, -2@1, 3.5@1, None@1, True@1, 0x1F@1"},
		{"python", "T = (1,)\nG = (2)\nE = ()\n", "$[*]", "error: f: path \"$[*]\" selects a sequence at line 1, not a scalar; add [*] to take its members"},
		{"python", "G = (2)\nN = 'a' + 'b'\nC = 1 if x else 2\n", "$[*]", "2@1, ~'a' + 'b'@2, ~1 if x else 2@3"},
		{"python", "X: int = 8080\nY: Final[str] = 'a'\n", "$[*]", "8080@1, a@2"},
		{"python", "S = ('a'\n     'b')\n", "S", "ab@1"},
		// A lone CR ends a statement and a line, as core/lineend says.
		{"python", "A = 1\rB = 2\r\nC = 3", "B", "2@2"},
		{"python", "X = 'a\\n\\t\\u00e9\\x41'\nY = 'a\\d'\n", "$[*]", "a\n\té" + "A@1, ~'a\\d'@2"},
		{"python", "X = '\\xe9'\n", "X", "~'\\xe9'@1"},
		{"python", "X = {'a': 1, 'a': 2}\nY = {a: 1}\nZ = {1, 2}\n", "X", "~{'a': 1, 'a': 2}@1"},
		{"python", "X = {'a': 1, 'a': 2}\nY = {a: 1}\nZ = {1, 2}\n", "Y", "~{a: 1}@2"},
		{"python", "X = {'a': 1, 'a': 2}\nY = {a: 1}\nZ = {1, 2}\n", "Z[*]", "1@3, 2@3"},
		// Ruby: a Gemfile's calls, symbols, a heredoc, modifiers and blocks.
		{"ruby", "gem 'rails', '~> 7.1', require: false\ngem 'pg'\n", "gem[*]['0']", "rails@1, pg@2"},
		{"ruby", "gem 'rails', '~> 7.1', require: false\n", "gem[0].require", "false@1"},
		// A call whose argument the file computes is not literal, whole. Only
		// a rapid property reached this, by chance, so parser.command's coverage,
		// and its CRAP score (scripts/crap), changed from run to run.
		{"ruby", "gem 'rails', ENV['V']\n", "gem[0]", "~gem 'rails', ENV['V']@1"},
		{"ruby", "V = <<~EOS\n  hello\n    world\nEOS\nW = <<-'X'\n  #{a}\n  X\n", "$[*]", "hello\n  world\n@1,   #{a}\n@5"},
		{"ruby", "V = <<~EOS\n  #{a}\nEOS\nC = <<~`EOS`\nls\nEOS\n", "$[*]", "~<<~EOS@1, ~<<~`EOS`@4"},
		{"ruby", "X = 1 if y\nH = { a: 1, 'b' => :c }\n", "H[*]", "1@2, c@2"},
		{"ruby", "X = 1 if y\n", "X", "~1 if y@1"},
		// An if after a name is a modifier, since a name may end a value; after
		// a ( it opens a block, which its End closes. A name and then a ) that
		// closes nothing is no command, and the reader has lost its place. Only
		// a rapid property reached the first and the last, by chance, so the
		// coverage of parser.valueEnd and parser.valueStart, and their CRAP
		// scores (scripts/crap), changed from run to run.
		{"ruby", "X = y if z\nW = 2\n", "$[*]", "~y if z@1, 2@2"},
		{"ruby", "X = (if y then 1 else 2 end)\nW = 2\n", "$[*]", "~(if y then 1 else 2 end)@1, 2@2"},
		{"ruby", "X = 1\nfoo )\n", "X", "error"},
		{"ruby", "V = 1\nif x\n  V = 2\nend\nW = 3\n", "$[*]", "~1@1, 3@5"},
		{"ruby", "V = 1\nwhile x do\n  y\nend\nW = 2\n", "$[*]", "1@1, 2@5"},
		{"ruby", "V = 'a\\nb' \"c\\n\"\nW = `ls`\n", "$[*]", "a\\nbc\n@1, ~`ls`@2"},
		{"ruby", "LIST = []\nLIST << 'a'\n", "LIST", "~[]@1"},
		// [*] over a computed name refuses: no values would be a value
		// errata cannot vouch for.
		{"ruby", "LIST = ['b']\nLIST << 'a'\n", "LIST[*]", "error: f: path \"LIST[*]\": the path selects nothing in the value \"['b']\" at line 1, a node the file only computes"},
		// A filter that tests a key in a computed member refuses: X may be
		// a mapping whose n is a.
		{"python", "S = [{'n': 'a'}, X]\n", "S[?@.n]", "error: f: path \"S[?@.n]\": a filter compares \"X\" at line 1, a value the file only computes"},
		// JavaScript and TypeScript: a Vite config, module.exports, casts.
		{"javascript", "export default defineConfig({ server: { port: 3000 } })\n", "default['0'].server.port", "3000@1"},
		{"javascript", "module.exports = { a: [1, 2] }\n", "module.exports.a[*]", "1@1, 2@1"},
		// An empty statement, a ; that no statement ends, reads as nothing.
		// Only a rapid property reached it, by chance, so parser.statement's
		// coverage, and its CRAP score (scripts/crap), changed from run to run.
		{"javascript", ";\nconst a = 1;;\nconst b = 2\n", "$[*]", "1@2, 2@3"},
		{"javascript", "const x = `${a}`\nconst y = `b`\nlet z = undefined\n", "$[*]", "~`${a}`@1, b@2, undefined@3"},
		{"javascript", "const o = { a, b: 1 }\nconst p = { ...q }\n", "$[*]", "~{ a, b: 1 }@1, ~{ ...q }@2"},
		{"typescript", "export const X: number = 1;\nexport const C = { a: 'b' } as const\n", "C.a", "b@2"},
		{"typescript", "export const C = { a: 'b' } satisfies T;\n", "C.a", "b@1"},
		// PHP: a Laravel config file.
		{"php", "<?php\nreturn [\n  'name' => env('APP', 'L'),\n  'debug' => TRUE,\n];\n", "return.name['1']", "L@3"},
		{"php", "<?php\nreturn array('a' => 1, 'b' => [1, 2]);\n", "return.b[*]", "1@2, 2@2"},
		{"php", "<?php\n$x = 'a\\n';\n$y = \"a\\n\";\n$z = \"$y\";\ndefine('V', '1.0');\n", "$[*]", "error: f: path \"$[*]\" selects a sequence at line 5, not a scalar; add [*] to take its members"},
		{"php", "<?php\n$x = 'a\\n';\n$y = \"a\\n\";\n$z = \"$y\";\n", "$[*]", "a\\n@2, a\n@3, ~\"$y\"@4"},
		{"php", "<?php\n$h = <<<EOT\n    a\n      b\n    EOT;\n", "h", "a\n  b@2"},
		{"php", "<?php\n$a = [1, 'k' => 2];\n", "a", "~[1, 'k' => 2]@2"},
		{"php", "<?php\n$a = 1;\n?>\n", "a", "1@2"},
		// Groovy: a Gradle build.
		{"groovy", "version = '1.0'\napply plugin: 'java'\nimplementation 'a:b:1'\n", "$[*]", "error: f: path \"$[*]\" selects a sequence at line 2, not a scalar; add [*] to take its members"},
		{"groovy", "version = '1.0'\napply plugin: 'java'\n", "apply[0].plugin", "java@2"},
		{"groovy", "def x = \"$y\"\ndef m = [a: 1]\ndef e = [:]\n", "$[*]", "error"},
		{"groovy", "def x = \"$y\"\ndef m = [a: 1]\n", "m.a", "1@2"},
		{"groovy", "plugins {\n  version = '2'\n}\nversion = '1'\n", "version", "~'1'@4"},
		// Kotlin, Scala and Swift.
		{"kotlin", "val v = \"1.0\"\nconst val P = 8080\nval t = \"\"\"a\"\"\".trimIndent()\n", "$[*]", "1.0@1, 8080@2, ~\"\"\"a\"\"\".trimIndent()@3"},
		{"kotlin", "val v = listOf(1, 2)\nval m = mapOf(\"a\" to 1)\n", "$[*]", "error"},
		{"kotlin", "val v = listOf(1, 2)\n", "v['1']", "2@1"},
		{"scala", "name := \"x\"\nval v = s\"$a\"\nval w = \"\"\"raw\\n\"\"\"\nval u = s\"plain\"\n", "$[*]", "x@1, ~s\"$a\"@2, raw\\n@3, plain@4"},
		{"swift", "let package = Package(name: \"x\", dependencies: [.package(url: \"u\", from: \"1.0\")])\n", "package.dependencies[0].from", "1.0@1"},
		{"swift", "let s = \"\"\"\n    a\n      b\n    \"\"\"\nlet r = #\"\\d\"#\nlet i = \"\\(x)\"\n", "$[*]", "a\n  b@1, \\d@5, ~\"\\(x)\"@6"},
		{"swift", "let v: [String: Int] = [\"a\": 1]\nlet e = [:]\nlet m = .v13\n", "$[*]", "error"},
		{"swift", "let v: [String: Int] = [\"a\": 1]\nlet m = .v13\n", "v.a", "1@1"},
		// Elixir: a config.exs, sigils and heredocs.
		{"elixir", "import Config\nconfig :app, port: 4000, repo: MyApp.Repo\n", "config[0][*]", "app@2, 4000@2, MyApp.Repo@2"},
		{"elixir", "x = ~s(a)\ny = ~S(#{a})\nz = ~r/a/\nw = \"\"\"\n  hi\n  \"\"\"\n", "$[*]", "a@1, #{a}@2, ~~r/a/@3, hi\n@4"},
		{"elixir", "x = %{\"a\" => 1, b: 2}\ny = [c: 3]\nz = {1, :ok}\n", "$[*]", "error"},
		{"elixir", "x = %{\"a\" => 1, b: 2}\ny = [c: 3]\n", "x[*]", "1@1, 2@1"},
		{"elixir", "defmodule M do\n  x = 1\nend\ny = 2\n", "$[*]", "2@4"},
		// Lua: a rockspec, tables and blocks.
		{"lua", "local v = '1.0'\nfunction f()\n  v = 2\nend\n", "v", "~'1.0'@1"},
		{"lua", "t = { a = 1, b = { 'x', [[\nlong]] } }\nreturn { x = 1 }\n", "t.b[*]", "x@1, long@1"},
		{"lua", "t = { a = 1, 'b' }\nwhile x do y() end\nu = 1\n", "$[*]", "~{ a = 1, 'b' }@1, 1@3"},
		{"lua", "repeat\n  y = 1\nuntil x\nv = 2\n", "v", "2@4"},
	} {
		got := read(t, c.lang, c.src, c.path)
		if c.want == "error" {
			c.want = "error: "
		}
		if strings.HasPrefix(c.want, "error: ") {
			if !strings.HasPrefix(got, c.want) {
				t.Errorf("%s %q at %s: %s, want an error that starts %s", c.lang, c.src, c.path, got, c.want)
			}
			continue
		}
		if got != c.want {
			t.Errorf("%s %q at %s:\n got %s\nwant %s", c.lang, c.src, c.path, got, c.want)
		}
	}
}

// A name the file changes after it assigns it is computed: an assignment
// in a block, a compound or element assignment, a method called on it, a
// name bound anew, every name an import binds, or a star import after it. A name assigned
// again at the top takes its last value, and a read of the name changes
// nothing. A name in a list of names an assignment changes is changed too,
// and one among a call's arguments is not. Planted breaks: the observer's
// taints dropped; own statements not excused; the star import ignored; the
// list of names not watched.
func TestChangedNamesAreComputed(t *testing.T) {
	for _, c := range []struct{ lang, src, want string }{
		{"python", "A = 1\nB = 2\nC = 3\nD = 4\nE = 5\nF = 6\nG = 7\nH = 8\nI = 9\n" +
			"if x:\n    A = 0\nB += 1\nC['k'] = 1\nD.append(1)\ndef E(): pass\nfor F in y: pass\nimport G\nH = 10\nJ = I\n",
			"~1@1, ~2@2, ~3@3, ~4@4, ~5@5, ~6@6, ~7@7, 10@18, 9@9, ~I@19"},
		{"python", "A = 1\nfrom m import *\nB = 2\n", "~1@1, 2@3"},
		{"python", "A = 1\nB = 2\nA, C = 3, 4\nX = f(\n  B, E = 5)\n", "~1@1, 2@2, ~f(\n  B, E = 5)@4"},

		{"python", "A = [1]\nA = A + [2]\n", "~A + [2]@2"},
		{"javascript", "const A = {}\nA.b = 1\nlet B = 1\nB++\nconst C = 1\nfunction f() { C = 2 }\n", "~A.b = 1@2, ~1@3, ~1@5"},
		{"php", "<?php\n$a = [];\n$a['x'] = 1;\n$b = 1;\n", "~[]@2, 1@4"},
		{"ruby", "A = 1\nA.freeze\nB = 2\n", "~1@1, 2@3"},
		{"ruby", "A = 'x'\nA.concat('y')\n", "~'x'@1"},
		// & is PowerShell's call operator alone.
		{"javascript", "let A = 1\nlet B = c & 'd'\n", "1@1, ~c & 'd'@2"},
	} {
		if got := read(t, c.lang, c.src, "$[*]"); got != c.want {
			t.Errorf("%s %q:\n got %s\nwant %s", c.lang, c.src, got, c.want)
		}
	}
}

// A ++ or -- before a name changes it, in every language that writes one,
// as it does after the name, and one first on its line is never the line
// before's. Planted break: the ++ before a name ignored; one first on its
// line read as the line before's.
func TestPrefixChangesAName(t *testing.T) {
	for _, c := range []struct{ lang, src, path, want string }{
		{"javascript", "let A = 1\n++A\n", "A", "~1@1"},
		{"javascript", "let A = 1\n--A\n", "A", "~1@1"},
		{"javascript", "let A = 1\n++(A)\n", "A", "~1@1"},
		{"javascript", "let A = 1\nlet B = 1\nfunction f() {\n  B\n  ++A\n}\n", "A", "~1@1"},
		{"php", "<?php\n$a = 1;\n++$a;\n", "a", "~1@2"},
		{"javascript", "let A = 1\nlet B = A++ + 1\n", "A", "~1@1"},
		{"javascript", "let A = 1\nlet B = 2 + A\n", "A", "1@1"},
	} {
		if got := read(t, c.lang, c.src, c.path); got != c.want {
			t.Errorf("%s %q at %s:\n got %s\nwant %s", c.lang, c.src, c.path, got, c.want)
		}
	}
}

// The names one assignment sets through a bracket, as each language writes
// it, are changed: Python's a, *b, [a, b] and (a, b), Ruby's a, *b and a, =,
// JavaScript's [a, b] and ({a, b} = o), PHP's [$a, $b] and list($a, $b),
// Groovy's and Swift's (a, b), and Elixir's {a, b} and [a, b]. The names in
// a bracket no assignment follows change nothing. Planted breaks: the
// groups not opened; a group's close not read; the * not listing; the ,
// after a group not listing; the , after an inner group listing.
func TestGroupsOfNamesChange(t *testing.T) {
	for _, c := range []struct{ lang, src, path, want string }{
		{"python", "A = 0\nA, *B = 1, 2, 3\n", "A", "~0@1"},
		{"python", "A = 0\n*B, A = 1, 2, 3\n", "A", "~0@1"},
		{"python", "A = 0\n[A, B] = 1, 2\n", "A", "~0@1"},
		{"python", "A = 0\n(A, B) = 1, 2\n", "A", "~0@1"},
		{"python", "A = 0\nB = 0\n(A, X), C = (1, 2), 3\nD, [B, Y] = 1, (2, 3)\n", "$[*]", "~0@1, ~0@2"},
		{"python", "X = 0\n[X, (A, B), C] = 1, (2, 3), 4\n", "X", "~0@1"},
		{"python", "A = 0\nB = 0\nprint(A,\n  B)\nX = (A, B)\n", "B", "0@2"},
		{"ruby", "A = 0\nA, *B = 1, 2\n", "A", "~0@1"},
		{"ruby", "A = 1\nA, = 2\n", "A", "~1@1"},
		{"javascript", "let A = 0\n;[A, B] = [1, 2]\n", "A", "~0@1"},
		{"javascript", "let A = 0\nlet B = 1\n;({A, B} = o)\n", "$[*]", "~0@1, ~1@2"},
		{"php", "<?php\n$a = 0;\n[$a, $b] = [1, 2];\n", "a", "~0@2"},
		{"php", "<?php\n$a = 0;\nlist($a, $b) = [1, 2];\n", "a", "~0@2"},
		{"php", "<?php\n$a = 0;\n$b = 0;\n$c = [$a, $b];\n", "a", "0@2"},
		{"groovy", "def A = 0\n(A, B) = [1, 2]\n", "A", "~0@1"},
		{"swift", "var A = 0\n(A, B) = (1, 2)\n", "A", "~0@1"},
		{"elixir", "a = 0\n{a, b} = {1, 2}\n", "a", "~0@1"},
		{"elixir", "a = 0\n[a, b] = [1, 2]\n", "a", "~0@1"},
		{"kotlin", "var A = 0\nvar B = 0\nfun f() = listOf(A, B)\n", "$[*]", "0@1, 0@2"},
	} {
		if got := read(t, c.lang, c.src, c.path); got != c.want {
			t.Errorf("%s %q at %s:\n got %s\nwant %s", c.lang, c.src, c.path, got, c.want)
		}
	}
}

// A statement at the top that one of the row's Exits words starts may end
// the run, so what the file assigns after it is not literal, and what it
// assigns before stands; so may one that a condition, a loop or a handler
// starts with an Exits word anywhere in it. An Exits word in a class's
// body, or used as a name, is none, and outside PowerShell so is one in a
// bracket, a block or a function's definition. Planted breaks: Exits
// ignored; the names before it made computed; the controls ignored; every
// statement read as a control; a class's body read as the top; the own
// level rule dropped; def no function's word; PowerShell read as any other
// row; Groovy's def a function's word; a do after a value ruling, or one
// after = not; the blocks around a break ignored; a control's block or a
// switch's clause not ruled; a ; or a line end, a member or a ( taking a
// control's block; a function's block ruled; a control ruling a block
// anywhere, or not first in the file, after a label, an opening bracket,
// =, } or ;.
func TestExitsEndTheRun(t *testing.T) {
	for _, c := range []struct{ lang, src, path, want string }{
		{"powershell", "$x = 'a'\nexit\n$x = 'b'\n", "x", "~'b'@3"},
		{"powershell", "$x = 'a'\nreturn\n$y = 'b'\n", "$[*]", "a@1, ~'b'@3"},
		{"powershell", "$x = 'a'\nif ($c) { exit }\n$x = 'b'\n", "x", "~'b'@3"},
		{"powershell", "$x = 'a'\nfunction f { return }\n$x = 'b'\n", "x", "b@3"},
		{"powershell", "$x = 'a'\nbreak\n$x = 'b'\n", "x", "~'b'@3"},
		{"powershell", "$x = 'a'\ncontinue\n$x = 'b'\n", "x", "~'b'@3"},
		{"python", "A = 1\nif x:\n    sys.exit(0)\nB = 2\n", "B", "~2@4"},
		{"python", "A = 1\nif x: raise SystemExit\nB = 2\n", "B", "~2@3"},
		{"python", "def f():\n    return 1\nB = 2\n", "B", "2@3"},
		{"python", "if x:\n    o.exit()\nB = 2\n", "B", "2@3"},
		{"ruby", "A = 1\nthrow :done\nA = 2\n", "A", "~2@3"},
		{"ruby", "A = 1\nreturn if x\nA = 2\n", "A", "~2@3"},
		{"python", "A = 1\nexit()\nA = 2\n", "A", "~2@3"},
		{"python", "exit = 1\nA = 2\n", "A", "2@2"},
		{"python", "import sys\nA = 1\nsys.exit(0)\nA = 2\n", "A", "~2@4"},
		{"python", "A = 1\nraise SystemExit\nA = 2\n", "A", "~2@3"},
		{"python", "A = 1\nsys.exits = 0\nA = 2\n", "A", "2@3"},
		{"javascript", "let A = 1\nprocess.exit(1)\nA = 2\n", "A", "~2@3"},
		{"groovy", "A = 1\nSystem.exit(1)\nA = 2\n", "A", "~2@3"},
		{"lua", "A = 1\nos.exit(1)\nA = 2\n", "A", "~2@3"},
		{"lua", "A = 1\nerror('x')\nA = 2\n", "A", "~2@3"},
		{"php", "<?php\nreturn ['a' => 1];\n$x = 2;\n", "x", "~2@3"},
		{"php", "<?php\nreturn ['a' => 1];\n$x = 2;\n", "return.a", "1@2"},
		// A bare break or continue in a statement a loop or a switch
		// starts leaves only the statement; a labelled one, or one in a
		// block a pipeline runs, may end the run.
		{"powershell", "$x = 'a'\nforeach ($i in 1) { break }\n$x = 'b'\n", "x", "b@3"},
		{"powershell", "$x = 'a'\nswitch (1) { 1 { 'one'; break } }\n$x = 'b'\n", "x", "b@3"},
		{"powershell", "$x = 'a'\nwhile ($c) { continue }\n$x = 'b'\n", "x", "b@3"},
		{"powershell", "$x = 'a'\n:l foreach ($i in 1) { break }\n$x = 'b'\n", "x", "b@3"},
		{"powershell", "$x = 'a'\nforeach ($i in 1) { break outer }\n$x = 'b'\n", "x", "~'b'@3"},
		{"powershell", "$x = 'a'\nforeach ($i in 1) {\n  break\n  $y = 1\n}\n$x = 'b'\n", "x", "b@6"},
		{"powershell", "$x = 'a'\nif ($c) { break }\n$x = 'b'\n", "x", "~'b'@3"},
		{"powershell", "$x = 'a'\n1 | ForEach-Object { break }\n$x = 'b'\n", "x", "~'b'@3"},
		// A label before a control, and a block run at once.
		{"powershell", "$x = 'a'\n:l while ($c) { return }\n$x = 'b'\n", "x", "~'b'@3"},
		{"powershell", "$x = 'a'\n& { return }\n$x = 'b'\n", "x", "~'b'@3"},
		{"powershell", "$x = 'a'\n. { return }\n$x = 'b'\n", "x", "~'b'@3"},
		{"ruby", "A = 1\nx = if c then return end\nA = 2\n", "A", "~2@3"},
		{"javascript", "let A = 1\nf(function () { if (x) return 1 })\nA = 2\n", "A", "2@3"},
		{"powershell", "$x = 'a'\n& f { return }\n$x = 'b'\n", "x", "b@3"},
		// An exit inside an expression at the top, and a control there.
		{"powershell", "$x = 'a'\n$y = if ($c) { exit }\n$x = 'b'\n", "x", "~'b'@3"},
		{"powershell", "$x = 'a'\n$y = if ($c) { return }\n$x = 'b'\n", "x", "~'b'@3"},
		{"powershell", "$x = 'a'\nWrite-Output $(exit)\n$x = 'b'\n", "x", "~'b'@3"},
		{"powershell", "$x = 'a'\n[Environment]::Exit(0)\n$x = 'b'\n", "x", "~'b'@3"},
		{"powershell", "$x = 'a'\n$sb = { exit }\n$x = 'b'\n", "x", "~'b'@3"},
		{"python", "A = 1\nx or sys.exit()\nA = 2\n", "A", "~2@3"},
		{"python", "A = 1\nassert x\nA = 2\n", "A", "~2@3"},
		{"ruby", "A = 1\nx or exit\nA = 2\n", "A", "~2@3"},
		{"ruby", "A = 1\nKernel.exit\nA = 2\n", "A", "~2@3"},
		{"javascript", "let A = 1\nc && process.exit()\nA = 2\n", "A", "~2@3"},
		{"php", "<?php\n$x = 1;\n$c or die();\n$x = 2;\n", "x", "~2@4"},
		// In PowerShell an exit in a function's body may end the run when it
		// is called: the names after the function are not literal. A return
		// there ends only the function, and so does one under a control in
		// its body.
		{"powershell", "$x = 'a'\nfunction f { exit }\nf\n$x = 'b'\n", "x", "~'b'@4"},
		// In any other row an exit counts at its statement's own level or
		// under a control there, and none in a bracket, a block or a
		// function's definition: a helper that raises, a task's block and a
		// callback leave the names after them literal.
		{"python", "def f():\n    raise X\nB = 2\n", "B", "2@3"},
		{"python", "def f(): raise X\nB = 2\n", "B", "2@2"},
		{"python", djangoSettings, "INSTALLED_APPS[*]", "django.contrib.admin@12, app@12"},
		{"python", setupPy, "REQUIRES[*]", "requests>=2@10"},
		{"ruby", "task :check do\n  raise 'no' unless File.exist?('x')\nend\nVERSION = '1.2.3'\n", "VERSION", "1.2.3@4"},
		{"ruby", "A = 1\n[1].each { exit }\nA = 2\n", "A", "2@3"},
		{"groovy", "tasks.register('check') {\n    doLast { throw new GradleException('no') }\n}\nversion = '1.2.3'\n", "version", "1.2.3@4"},
		{"javascript", "function need(n) { if (!process.env[n]) throw new Error(n) }\nconst PORT = 8080\n", "PORT", "8080@2"},
		{"javascript", "process.on('exit', () => { process.exit(1) })\nconst VERSION = '1.2.3'\n", "VERSION", "1.2.3@2"},
		{"php", "<?php\nfunction need($n) { if (!getenv($n)) { throw new Exception($n); } }\n$port = 8080;\n", "port", "8080@3"},
		{"python", "class C:\n    def m(self):\n        sys.exit(1)\nC().m()\nB = 2\n", "B", "~2@5"},
		// Groovy's def may start a variable's definition, and is no
		// function's word there.
		{"groovy", "def v = System.getenv('V') ?: System.exit(1)\nversion = '1.2.3'\n", "version", "~'1.2.3'@2"},
		// A do after = rules the statement, as a do after a value does not.
		{"powershell", "$x = 'a'\n$y = do { return } while ($c)\n$x = 'b'\n", "x", "~'b'@3"},
		// A break in a block that runs later, as one a variable holds, is
		// not the loop's: the run may end where the block runs. One under a
		// control in the loop's body leaves the loop.
		{"powershell", "$x = 'a'\nforeach ($i in 1) { $sb = { break } }\n$x = 'b'\n", "x", "~'b'@3"},
		{"powershell", "$x = 'a'\nforeach ($i in 1) { $sb = { break } }\n& $sb\n$x = 'b'\n", "x", "~'b'@4"},
		{"powershell", "$x = 'a'\nforeach ($i in 1) { if ($c) { break } elseif ($d) { continue } }\n$x = 'b'\n", "x", "b@3"},
		{"powershell", "$x = 'a'\nwhile ($c) { try { break } catch [Exception] { break } }\n$x = 'b'\n", "x", "b@3"},
		// A control's block is the next { at its depth on its line: a ; or a
		// line end before it, or a member named as a control, opens none.
		{"powershell", "$x = 'a'\nforeach ($i in 1) { do { } while ($c); $sb = { break } }\n$x = 'b'\n", "x", "~'b'@3"},
		{"powershell", "$x = 'a'\nforeach ($i in 1) {\n  do { } while ($c)\n  $sb = { break }\n}\n$x = 'b'\n", "x", "~'b'@6"},
		{"powershell", "$x = 'a'\nforeach ($i in 1) { $sb = $o.if, { break } }\n$x = 'b'\n", "x", "~'b'@3"},
		{"python", "def f(x):\n    y = 1 if x else 2\n    return y\nB = 2\n", "B", "2@4"},
		{"ruby", "def f\n  y = if x then 1 end\n  return y\nend\nA = 2\n", "A", "2@5"},
		// A control's word used as an argument rules no block: the block is
		// a value, and a break in it may end the run where it runs.
		{"powershell", "$x = 'a'\nforeach ($i in 1) { $sb = (Write-Output while { break })[1] }\n& $sb\n$x = 'b'\n", "x", "~'b'@4"},
		{"powershell", "$x = 'a'\nforeach ($i in 1) { $sb = Write-Output -InputObject while, { break } }\n& $sb[1]\n$x = 'b'\n", "x", "~'b'@4"},
		// An exit in a string's code ends the run as one outside it does.
		{"powershell", "$x = 'a'\nWrite-Output \"$(exit)\"\n$x = 'b'\n", "x", "~'b'@3"},
		{"powershell", "$x = 'a'\nWrite-Output \"$([Environment]::Exit(0))\"\n$x = 'b'\n", "x", "~'b'@3"},
		{"powershell", "$x = 'a'\nWrite-Output \"$($o.exit)\"\n$x = 'b'\n", "x", "b@3"},
		{"ruby", "A = 1\nputs \"#{exit}\"\nA = 2\n", "A", "2@3"},
		// A function's body is no control's: a break in it may end the run
		// where the function is called. A control rules its block where a
		// statement or an expression starts it.
		{"powershell", "$x = 'a'\nforeach ($i in 1) { function f { break } }\nf\n$x = 'b'\n", "x", "~'b'@4"},
		{"powershell", "foreach ($i in 1) { break }\n$x = 'b'\n", "x", "b@2"},
		{"powershell", "$x = 'a'\nforeach ($i in 1) { $y = $(if ($true) { break }) }\n$x = 'b'\n", "x", "b@3"},
		{"powershell", "$x = 'a'\nforeach ($i in 1) { $y = if ($true) { break }; if ($c) { break } }\n$x = 'b'\n", "x", "b@3"},
	} {
		if got := read(t, c.lang, c.src, c.path); got != c.want {
			t.Errorf("%s %q at %s:\n got %s\nwant %s", c.lang, c.src, c.path, got, c.want)
		}
	}
	// A method named throw in a class's body ends nothing.
	members(t, []struct{ lang, src, name, want string }{
		{"javascript", "class C {\n  throw() {}\n}\nlet A = 1\n", "A", "1@4"},
	})
}

// Code inside a string may change a name where the string stands: a piece
// that assigns, bumps, calls, sources or holds a setter may set any name,
// as a setter of its statement does, and one that defines an alias makes
// no name literal. A piece that only reads leaves the names literal, and
// so does text that only looks like code. Planted breaks: strings' code
// not read; a piece's assignment, ++, call operator, Source, Setters,
// Items or Definers ignored; the nested strings of a piece not read; the
// pieces in a format spec dropped; the spec read as code; a heredoc's
// body not read; the budget ignored; code the tokenizer cannot read let
// through; a PHP piece read as text; an exit in a piece ignored, or one
// after a member counted; a block's } in a piece read as an operand.
func TestCodeInStrings(t *testing.T) {
	for _, c := range []struct{ lang, src, path, want string }{
		{"powershell", "$step = 1\nWrite-Output \"Step $($step++)\"\n", "step", "~1@1"},
		{"powershell", "$x = 'a'\nWrite-Output \"v$($x = 'b')\"\n", "x", "~'a'@1"},
		{"powershell", "$x = 'a'\n\"$(Set-Variable x 'b')\"\n", "x", "~'a'@1"},
		{"powershell", "$a = 'x'\nWrite-Output \"$(. ./b.ps1)\"\n", "a", "~'x'@1"},
		{"powershell", "$a = 'x'\nWrite-Output \"$(.$f)\"\n", "a", "~'x'@1"},
		{"powershell", "$sb = { \"$(Set-Variable x 'b')\" }\n$x = 'a'\n1 | % $sb\n", "x", "~'a'@2"},
		{"powershell", "$x = 'a'\nWrite-Output \"$(& $c x 'b')\"\n", "x", "~'a'@1"},
		{"powershell", "$x = 'a'\nWrite-Output \"$(Set-Item $p 'b')\"\n", "x", "~'a'@1"},
		{"powershell", "$x = 'a'\nWrite-Output \"$(\"$($x = 'b')\")\"\n", "x", "~'a'@1"},
		{"powershell", "$x = 'a'\n\"$(\"$(\"$(\"$(\"$(\"$(1)\")\")\")\")\")\"\n", "x", "a@1"},
		{"powershell", "$x = 'a'\nWrite-Output @\"\n$($x = 'b')\n\"@\n", "x", "~'a'@1"},
		{"powershell", "Write-Output \"$(sal s sv)\"\n$x = 'a'\ns x 'b'\n", "x", "~'a'@2"},
		{"powershell", "$v = 'x'\n$y = \"v $($v.Major) $(Get-Date) ${v} $v = 1\"\n$h = @{}\n\"$($h.'k')\"\n", "v", "x@1"},
		{"ruby", "x = 1\nputs \"#{x += 1}\"\n", "x", "~1@1"},
		{"ruby", "x = 1\nputs <<~E\n  #{x += 1}\nE\n", "x", "~1@1"},
		{"ruby", "x = 1\nputs \"#{x + 1} x = 2\", <<~'E'\n  #{x += 1}\nE\n", "x", "1@1"},
		{"python", "B = 1\nprint(f\"{(B := 2)}\")\n", "B", "~1@1"},
		{"python", "B = 1\nprint(f\"{B:{(W := 3)}}\")\n", "B", "~1@1"},
		{"python", "B = 1\nprint(f\"{B:>{W}} {B:'>4} {B!r} {B == 1} {{B = 2}}\")\n", "B", "1@1"},
		{"javascript", "let A = 1\nconsole.log(`${A++}`)\n", "A", "~1@1"},
		{"javascript", "let A = 1\nconsole.log(`${`${A += 1}`}`)\n", "A", "~1@1"},
		{"javascript", "let A = 1\nconsole.log(`${A + 1} ${A === 1} A = 2`)\n", "A", "1@1"},
		{"typescript", "let A = 1\nconsole.log(`${A++}`)\n", "A", "~1@1"},
		{"kotlin", "var A = 1\nprintln(\"${A++}\")\n", "A", "~1@1"},
		{"groovy", "A = 1\nprintln \"${A++}\"\n", "A", "~1@1"},
		{"scala", "var A = 1\nprintln(s\"${A += 1}\")\n", "A", "~1@1"},
		{"swift", "var A = 1\nprint(\"\\(A += 1)\")\n", "A", "~1@1"},
		{"php", "<?php\n$a = 1;\necho \"{$a++}\";\n", "a", "~1@2"},
		{"elixir", "a = 1\nIO.puts \"#{a = 2}\"\n", "a", "~1@1"},
		{"powershell", "$a = 'x'\nWrite-Output \"$(if ($true) {}.$f)\"\n", "a", "~'x'@1"},
		// A piece marks what the same code outside a string marks: Ruby
		// 3.3, Python 3.13 and Node 24 end each with the call made.
		{"ruby", "L = ['a']\nputs \"#{L.push 'b'}\"\n", "L", "~['a']@1"},
		{"ruby", "S = 'a'\nputs \"#{S.replace 'b'}\"\n", "S", "~'a'@1"},
		{"python", "L = ['a']\nprint(f\"{L.append('b')}\")\n", "L", "~['a']@1"},
		{"python", "L = ['a']\nprint(f\"{f'{L.append(1)}'}\")\n", "L", "~['a']@1"},
		{"javascript", "let L = ['a']\nconsole.log(`${L.push('b')}`)\n", "L", "~['a']@1"},
		{"ruby", "x = 1\ny = \"#{(]}\"\n", "x", "error: f: line 2: code the reader cannot read stands in a string here, so the literal reader lost its place and cannot tell values from code after it (docs/reference.md#literal)"},
		// Ruby's ?} is a character, and the piece goes on past it; a name
		// that ends in ? is a name.
		{"ruby", "x = 1\nputs \"#{?}; x += 1}\"\n", "x", "~1@1"},
		{"ruby", "x = 1\nputs \"#{?\\}; x += 1}\"\n", "x", "~1@1"},
		{"ruby", "y = 1\nputs \"#{y}#{x.zero?}\"\n", "y", "1@1"},
		// Scala 3.3: any word processes a string, and a backslash escapes
		// no $; Swift 6.0: a raw string's code opens with its own #s.
		{"scala", "var A = 1\nprintln(foo\"${A += 1}\")\n", "A", "~1@1"},
		{"scala", "var A = 1\nprintln(raw\"\\${A += 1}\")\n", "A", "~1@1"},
		{"scala", "var A = 1\nprintln(s\"${foo\"${A += 1}\"}\")\n", "A", "~1@1"},
		{"scala", "var A = 1\nprintln(foo\"$A\")\nprintln(\"${A += 1}\")\nval B = if (A > 0) \"\" else \"${A += 1}\"\n", "A", "1@1"},
		{"swift", "var A = 1\nprint(##\"\\##(A += 1)\"##)\n", "A", "~1@1"},
		{"swift", "var A = 1\nprint(##\"\\#(A += 1)\"##)\n", "A", "1@1"},
		// Swift 6.0.3 and Scala 3.3.4 end each of these with A=2: the text
		// that looks like code closes nothing.
		{"swift", "var A = 1\nprint(##\"\\#( \"##); A += 1; print(##\" )\"##)\n", "A", "~1@1"},
		{"swift", "var A = 1\nlet s = ##\"\\#(\"##; A += 1; let t = ##\")\"##\n", "A", "~1@1"},
		{"scala", "var A = 1\nprintln(s\"$${\"); A += 1; println(s\"}\")\n", "A", "~1@1"},
		{"scala", "var A = 1\nprintln(raw\"$${\"); A += 1; println(raw\"}\")\n", "A", "~1@1"},
		{"powershell", "$x = 'a'\n\"$(${a`}b})\"\n", "x", "error: f: line 2: code the reader cannot read stands in a string here, so the literal reader lost its place and cannot tell values from code after it (docs/reference.md#literal)"},
	} {
		if got := read(t, c.lang, c.src, c.path); got != c.want {
			t.Errorf("%s %q at %s:\n got %s\nwant %s", c.lang, c.src, c.path, got, c.want)
		}
	}
}

// Strings whose code nests deeper than the reader's budget refuse the
// file: each level reads the pieces of the levels inside it again.
func TestCodeInStringsHasABudget(t *testing.T) {
	src := "$x = 'a'\n" + strings.Repeat("\"$(", 200) + strings.Repeat(")\"", 200) + "\n"
	if got := read(t, "powershell", src, "x"); !strings.Contains(got, "code nests in strings deeper") {
		t.Errorf("got %s", got)
	}
	if got := read(t, "powershell", "$x = 'a'\n\"$(\"$(\"$(1)\")\")\"\n", "x"); got != "a@1" {
		t.Errorf("got %s", got)
	}
}

// djangoSettings is a settings file with the usual helper that raises.
const djangoSettings = "import os\nfrom django.core.exceptions import ImproperlyConfigured\n\n" +
	"def get_env_variable(var_name):\n    try:\n        return os.environ[var_name]\n    except KeyError:\n" +
	"        raise ImproperlyConfigured('Set %s' % var_name)\n\n" +
	"DEBUG = False\nALLOWED_HOSTS = ['example.com']\nINSTALLED_APPS = ['django.contrib.admin', 'app']\n"

// setupPy is a setup.py with the packaging guide's find_version.
const setupPy = "import re\nfrom setuptools import setup\n\ndef find_version(path):\n" +
	"    m = re.search(r'x', open(path).read())\n    if m:\n        return m.group(1)\n" +
	"    raise RuntimeError('Unable to find version string.')\n\n" +
	"REQUIRES = ['requests>=2']\nsetup(name='x', version=find_version('x.py'), install_requires=REQUIRES)\n"

// A dotted name assigns a member of the mapping its first part names; one
// whose first part another statement assigned a value makes it computed.
func TestDottedNames(t *testing.T) {
	for _, c := range []struct{ lang, src, path, want string }{
		{"ruby", "s.name = 'a'\ns.version = '1.0'\n", "s[*]", "a@1, 1.0@2"},
		{"python", "a = 1\na.b = 2\n", "a", "~a.b = 2@2"},
		{"python", "a.b = 1\na.b.c = 2\n", "a", "~a.b.c = 2@2"},
		{"groovy", "gem 'x'\ngem.y = 1\n", "gem", "~gem.y = 1@2"},
		{"groovy", "a = 1\na 'x'\n", "a", "~a 'x'@2"},
	} {
		if got := read(t, c.lang, c.src, c.path); got != c.want {
			t.Errorf("%s %q at %s:\n got %s\nwant %s", c.lang, c.src, c.path, got, c.want)
		}
	}
}

// A file the reader loses its place in is refused, naming the line: a
// bracket that never closes or closes none, a block that never ends or an
// end with no block, a string that runs to the end of the file, a PHP file
// that does not start with <?php or has text after ?>. Planted breaks:
// closed not checked; a closer not matched to its opener; CheckSpan not
// called.
func TestRefusals(t *testing.T) {
	for _, c := range []struct{ lang, src, want string }{
		{"python", "X = [1,\nY = 2\n", "f: line 1: a bracket opens here and never closes"},
		{"python", "X = 1]\n", "f: line 1: a ] closes no bracket open"},
		{"python", "X = (1]\n", "f: line 1: a ] closes no bracket open"},
		{"ruby", "X = 1\nif y\n  z\n", "f: line 2: a block opens here and never ends"},
		{"ruby", "X = 1\nend\n", "f: line 2: end ends no block open"},
		{"lua", "X = 1\nuntil x\n", "f: line 2: until ends no block open"},
		{"python", "X = 1\nY = 'a\nZ = \"\"\"b\n", "f: line 2: a string opens here and ends unclosed at its line's end"},
		{"python", "X = 1\nZ = \"\"\"b\n", "f: line 2: a string opens here and runs to the end of the file"},
		{"php", "<html><?php $a = 1;", "f: line 1: text that is not code stands here, outside <?php ... ?>"},
		{"php", "<?php $a = 1; ?>\n<p>x</p>\n", "f: line 2: text that is not code stands here"},
		{"php", "<?php\n$a = 1; // ?>\n$PLANTED = 9;\n", "f: line 3: text that is not code stands here"},
		{"php", "<?php\n$a = 1; # x ?>\n$PLANTED = 9;\n", "f: line 3: text that is not code stands here"},
		{"lua", "a = \"x\\z\nPLANTED = 9 --\"\nb = 1\n", "f: line 1: a string opens here and ends unclosed at its line's end"},
		{"ruby", "x = <<~EOS\nno end\n", "f: line 1: a string opens here and runs to the end of the file"},
	} {
		got := read(t, c.lang, c.src, "$")
		if !strings.HasPrefix(got, "error: "+c.want) {
			t.Errorf("%s %q:\n got %s\nwant error: %s", c.lang, c.src, got, c.want)
		}
	}
}
