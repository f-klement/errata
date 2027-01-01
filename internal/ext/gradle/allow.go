package gradle

import (
	"strings"

	"github.com/f-klement/errata/internal/extract/core/gradlescan"
)

// The allowlist (owner, #402). A script's values are literal only when
// every statement of it, and of each script that can reach its project,
// has a shape errata reads in full. In either DSL that is, at the top:
//
//   - version, group or description = a value;
//   - ext.x = a value, Kotlin's extra["x"] = a value, val x by extra(a
//     value), and Kotlin's val x: T by project, which only reads;
//   - include of plain strings, and rootProject.name = a value;
//   - a block below, holding only its own shapes.
//
// The blocks: plugins { } with requests of core plugins by id or by
// Kotlin's accessor, and no version; repositories { } with
// mavenCentral(), google(), mavenLocal(), gradlePluginPortal(), and
// maven { url = a value }; dependencies { } with a configuration of
// Gradle's own naming, given a string, libs.x, project(':p'), or
// platform( ) of one; ext { x = a value }; java { } and application { }
// setting their own properties to a value; and buildscript { },
// pluginManagement { } and dependencyResolutionManagement { } holding
// only repositories { }. A value is a string whose templates are names,
// a number, or a name. Comments never reach the tokens.
//
// Anything else, a call on anything, a closure, a late or cross project
// block, a setter, a cast, a local, an import or apply, puts the script
// outside the list. java { } and application { } admit only their own
// property names because Groovy and Kotlin both send any other name to
// the project: java { version = '9' } sets the project's version.

// allowedData reports whether every statement of the script data, in
// dsl, is on the allowlist. A script errata cannot lex is not.
func allowedData(data []byte, dsl gradlescan.DSL) bool {
	toks, err := lexScript(data, dsl)
	return err == nil && body(toks, topShape)
}

// shape reports whether a statement has a shape the allowlist admits.
type shape func(st []ptok) bool

// body reports whether toks splits into statements that each pass ok. A
// bracket that closes none, or one left open, stands in a statement no
// shape admits, since each shape places its brackets.
func body(toks []ptok, ok shape) bool {
	for _, st := range statements(toks) {
		if !ok(st) {
			return false
		}
	}
	return true
}

// statements splits toks at line ends and ; outside brackets.
func statements(toks []ptok) [][]ptok {
	var out [][]ptok
	depth, start := 0, 0
	for i, t := range toks {
		depth += t.bracket()
		if depth == 0 && t.endsLine() {
			out = appendStatement(out, toks[start:i])
			start = i + 1
		}
	}
	return appendStatement(out, toks[start:])
}

// appendStatement appends st unless it is empty.
func appendStatement(out [][]ptok, st []ptok) [][]ptok {
	if len(st) == 0 {
		return out
	}
	return append(out, st)
}

// pat reports whether a token fits one place of a shape.
type pat func(t ptok) bool

// seq reports whether st is one token for each of ps, in order, each
// fitting its pat.
func seq(st []ptok, ps ...pat) bool {
	if len(st) != len(ps) {
		return false
	}
	for i, p := range ps {
		if !p(st[i]) {
			return false
		}
	}
	return true
}

// word is the pat of the name n, and op that of the operator o.
func word(n string) pat { return func(t ptok) bool { return isWord(t, n) } }
func op(o string) pat   { return func(t ptok) bool { return t.is(o) } }

// nameIn is the pat of a name in names, or of any name for names nil.
func nameIn(names map[string]bool) pat {
	return func(t ptok) bool { return t.kind == ptName && (names == nil || names[t.text]) }
}

// topProps are the properties of the project a script may set at the top.
var topProps = map[string]bool{"version": true, "group": true, "description": true}

// topShape admits a statement at a script's top.
func topShape(st []ptok) bool {
	return assigns(st, topProps) || extStatement(st) || kotlinVal(st) || include(st) || rootName(st) || block(st)
}

// assigns reports whether st is name = a value, for a name in props, or
// any name for props nil.
func assigns(st []ptok, props map[string]bool) bool { return seq(st, nameIn(props), op("="), value) }

// extStatement reports whether st is ext.x = a value or extra["x"] = a value.
func extStatement(st []ptok) bool {
	return seq(st, word("ext"), op("."), nameIn(nil), op("="), value) ||
		seq(st, word("extra"), op("["), ptok.plainString, op("]"), op("="), value)
}

// kotlinVal reports whether st is val x by project or val x by extra(a
// value), with a type after x or not.
func kotlinVal(st []ptok) bool {
	if len(st) < 2 || !seq(st[:2], word("val"), nameIn(nil)) {
		return false
	}
	rest := st[2:]
	if len(rest) > 2 && rest[0].is(":") {
		rest = rest[2:]
	}
	return seq(rest, word("by"), word("project")) || seq(rest, word("by"), word("extra"), op("("), value, op(")"))
}

// include reports whether st is include of plain strings, with
// parentheses or Groovy's command form.
func include(st []ptok) bool {
	if len(st) < 2 || !isWord(st[0], "include") {
		return false
	}
	args := st[1:]
	if inner, ok := parens(args); ok {
		args = inner
	}
	return commaList(args, ptok.plainString)
}

// parens is what v holds between a ( it starts with and a ) it ends with.
func parens(v []ptok) ([]ptok, bool) {
	if len(v) < 2 || !v[0].is("(") || !v[len(v)-1].is(")") {
		return nil, false
	}
	return v[1 : len(v)-1], true
}

// commaList reports whether v is one or more tokens that fit p, a comma
// between each two.
func commaList(v []ptok, p pat) bool {
	for i, t := range v {
		if i%2 == 0 && !p(t) || i%2 == 1 && !t.is(",") {
			return false
		}
	}
	return len(v)%2 == 1
}

// rootName reports whether st is rootProject.name = a value.
func rootName(st []ptok) bool {
	return seq(st, word("rootProject"), op("."), word("name"), op("="), value)
}

// braces is what st holds in the braces of a block named by head: name {
// }, its last token the }.
func braces(st []ptok, head pat) ([]ptok, bool) {
	if len(st) < 3 || !head(st[0]) || !st[1].is("{") || !st[len(st)-1].is("}") {
		return nil, false
	}
	return st[2 : len(st)-1], true
}

// block reports whether st is a block of the list, name { }, holding only
// the shapes the block admits.
func block(st []ptok) bool {
	inner, ok := braces(st, nameIn(nil))
	if !ok {
		return false
	}
	shape := blockShape(st[0].text)
	return shape != nil && body(inner, shape)
}

// javaProps and applicationProps are the properties of the java { } and
// application { } extensions the list admits a set of.
var (
	javaProps        = map[string]bool{"sourceCompatibility": true, "targetCompatibility": true}
	applicationProps = map[string]bool{"mainClass": true, "applicationName": true}
)

// blockShape is what the block name admits, nil for a block off the list.
func blockShape(name string) shape {
	switch name {
	case "plugins":
		return request
	case "repositories":
		return repository
	case "dependencies":
		return dependency
	case "ext":
		return func(st []ptok) bool { return assigns(st, nil) }
	case "java":
		return func(st []ptok) bool { return assigns(st, javaProps) }
	case "application":
		return func(st []ptok) bool { return assigns(st, applicationProps) }
	case "buildscript", "pluginManagement", "dependencyResolutionManagement":
		return repositoriesBlock
	}
	return nil
}

// repositoriesBlock reports whether st is a repositories { } block.
func repositoriesBlock(st []ptok) bool { return isWord(st[0], "repositories") && block(st) }

// request reports whether st requests a core plugin: id 'x', id("x"), or
// Kotlin's accessor, `java-library`.
func request(st []ptok) bool {
	return seq(st, nameIn(coreIDs)) || seq(st, word("id"), corePlugin) || seq(st, word("id"), op("("), corePlugin, op(")"))
}

// repositoryCalls are the repositories the list admits by a bare call.
var repositoryCalls = map[string]bool{"mavenCentral": true, "google": true, "mavenLocal": true, "gradlePluginPortal": true}

// repository reports whether st declares a repository of the list:
// mavenCentral() or one of its like, with ( ) or without, or
// maven { url = v }.
func repository(st []ptok) bool {
	if inner, ok := braces(st, word("maven")); ok {
		return body(inner, url)
	}
	call := nameIn(repositoryCalls)
	return seq(st, call) || seq(st, call, op("("), op(")"))
}

// url reports whether st is url = v, Groovy's url v, or Kotlin's
// url = uri(v).
func url(st []ptok) bool {
	return seq(st, word("url"), value) || seq(st, word("url"), op("="), value) ||
		seq(st, word("url"), op("="), word("uri"), op("("), value, op(")"))
}

// configurations are the names of Gradle's own configurations that take
// dependencies; a configuration of the list is one, or one with a source
// set's name before it, testImplementation.
var configurations = []string{"implementation", "api", "compileOnly", "runtimeOnly", "annotationProcessor"}

// configuration reports whether n names a configuration of the list. No
// method of Project ends so, where a name off the list, setVersion,
// reaches the project from dependencies { }.
func configuration(t ptok) bool {
	for _, c := range configurations {
		if t.kind == ptName && (t.text == c || strings.HasSuffix(t.text, strings.ToUpper(c[:1])+c[1:])) {
			return true
		}
	}
	return false
}

// dependency reports whether st declares a dependency of the list:
// conf(v), or Groovy's conf v.
func dependency(st []ptok) bool {
	if len(st) < 2 || !configuration(st[0]) {
		return false
	}
	if inner, ok := parens(st[1:]); ok {
		return notation(inner)
	}
	return notation(st[1:])
}

// platforms are the calls that wrap a notation as a platform.
var platforms = map[string]bool{"platform": true, "enforcedPlatform": true}

// notation reports whether v is a notation of the list: a string, a
// catalog entry libs.x, project(':p'), or platform( ) of one.
func notation(v []ptok) bool {
	switch {
	case len(v) == 0:
		return false
	case isWord(v[0], "libs"):
		return catalogEntry(v)
	case nameIn(platforms)(v[0]):
		inner, ok := parens(v[1:])
		return ok && notation(inner)
	}
	return seq(v, templated) || seq(v, word("project"), op("("), ptok.plainString, op(")"))
}

// templated reports whether t is a string whose templates are names.
func templated(t ptok) bool { return t.kind == ptString && templateNames(t.text) }

// catalogEntry reports whether v, libs and more, goes on with names after
// dots.
func catalogEntry(v []ptok) bool {
	for i := 1; i < len(v); i += 2 {
		if !v[i].is(".") || tokAt(v, i+1).kind != ptName {
			return false
		}
	}
	return len(v) > 1
}

// value reports whether t is a value of the list: a string whose
// templates are names, a number, or a name.
func value(t ptok) bool { return t.kind == ptNumber || t.kind == ptName || templated(t) }

// templateNames reports whether each template of a string's body is a
// name, $x or ${x}, which reads and runs nothing.
func templateNames(body string) bool {
	for i := 0; i < len(body); i++ {
		switch body[i] {
		case '\\':
			i++
		case '$':
			end, ok := templateName(body, i+1)
			if !ok {
				return false
			}
			i = end - 1
		}
	}
	return true
}

// templateName is where the template whose name starts at body[i] ends,
// past the } of ${x}, and whether it is a name alone.
func templateName(body string, i int) (int, bool) {
	braced := i < len(body) && body[i] == '{'
	if braced {
		i++
	}
	j := i
	for j < len(body) && nameByte(body[j], j == i) {
		j++
	}
	if !braced {
		return j, j > i && !chained(body, j)
	}
	return j + 1, j > i && j < len(body) && body[j] == '}'
}

// chained reports whether the template name ending at body[j] goes on as
// a Groovy chain, "$project.version", which reads a property of an object
// rather than a name. A dot before a digit ends the name: "$v.0".
func chained(body string, j int) bool {
	return j+1 < len(body) && body[j] == '.' && nameByte(body[j+1], true)
}

// nameByte reports whether c may stand in a name, first or not.
func nameByte(c byte, first bool) bool {
	return c == '_' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || !first && '0' <= c && c <= '9'
}

// isWord reports whether t is the name n.
func isWord(t ptok, n string) bool { return t.kind == ptName && t.text == n }

// set is names as a set, the form core.go's tables take.
func set(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

// corePlugin reports whether t is a string naming a plugin of Gradle's
// own; a template or an escape names none.
func corePlugin(t ptok) bool {
	return t.kind == ptString && coreIDs[strings.TrimPrefix(t.text, "org.gradle.")]
}
