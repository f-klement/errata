// Package gradle is the Gradle extractor plugin, errata-ext-gradle. It
// provides one kind, gradle, which reads a Gradle build or settings script,
// in the Groovy DSL or the Kotlin DSL, or a version catalog: the version a
// dependency or a plugin is declared with, selected by its group and name
// or its id, an ext property, a property of gradle.properties, or the value
// of any assignment, such as android.defaultConfig.minSdk.
//
// It reads a script with core/gradlescan and runs nothing. A value is
// literal only when every statement of the script, and of each script
// that can reach its project, has a shape on the allowlist (allow.go):
// then a literal is literal, and a name alone, a bare Groovy name or
// Kotlin's by project, reads what the script set before or the project's
// and the root's gradle.properties, unless Gradle finds it first: on its
// own objects (core.go's beanNames), as a class, or in ext { }. Anything
// else is not literal, and any value of a script off the list is not
// literal.
//
// It speaks plugin protocol 8 (docs/plugin-protocol.md): each entry's
// description searches the settings scripts, gradle.properties, the
// catalog and the build scripts from the script's directory up, and the
// buildSrc directories, and the nearest settings script marks the root
// of the build. It reads only the bytes a request carries.
// It opens no file, starts no program and uses no network: the depguard
// rule plugin-is-offline in .golangci.yml holds the package to an allow
// list of imports that do none of these.
package gradle

import (
	"io"
	"time"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "gradle"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-gradle/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "path", Type: wire.TypeString, Required: true},
	{Name: "where", Type: wire.TypeMap},
}

// Main answers the one request in stdin on stdout, as the plugin's main
// does, and returns the status to exit with (serve.Kind.Main).
func Main(stdin io.Reader, stdout, stderr io.Writer) int { return served().Main(stdin, stdout, stderr) }

// Respond reads one request and returns the reply to write
// (serve.Kind.Respond).
func Respond(request []byte) ([]byte, error) { return served().Respond(request) }

// served is the plugin as package serve answers for it, at Version. It
// speaks protocol 8 alone: protocol 1 sends only the file an entry lists,
// which cannot show that a gradle.properties or a catalog is not there,
// and below 8 a request cannot say that buildSrc is a directory.
func served() serve.Kind[spec] {
	return serve.Kind[spec]{Name: Name, Version: Version, Speaks: []int{wire.Protocol8}, Where: wire.WhereFile, Fields: fields,
		Parse: parseSpec, Written: spec.written, Description: describe, Extract: extract}
}

// describe is the description of an entry: every entry may return a value
// marked not literal, and searches the files a reference reads.
func describe(spec) wire.Description {
	return wire.Description{Label: Name, NotLiteral: true, Searches: []wire.Search{{Names: searched, Up: true, Dirs: []string{"buildSrc"}}}}
}

// searched are the files a script's references read, in each directory
// from the script's up to the root: the settings scripts, the nearest of
// which marks the root of the build, gradle.properties, the default
// catalog, which Gradle reads at the root alone, and the build scripts,
// whose allprojects { } and subprojects { } set in the projects below
// them (parents). The search's dirs name buildSrc, whose code every
// script may run (build.buildSrc).
var searched = []string{settingsGroovy, settingsKotlin, propertiesFile, catalogFile, buildGroovy, buildKotlin}

// The files the searches name.
const (
	settingsGroovy = "settings.gradle"
	settingsKotlin = "settings.gradle.kts"
	buildGroovy    = "build.gradle"
	buildKotlin    = "build.gradle.kts"
	propertiesFile = "gradle.properties"
	catalogFile    = "gradle/libs.versions.toml"
)

// extract replies to an extract request with the values the spec selects
// in its file, the first the request carries, the others being the files
// the search found; with an error when a file cannot be read as Gradle
// reads it, or not within deadline; and with no value, saying why, when
// nothing matches.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	if len(req.Files) == 0 {
		return wire.ExtractReply{Values: []wire.Value{}}
	}
	expired := time.NewTimer(deadline)
	defer expired.Stop()
	got, err := serve.Within(expired.C, func() ([]wire.Value, error) { return s.read(req) },
		func() error { return serve.Late(req.Files[0].Path, deadline) })
	return serve.Reply(got, err, req.Files[:1], func() string { return s.nothing(req.Files[0].Path) })
}

// deadline is how long the plugin reads one extract request's files
// before it refuses them: below wire.ExtractTimeout, errata's 30 s for an
// extract, so the plugin still answers with an error that names the file
// before errata kills it. Tests set it shorter.
var deadline = 20 * time.Second
