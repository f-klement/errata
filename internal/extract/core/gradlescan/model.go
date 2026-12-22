// Package gradlescan reads a Gradle build script, in the Groovy DSL or the
// Kotlin DSL, into the declarations the Gradle readers ask about: literal
// assignments and Groovy's one argument command calls, the plugins {}
// block, the coordinates of dependencies {}, ext and extra properties, and
// the references a value makes to the version catalog, to a project
// property and to a name. It reads the Groovy DSL with core/groovylex in
// Groovy 4's dialect and the Kotlin DSL with core/kotlinlex, and runs
// nothing: a value the script computes is an expression of kind Other, as
// written, and a declaration that may run other than once is marked Cond.
// It imports the standard library and the two lexers alone, so a plugin
// may link it (ADR 0024).
package gradlescan

import (
	"fmt"
	"strings"
)

// MaxDepth is how deep blocks, brackets and strings may nest, core's
// limit, which a test of core holds this to.
const MaxDepth = 1000

// DSL is the language a script is written in.
type DSL uint8

// The DSLs.
const (
	Groovy DSL = iota + 1 // build.gradle, settings.gradle
	Kotlin                // build.gradle.kts, settings.gradle.kts
)

// DSLOf is the DSL a file's name says it is written in, 0 for a name that
// is neither: .gradle.kts is Kotlin, .gradle Groovy.
func DSLOf(file string) DSL {
	switch {
	case strings.HasSuffix(file, ".gradle.kts"):
		return Kotlin
	case strings.HasSuffix(file, ".gradle"):
		return Groovy
	}
	return 0
}

// Budget is charged as the lexers read, and stops the scan with its error
// once spent.
type Budget interface{ Charge(n int) error }

// Error is a refusal of the script at a line: Gradle would not compile it,
// or errata does not read it.
type Error struct {
	Line int
	Msg  string
}

func (e *Error) Error() string { return fmt.Sprintf("line %d: %s", e.Line, e.Msg) }

// DepthError is the refusal of a script nested more than MaxDepth levels
// deep, at the line that crosses the limit.
type DepthError struct{ Line int }

func (e *DepthError) Error() string {
	return fmt.Sprintf("line %d: nested more than %d levels deep, the limit", e.Line, MaxDepth)
}

// ExprKind is what an expression is.
type ExprKind uint8

// The kinds of expression.
const (
	// Other is an expression the scan does not read: an operator, a lambda,
	// a string it does not decode. Its text is the file's from Start to End.
	Other ExprKind = iota
	// Literal is a string, a decimal integer, true, false or null, with its
	// text in Value.
	Literal
	// Template is a string with templates: Parts in order.
	Template
	// Chain is a name and what follows it: names after dots, calls and
	// indexes, in Steps, such as libs.versions.guava.get() or
	// property("x").
	Chain
	// List is Groovy's [a, b], with its items in Items.
	List
	// Map is Groovy's [k: v] or the named arguments of a call, in Args.
	Map
)

// LitKind is what a literal is.
type LitKind uint8

// The kinds of literal.
const (
	LitString LitKind = iota + 1
	LitNumber
	LitBool
	LitNull
)

// Expr is one expression of a script, at its offsets and the line it
// starts on.
type Expr struct {
	Kind       ExprKind
	Start, End int
	Line       int
	Lit        LitKind
	Value      string
	Parts      []Part
	Steps      []Step
	Items      []*Expr
	Args       []Arg
}

// Text is the expression as the file writes it.
func (e *Expr) Text(data []byte) string { return string(data[e.Start:e.End]) }

// Part is a piece of a template: text, or the code of a $name or ${ }.
type Part struct {
	Text string
	Code *Expr
}

// StepKind is what a step of a chain is.
type StepKind uint8

// The kinds of step.
const (
	StepName  StepKind = iota // a name, first or after a dot
	StepCall                  // a call's arguments in ( ), or Groovy's without them
	StepIndex                 // an index's arguments in [ ]
	StepValue                 // a chain's start that is no name, such as "implementation" in "implementation"(...)
)

// Step is one step of a chain.
type Step struct {
	Kind  StepKind
	Name  string
	Args  []Arg
	Value *Expr
	// Closure is whether a call passes a closure or a lambda after its
	// arguments, which the scan does not read in an expression.
	Closure bool
}

// Arg is one argument of a call, an index or a map: Name for a named one,
// "" for one by position.
type Arg struct {
	Name  string
	Value *Expr
}

// DeclKind is what a declaration is.
type DeclKind uint8

// The kinds of declaration.
const (
	// Assign sets the property at Path to Value: a = v, a.set(v), ext.x = v,
	// extra["x"] = v, ext.set("x", v) and val x by extra(v).
	Assign DeclKind = iota + 1
	// Call calls the method at Path with Args, outside dependencies {} and
	// plugins {}: minSdkVersion 24, apply(from = "x"). Command says whether
	// Groovy's form without parentheses wrote it.
	Call
	// Dependency declares Value, a notation, in the configuration Conf.
	Dependency
	// Plugin requests the plugin Value names, by Via, with Version and
	// Apply.
	Plugin
	// Local declares the name at the end of Path in the block before it: a
	// Groovy def or a typed local, a Kotlin val or var.
	Local
	// ByProject declares the Kotlin name at the end of Path as a delegate of
	// the project property of that name: val x: String by project.
	ByProject
	// Block opens a block at Path.
	Block
)

// Decl is one declaration of a script, at the line its first token is on.
type Decl struct {
	Kind DeclKind
	// Path is the blocks around the declaration, then its own name: a
	// property's or a method's names, an ext property as ext and its name,
	// also when buildscript { } sets it, which sets the project's.
	Path  []string
	Line  int
	Value *Expr
	Args  []Arg
	// Conf is a dependency's configuration.
	Conf string
	// Rich is the calls of a dependency's version { } block: strictly,
	// require, prefer, reject and rejectAll, with their arguments.
	Rich []Arg
	// Version and Apply are a plugin's version and apply, nil when the
	// request leaves them out.
	Version, Apply *Expr
	// Via is how a plugin is named: id, kotlin, alias or accessor.
	Via string
	// Cond is whether the declaration may run other than once, when Gradle
	// configures the project: under if, a loop, a try, or a block Gradle
	// runs later, for each of many or never.
	Cond bool
	// Command is whether a Call is Groovy's form without parentheses.
	Command bool
}
