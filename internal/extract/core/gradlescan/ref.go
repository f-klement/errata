package gradlescan

import "strings"

// RefKind is what a reference reads.
type RefKind uint8

// The kinds of reference.
const (
	// RefCatalog reads the version catalog libs: Name is the accessor after
	// libs, such as versions.guava, guava, bundles.x or plugins.y.
	RefCatalog RefKind = iota + 1
	// RefProperty reads the project property Name: property("x"),
	// findProperty("x") and project.property("x"). Gradle looks in the ext
	// properties first, so an ext property the script set wins over a
	// Gradle property of the same name (g-ref-order in the oracle corpus).
	RefProperty
	// RefExt reads the ext property Name: ext.x, ext["x"], extra["x"],
	// ext.get("x"), each also after project.; Root for rootProject.ext.
	RefExt
	// RefProject reads Name as a property of the project, Groovy's
	// project.x: an ext property, or a project property.
	RefProject
	// RefName reads a name alone, which a local, an ext property or a
	// project property may declare: Groovy's bare name and Kotlin's val, a
	// by project delegate among them.
	RefName
	// RefGradleProperty reads the Gradle property Name alone:
	// providers.gradleProperty("x"). Gradle properties come from -P,
	// -Dorg.gradle.project.x, ORG_GRADLE_PROJECT_x and the gradle.properties
	// of the Gradle user home, the build root and the Gradle installation,
	// never from an ext property the script set (g-ref-gradle-property-ext).
	RefGradleProperty
)

// Ref is a reference an expression makes.
type Ref struct {
	Kind RefKind
	Name string
	Root bool
	// Provider is whether the expression is a provider, and
	// not the value it holds: a catalog accessor, or
	// providers.gradleProperty("x"), with no .get(), .orNull or
	// .getOrNull() after it. Gradle takes the provider where a dependency,
	// a plugin request or a property's set() wants one, such as
	// implementation(libs.guava), but a template writes the provider's own
	// text, provider(?), and not the value: "${libs.versions.x}" is not
	// the version.
	Provider bool
}

// RefOf is the reference e is, and false for any expression that is not
// one: a chain of one of the forms RefKind names, with a provider's .get()
// or Kotlin's .orNull after it or not, as Provider says.
func RefOf(e *Expr) (Ref, bool) {
	if e == nil || e.Kind != Chain {
		return Ref{}, false
	}
	steps := unwrapGet(e.Steps)
	if len(steps) == 0 || steps[0].Kind != StepName {
		return Ref{}, false
	}
	read, ok := byHead[steps[0].Name]
	if !ok {
		read = bareRef
	}
	r, ok := read(steps)
	r.Provider = r.Provider && len(steps) == len(e.Steps)
	return r, ok
}

// byHead are the readers of a reference by the name it starts with.
var byHead = map[string]func([]Step) (Ref, bool){
	"libs":        libsRef,
	"providers":   providerRef,
	"rootProject": rootRef,
	"project":     projectRef,
}

// libsRef is the catalog reference libs and the steps after it make, a
// provider.
func libsRef(steps []Step) (Ref, bool) {
	r, ok := catalogRef(steps[1:])
	r.Provider = true
	return r, ok
}

// bareRef is the reference of a chain with no head byHead names:
// property("x"), an ext property, or a name alone.
func bareRef(steps []Step) (Ref, bool) {
	if r, ok := firstRef(steps, propertyRef, extRef); ok {
		return r, true
	}
	if len(steps) == 1 {
		return Ref{Kind: RefName, Name: steps[0].Name}, true
	}
	return Ref{}, false
}

// firstRef is the reference the first of reads that reads steps makes.
func firstRef(steps []Step, reads ...func([]Step) (Ref, bool)) (Ref, bool) {
	for _, read := range reads {
		if r, ok := read(steps); ok {
			return r, true
		}
	}
	return Ref{}, false
}

// providerRef is the Gradle property providers.gradleProperty("x")
// reads.
func providerRef(steps []Step) (Ref, bool) {
	if len(steps) != 3 || !isName(steps[1], "gradleProperty") {
		return Ref{}, false
	}
	key, ok := stringArg(steps[2])
	return Ref{Kind: RefGradleProperty, Name: key, Provider: true}, ok
}

// rootRef is the ext property of the root project rootProject.ext.x reads.
func rootRef(steps []Step) (Ref, bool) {
	r, ok := extRef(steps[1:])
	r.Root = true
	return r, ok
}

// projectRef is the reference project. and what follows make: a project
// property, an ext property, or project.x, which reads either. project
// alone is a name.
func projectRef(steps []Step) (Ref, bool) {
	rest := steps[1:]
	if len(rest) == 0 {
		return bareRef(steps)
	}
	if r, ok := firstRef(rest, propertyRef, extRef); ok {
		return r, true
	}
	if len(rest) == 1 && rest[0].Kind == StepName {
		return Ref{Kind: RefProject, Name: rest[0].Name}, true
	}
	return Ref{}, false
}

// unwrapGet is steps without a provider's read after them: .get(),
// .orNull and .getOrNull().
func unwrapGet(steps []Step) []Step {
	for _, read := range []string{"get", "getOrNull"} {
		if trimmed := trimCall(steps, read); len(trimmed) > 0 && len(trimmed) < len(steps) {
			return trimmed
		}
	}
	if n := len(steps); n >= 2 && isName(steps[n-1], "orNull") {
		return steps[:n-1]
	}
	return steps
}

// trimCall is steps without a call of name with no arguments at their end.
func trimCall(steps []Step, name string) []Step {
	n := len(steps)
	if n >= 2 && steps[n-1].Kind == StepCall && len(steps[n-1].Args) == 0 && isName(steps[n-2], name) {
		return steps[:n-2]
	}
	return steps
}

// catalogRef is the catalog reference the steps after libs make: their
// names. The libs accessor has no findVersion or other find method
// (g-ref-catalog-find in the oracle corpus: Gradle finds no such
// method), so a call is no reference.
func catalogRef(steps []Step) (Ref, bool) {
	names, ok := stepNames(trimCall(steps, "asProvider"))
	if !ok || len(names) == 0 {
		return Ref{}, false
	}
	return Ref{Kind: RefCatalog, Name: strings.Join(names, ".")}, true
}

// stepNames is the names of steps, false when a step is no name.
func stepNames(steps []Step) ([]string, bool) {
	var names []string
	for _, s := range steps {
		if s.Kind != StepName {
			return nil, false
		}
		names = append(names, s.Name)
	}
	return names, true
}

// propertyRef is the project property property("x") or findProperty("x")
// read.
func propertyRef(steps []Step) (Ref, bool) {
	if len(steps) != 2 || nameOf(steps[0]) != "property" && nameOf(steps[0]) != "findProperty" {
		return Ref{}, false
	}
	key, ok := stringArg(steps[1])
	return Ref{Kind: RefProperty, Name: key}, ok
}

// extHeads are the names of the ext extension: Groovy's and Kotlin's.
var extHeads = map[string]bool{"ext": true, "extra": true}

// extRef is the ext property ext.x, ext["x"], ext.get("x") or Kotlin's
// extra["x"] and extra.get("x") read.
func extRef(steps []Step) (Ref, bool) {
	if len(steps) < 2 || !extHeads[nameOf(steps[0])] {
		return Ref{}, false
	}
	key, ok := extKey(steps[1:])
	return Ref{Kind: RefExt, Name: key}, ok
}

// extKey is the name of the ext property the steps after ext read.
func extKey(rest []Step) (string, bool) {
	switch {
	case len(rest) == 1 && rest[0].Kind == StepName:
		return rest[0].Name, true
	case len(rest) == 1 && rest[0].Kind == StepIndex:
		return stringArg(rest[0])
	case len(rest) == 2 && isName(rest[0], "get") && rest[1].Kind == StepCall:
		return stringArg(rest[1])
	}
	return "", false
}

// nameOf is the name s is, "" for a step that is no name.
func nameOf(s Step) string {
	if s.Kind != StepName {
		return ""
	}
	return s.Name
}

// isName reports whether s is the name n.
func isName(s Step, n string) bool { return s.Kind == StepName && s.Name == n }

// stringArg is the one literal string a call or an index passes.
func stringArg(s Step) (string, bool) {
	if s.Kind == StepName || len(s.Args) != 1 || s.Args[0].Name != "" || s.Closure {
		return "", false
	}
	v := s.Args[0].Value
	if v.Kind != Literal || v.Lit != LitString {
		return "", false
	}
	return v.Value, true
}
