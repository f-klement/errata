package gradle

import (
	"bytes"
	"path"
	"slices"

	"github.com/f-klement/errata/internal/extract/core/gradlescan"
	"github.com/f-klement/errata/internal/extract/core/groovylex"
	"github.com/f-klement/errata/internal/extract/core/kotlinlex"
	"github.com/f-klement/errata/internal/plugin/sent"
)

// aboveAllowed reports whether every script that can reach the script's
// project before its own is on the allowlist: the settings and build
// scripts of each directory above it, to the root, and the settings
// script of its own. Any other statement in one may set anything in the
// project, through a cross project block or code errata does not read.
// A build with a buildSrc is not: a Kotlin function there, such as
// fun Project.setUp(), is called by its bare name from any script, with
// nothing that tells it from the DSL (#402). Nor is a build below
// another's settings script: which of the two Gradle runs depends on
// the directory it starts in, which errata cannot know.
func (b *build) aboveAllowed() bool {
	if b.buildSrc() {
		return false
	}
	dirs := sent.Up(b.dir)
	for i, d := range dirs {
		if !b.dirAllowed(d) {
			return false
		}
		if b.rooted && d == b.root {
			return !slices.ContainsFunc(dirs[i+1:], b.outerSettings)
		}
	}
	return true
}

// dirAllowed reports whether the scripts of d that run before the
// script's project's own are on the allowlist: d's settings script, and
// its build script when d is above the project's directory.
func (b *build) dirAllowed(d string) bool {
	for _, name := range []string{settingsGroovy, settingsKotlin, buildGroovy, buildKotlin} {
		f, ok := b.files.File(path.Join(d, name))
		if ok && (d != b.dir || kindOf(name) == settingsScript) && !allowedData(f.Data, gradlescan.DSLOf(name)) {
			return false
		}
	}
	return true
}

// outerSettings reports whether d, above the root, holds a settings
// script of another build: any but that of the build whose buildSrc the
// root is.
func (b *build) outerSettings(d string) bool {
	return b.hasSettings(d) && (path.Base(b.root) != "buildSrc" || d != path.Dir(b.root))
}

// hasSettings reports whether d holds a settings script.
func (b *build) hasSettings(d string) bool {
	return b.files.Has(path.Join(d, settingsGroovy)) || b.files.Has(path.Join(d, settingsKotlin))
}

// buildSrc reports whether the build's root, or the script's directory
// in a build with no settings script, holds a buildSrc directory, which
// Gradle 9.9.4 compiles with or without a build script of its own.
func (b *build) buildSrc() bool {
	dir := b.dir
	if b.rooted {
		dir = b.root
	}
	return b.files.Dir(path.Join(dir, "buildSrc"))
}

// lexScript is the tokens of the script data in dsl.
func lexScript(data []byte, dsl gradlescan.DSL) ([]ptok, error) {
	if dsl == gradlescan.Kotlin {
		return lexKotlin(data)
	}
	return lexGroovy(data)
}

// ptKind is what a token is, the same for both DSLs.
type ptKind uint8

const (
	ptOther ptKind = iota
	ptName
	ptNumber
	ptString
	ptOp
	ptNewline
)

// ptok is one token of a script: a name's text, an operator's, or a
// string's body. plain is whether a string holds no
// template and no escape, so its body is the name it may give.
type ptok struct {
	kind  ptKind
	text  string
	plain bool
}

// is reports whether t is the operator op.
func (t ptok) is(op string) bool { return t.kind == ptOp && t.text == op }

// plainString reports whether t is a string with no template and no
// escape, whose body is the name it may give.
func (t ptok) plainString() bool { return t.kind == ptString && t.plain }

// bracket is 1 for a bracket t opens, -1 for one it closes, else 0.
func (t ptok) bracket() int {
	switch {
	case t.is("(") || t.is("[") || t.is("{"):
		return 1
	case t.is(")") || t.is("]") || t.is("}"):
		return -1
	}
	return 0
}

// endsLine reports whether t ends a statement outside brackets: a line
// end or a ;.
func (t ptok) endsLine() bool { return t.kind == ptNewline || t.is(";") }

// stringTok is the token of a string whose body is body.
func stringTok(body []byte) ptok {
	return ptok{kind: ptString, text: string(body), plain: !bytes.ContainsAny(body, `$\`)}
}

// lexGroovy is the tokens of a Groovy script.
func lexGroovy(data []byte) ([]ptok, error) {
	lx := groovylex.New(data, groovylex.Groovy4, nil)
	var out []ptok
	for {
		t, err := lx.Next()
		if err != nil || t.Kind == groovylex.EOF {
			return out, err
		}
		out = append(out, groovyTok(data, t))
	}
}

// groovyTok is t as a ptok.
func groovyTok(data []byte, t groovylex.Token) ptok {
	switch t.Kind {
	case groovylex.Newline:
		return ptok{kind: ptNewline}
	case groovylex.Name:
		return ptok{kind: ptName, text: string(t.Text(data))}
	case groovylex.Number:
		return ptok{kind: ptNumber}
	case groovylex.String:
		return stringTok(t.Body(data))
	case groovylex.Op:
		return ptok{kind: ptOp, text: t.Op}
	case groovylex.At:
		return ptok{kind: ptOp, text: "@"}
	default:
		return ptok{}
	}
}

// lexKotlin is the tokens of a Kotlin script, in which 'q' is a
// character and no name.
func lexKotlin(data []byte) ([]ptok, error) {
	lx := kotlinlex.New(data, nil)
	var out []ptok
	for {
		t, err := lx.Next()
		if err != nil || t.Kind == kotlinlex.EOF {
			return out, err
		}
		out = append(out, kotlinTok(data, t))
	}
}

// kotlinTok is t as a ptok, a name in backticks without them.
func kotlinTok(data []byte, t kotlinlex.Token) ptok {
	switch t.Kind {
	case kotlinlex.Newline:
		return ptok{kind: ptNewline}
	case kotlinlex.Name:
		return ptok{kind: ptName, text: string(bytes.Trim(t.Text(data), "`"))}
	case kotlinlex.Number:
		return ptok{kind: ptNumber}
	case kotlinlex.String:
		return stringTok(t.Body(data))
	case kotlinlex.Op:
		return ptok{kind: ptOp, text: t.Op}
	case kotlinlex.At:
		return ptok{kind: ptOp, text: "@"}
	default:
		return ptok{}
	}
}

// tokAt is toks[i], none past either end.
func tokAt(toks []ptok, i int) ptok {
	if i < 0 || i >= len(toks) {
		return ptok{}
	}
	return toks[i]
}
