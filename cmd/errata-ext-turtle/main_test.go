package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// plug is the plugin under test, built once for the tests as its release
// builds it (plugintest).
var plug = &plugintest.Plugin{Name: "turtle", Config: config}

func TestMain(m *testing.M) { plug.Main(m) }

// What the plugin links is held to the offline set and the rows of
// testdata/beyond-offline.txt (plugintest.Plugin.HoldOffline).
func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }

// config holds one rule: the ontology's owl:versionInfo agrees with the
// package's version.
const config = `checks:
  - id: ontology-version
    reason: the ontology states the version the package releases
    scope: repo
    extract:
      ontology: {turtle: {file: ontology/core.ttl, subject: 'ex:Core', predicate: 'owl:versionInfo'}}
      release: {yaml: {file: package.yaml, path: version}}
    agree: [ontology, release]
`

const coreTTL = `@prefix ex: <http://example.org/> .
@prefix owl: <http://www.w3.org/2002/07/owl#> .

ex:Core a owl:Ontology ;
    owl:versionInfo "1.4.0" .
`

// errata runs the built plugin from the lock's pin in a repository, through
// its host, and the rule's verdict follows the literal: it holds when the
// ontology's version is the package's, and fails naming the literal's file
// and line when it is not. Planted breaks: Version left at its default,
// which the lock's 0.1.0 refused; value placing a literal at its
// subject's line, which named line 4.
func TestErrataRunsThePluginFromItsPin(t *testing.T) {
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"ontology/core.ttl": coreTTL, "package.yaml": "version: 1.4.0\n"}))
	if code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	code, out = plug.Check(t, plug.Repo(t, map[string]string{"ontology/core.ttl": coreTTL, "package.yaml": "version: 1.5.0\n"}))
	if code != cli.ExitErrata || !strings.Contains(out, "ontology/core.ttl:5") || !strings.Contains(out, "1.4.0") {
		t.Fatalf("exit %d, want 1 naming ontology/core.ttl:5 and 1.4.0:\n%s", code, out)
	}
}

// graphChecks holds the ticket's other two assertions: every class a SHACL
// shape targets is declared in the ontology, and the prefix ex: names one
// namespace in every file of the set.
const graphChecks = `checks:
  - id: targets-declared
    reason: a shape targets only classes the ontology declares
    scope: repo
    extract:
      targets: {turtle: {files: ['shapes/*.ttl'], predicate: 'sh:targetClass'}}
      classes: {turtle: {files: ['ontology/*.ttl'], predicate: 'a', object: 'owl:Class'}}
    assert: targets.all(c, c in classes)
  - id: one-namespace
    reason: ex names the same namespace in every file
    scope: repo
    extract:
      ex: {turtle: {files: ['ontology/*.ttl', 'shapes/*.ttl'], prefix: ex}}
    assert: ex.all(n, n == ex[0])
`

const classesTTL = `@prefix ex: <http://example.org/> .
@prefix owl: <http://www.w3.org/2002/07/owl#> .

ex:Person a owl:Class .
ex:Org a owl:Class .
ex:alice a ex:Person .
ex:Team a ex:Unit .
`

const shapesTTL = `@prefix ex: <http://example.org/> .
@prefix sh: <http://www.w3.org/ns/shacl#> .

ex:PersonShape a sh:NodeShape ; sh:targetClass ex:Person .
ex:OrgShape a sh:NodeShape ;
    sh:targetClass ex:Org .
`

// errata holds a shapes graph to its ontology through the built plugin:
// both checks hold on agreeing files; a shape that targets a class the
// ontology does not declare fails the first, naming the target's line,
// though the ontology types it as an instance; and a shapes file
// that binds ex: to another namespace fails the second, naming its line,
// with no rule unknown.
// Planted breaks: triple reading the subjects for a predicate alone, which
// passed the undeclared target; subjectOf ignoring the object, which
// passed it too; read reading triples after a prefix spec, which made the
// second check unknown.
func TestErrataHoldsShapesToTheOntology(t *testing.T) {
	repo := func(shapes string) string {
		return plug.Repo(t, map[string]string{"errata.yaml": graphChecks, "ontology/classes.ttl": classesTTL, "shapes/s.ttl": shapes})
	}
	if code, out := plug.Check(t, repo(shapesTTL)); code != cli.ExitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	undeclared := strings.Replace(shapesTTL, "sh:targetClass ex:Org .", "sh:targetClass ex:Team .", 1)
	code, out := plug.Check(t, repo(undeclared))
	if code != cli.ExitErrata || !strings.Contains(out, "targets-declared") || !strings.Contains(out, "shapes/s.ttl:6") || strings.Contains(out, "one-namespace") {
		t.Fatalf("an undeclared target: exit %d, want 1 failing targets-declared alone, naming shapes/s.ttl:6:\n%s", code, out)
	}
	rebound := strings.Replace(shapesTTL, "<http://example.org/>", "<http://example.org/v2/>", 1)
	code, out = plug.Check(t, repo(rebound))
	if code != cli.ExitErrata || !strings.Contains(out, "one-namespace") || !strings.Contains(out, `ex[1] = "http://example.org/v2/" at shapes/s.ttl:1`) || !strings.Contains(out, " 0 unknown") {
		t.Fatalf("ex: bound to another namespace: exit %d, want 1 failing one-namespace, naming shapes/s.ttl:1:\n%s", code, out)
	}
}

// An ontology that writes an anonymous class, as OWL writes a union, gives
// a blank node among the classes, not literal: targets-declared is then
// unknown, naming the node's line, rather than holding over classes that
// leave it out, and skip_not_literal leaves it out, so the rule holds over
// the declared IRIs. Planted break: subjectOf dropping a blank subject
// when the spec names an object, which held with no unknown.
func TestAnAnonymousClassIsNotLiteral(t *testing.T) {
	anonymous := classesTTL + "ex:Pet owl:equivalentClass [ a owl:Class ;\n    owl:unionOf ( ex:Person ex:Org ) ] .\n"
	repo := func(checks string) string {
		return plug.Repo(t, map[string]string{"errata.yaml": checks, "ontology/classes.ttl": anonymous, "shapes/s.ttl": shapesTTL})
	}
	code, out := plug.Check(t, repo(graphChecks))
	if code != cli.ExitErrata || !strings.Contains(out, "UNKNOWN targets-declared") || !strings.Contains(out, `"[]" at ontology/classes.ttl:8`) {
		t.Fatalf("exit %d, want 1 with targets-declared unknown, naming ontology/classes.ttl:8:\n%s", code, out)
	}
	skip := strings.Replace(graphChecks, "    assert: targets.all(c, c in classes)", "    skip_not_literal: [classes]\n    assert: targets.all(c, c in classes)", 1)
	if code, out := plug.Check(t, repo(skip)); code != cli.ExitOK {
		t.Fatalf("with skip_not_literal: exit %d, want 0:\n%s", code, out)
	}
}

// A file that does not parse, and a relative IRI the file gives no base
// for where it could be the subject, make the rule unknown with the
// plugin's message naming the file and the line. Planted breaks: statement
// passing a missing .; objectOf passing a relative subject.
func TestWhatTheReaderCannotReadMakesTheRuleUnknown(t *testing.T) {
	for ttl, want := range map[string]string{
		strings.TrimSuffix(coreTTL, " .\n") + "\n":   "ontology/core.ttl:6: expected a . to end the statement, found the end of the file",
		coreTTL + "<> owl:versionInfo \"1.4.0\" .\n": "ontology/core.ttl:6: <> is a relative IRI, and the file gives no absolute base to resolve it against",
	} {
		code, out := plug.Check(t, plug.Repo(t, map[string]string{"ontology/core.ttl": ttl, "package.yaml": "version: 1.4.0\n"}))
		if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, want) {
			t.Errorf("exit %d, want 1 with the rule unknown and %q:\n%s", code, want, out)
		}
	}
}

// A path outside the repository is refused: a file named with .. does not
// load, and a link that leads out makes the rule unknown, and the plugin
// is never sent the bytes. Planted break: the host's CheckSource passing
// a path with .., which loaded the config.
func TestAPathOutsideTheRepositoryIsRefused(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "core.ttl")
	plugintest.Write(t, outside, coreTTL, 0o644)
	text := strings.Replace(config, "file: ontology/core.ttl", "file: ../core.ttl", 1)
	code, out := plug.Check(t, plug.Repo(t, map[string]string{"errata.yaml": text, "package.yaml": "version: 1.4.0\n"}))
	if code != cli.ExitUsage || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a file with ..: exit %d, want 2 naming the path outside the repository:\n%s", code, out)
	}
	root := plug.Repo(t, map[string]string{"package.yaml": "version: 1.4.0\n"})
	if err := os.MkdirAll(filepath.Join(root, "ontology"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "ontology", "core.ttl")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	code, out = plug.Check(t, root)
	if code != cli.ExitErrata || !strings.Contains(out, "unknown") || !strings.Contains(out, "outside the repository") {
		t.Fatalf("a link out: exit %d, want 1 with the rule unknown, naming the path outside the repository:\n%s", code, out)
	}
}
