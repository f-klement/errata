package gradle

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/extract/core/gradlescan"
)

// scope is where a declaration stands, which decides what a reference in
// it may read.
type scope uint8

const (
	// scopeTop is a build script's body outside any block, where the
	// script, then the project, is what a name reaches.
	scopeTop scope = iota
	// scopeDeps is dependencies { } and its constraints { } at the top,
	// where a name reaches the handler's properties, then the project's.
	scopeDeps
	// scopeBlock is any other block, ext { } too, or a dotted path: its
	// object may hold a property of the same name, which Groovy's closures
	// read first, so a name there is not literal.
	scopeBlock
	// scopePlugins is a plugins { } block, which Gradle compiles apart from
	// the rest of the script: it reads no name.
	scopePlugins
	// scopeOther is a settings script, or a script another applies with
	// apply from:, whose project is the one that applies it. Neither reads
	// a project's properties.
	scopeOther
)

// settable are the Project properties a gradle.properties key sets.
var settable = []string{"version", "group"}

// resolver reads the value of an expression as Gradle would at the point
// the scan has reached: a literal; a template whose parts it reads; a name
// alone, which reads an ext property the script set, the version or the
// group it set, or gradle.properties. Anything else is not literal.
type resolver struct {
	b         *build
	dsl       gradlescan.DSL
	file      string
	data      []byte
	kind      scriptKind
	byProject map[string]bool // Kotlin's val x by project
	ext       map[string]val
	project   map[string]val // the version and the group the script set
	// outside is whether the script, or one that can reach its project,
	// holds a statement off the allowlist: then none of its values is
	// literal, and no reference is read.
	outside bool
}

// scriptKind is what a script is to Gradle.
type scriptKind uint8

const (
	buildScript    scriptKind = iota // build.gradle, build.gradle.kts
	settingsScript                   // settings.gradle, settings.gradle.kts
	appliedScript                    // any other, applied by another
)

// newResolver is the resolver of the script file in b.
func newResolver(b *build, file string, data []byte, kind scriptKind) *resolver {
	return &resolver{b: b, dsl: gradlescan.DSLOf(file), file: file, data: data, kind: kind,
		byProject: map[string]bool{},
		ext:       map[string]val{}, project: map[string]val{}}
}

// scopeOf is where d stands, by the blocks it is in.
func (r *resolver) scopeOf(d gradlescan.Decl) scope {
	encl := enclosing(d)
	switch {
	case r.kind != buildScript:
		return scopeOther
	case d.Kind == gradlescan.Plugin:
		return scopePlugins
	case len(encl) == 0 || r.extDotted(d):
		return scopeTop
	case slices.Equal(encl, []string{"dependencies"}) || slices.Equal(encl, []string{"dependencies", "constraints"}):
		return scopeDeps
	}
	return scopeBlock
}

// extDotted reports whether d sets an ext property as ext.x = v at the
// top, which the scan gives the path of ext { x = v }: the text before
// its value is ext.x =. In ext { } a name reads the ext object first.
// No other statement on the allowlist puts that text before a value.
func (r *resolver) extDotted(d gradlescan.Decl) bool {
	if d.Value == nil {
		return false
	}
	before := strings.TrimSuffix(strings.TrimRight(string(r.data[:d.Value.Start]), " \t"), "=")
	return strings.HasSuffix(strings.TrimRight(before, " \t"), "ext."+d.Path[len(d.Path)-1])
}

// enclosing is the blocks d is in: the names before its own, or for a
// dependency and a plugin request its whole path.
func enclosing(d gradlescan.Decl) []string {
	if d.Kind == gradlescan.Dependency || d.Kind == gradlescan.Plugin || len(d.Path) == 0 {
		return d.Path
	}
	return d.Path[:len(d.Path)-1]
}

// written is e as the file writes it, not literal.
func (r *resolver) written(e *gradlescan.Expr) val {
	return val{s: e.Text(r.data), file: r.file, line: e.Line}
}

// value is what e reads in sc.
func (r *resolver) value(e *gradlescan.Expr, sc scope) val {
	switch {
	case e == nil:
		return val{}
	case e.Kind == gradlescan.Literal:
		return val{s: e.Value, lit: e.Lit != gradlescan.LitNull, file: r.file, line: e.Line}
	case e.Kind == gradlescan.Template:
		return r.template(e, sc)
	}
	if v, ok := r.ref(e, sc); ok {
		return v
	}
	return r.written(e)
}

// setting is the value e sets at path in sc. java { }'s compatibility
// is a JavaVersion, which Gradle prints in its own spelling whatever the
// script writes: '8' prints 1.8. So it is literal only in Groovy, where
// a string or a number sets it, and in that spelling.
func (r *resolver) setting(path []string, e *gradlescan.Expr, sc scope) val {
	v := r.value(e, sc)
	if javaVersions[strings.Join(path, ".")] && (r.dsl != gradlescan.Groovy || !javaSpelling.MatchString(v.s)) {
		v.lit = false
	}
	return v
}

// javaVersions are the paths that set a JavaVersion.
var javaVersions = map[string]bool{"java.sourceCompatibility": true, "java.targetCompatibility": true}

// javaSpelling is a JavaVersion as Gradle 9.9.4 prints it: 1.1 to 1.8,
// or 9 to 32. It prints any later version as 32.
var javaSpelling = regexp.MustCompile(`^(1\.[1-8]|9|[12][0-9]|3[0-2])$`)

// template is the text of a template, each part read in sc. A template
// that is one reference alone is where that reference's value is written;
// any other is where the template is.
func (r *resolver) template(e *gradlescan.Expr, sc scope) val {
	var b strings.Builder
	for _, p := range e.Parts {
		if p.Code == nil {
			b.WriteString(p.Text)
			continue
		}
		v := r.value(p.Code, sc)
		if !v.lit {
			return r.written(e)
		}
		if len(e.Parts) == 1 {
			return v
		}
		b.WriteString(v.s)
	}
	return val{s: b.String(), lit: true, file: r.file, line: e.Line}
}

// ref is what the reference e reads in sc, false when errata cannot vouch
// for it. A script on the allowlist reads a name alone, as a value or a
// template's part, and no other reference, so errata reads names alone;
// a script off the list reads none.
func (r *resolver) ref(e *gradlescan.Expr, sc scope) (val, bool) {
	ref, ok := gradlescan.RefOf(e)
	if !ok || r.outside {
		return val{}, false
	}
	return r.name(ref.Name, sc)
}

// name is what a name alone reads in sc: Kotlin's by project, or in
// Groovy at the top and in dependencies { } a project property. A Groovy
// name that starts with a capital may name a class, of Groovy's default
// imports or of buildSrc, which Groovy finds before any property.
func (r *resolver) name(n string, sc scope) (val, bool) {
	switch {
	case r.byProject[n] && sc != scopeOther:
		return r.property(n)
	case r.dsl == gradlescan.Groovy && sc <= scopeDeps && !capital(n) && (sc != scopeDeps || !depsOwn(n)):
		return r.property(n)
	}
	return val{}, false
}

// depsOwn reports whether dependencies { }, a Groovy closure, answers
// the name n before gradle.properties: a property of the closure
// (closureNames), it, the closure's parameter, which Gradle passes as the
// handler, or ext, the handler's own extension.
func depsOwn(n string) bool { return closureNames[n] || n == "it" || n == "ext" }

// groovyNames are the names core.sh's metaclass listing misses, which a
// bare Groovy name finds before gradle.properties: this and super, which
// Groovy reads as the script's object, metaClass, which every Groovy
// object answers outside its metaclass's property list, the primitive
// types, which Groovy reads as their classes (int prints int), and the
// keywords the lexer passes as names, which Groovy refuses. Gradle 9.9.4
// read gradle.properties for the contextual words (as, in, var, record,
// trait, yield, sealed, permits, non) and for it and delegate, so they
// are not listed.
var groovyNames = set(
	"this", "super", "metaClass",
	"boolean", "byte", "char", "double", "float", "int", "long", "short", "void",
	"abstract", "assert", "break", "case", "catch", "const", "continue", "def", "default", "else",
	"enum", "extends", "final", "finally", "for", "goto", "if", "implements", "import", "instanceof",
	"interface", "native", "new", "package", "private", "protected", "public", "return", "static",
	"strictfp", "switch", "synchronized", "threadsafe", "throw", "throws", "transient", "try",
	"volatile", "while",
)

// capital reports whether the name n starts with an upper case letter.
func capital(n string) bool {
	c, _ := utf8.DecodeRuneInString(n)
	return unicode.IsUpper(c)
}

// property is the project property n, as a name finds it: the version
// or the group the script set, else gradle.properties'; nothing for a
// name Gradle's own objects hold (beanNames), which the lookup finds
// before an ext property; else an ext property the script set, else
// gradle.properties' (g-ref-order in core/gradlescan's oracle corpus).
func (r *resolver) property(n string) (val, bool) {
	if slices.Contains(settable, n) {
		if v, ok := r.project[n]; ok {
			return v, true
		}
		return r.b.property(n)
	}
	if beanNames[n] || groovyNames[n] {
		return val{}, false
	}
	if v, ok := r.ext[n]; ok {
		return v, true
	}
	return r.b.property(n)
}

// check reads whether the script, or a script that can reach its
// project, holds a statement off the allowlist.
func (r *resolver) check() {
	r.outside = !allowedData(r.data, r.dsl) || !r.b.aboveAllowed()
}
