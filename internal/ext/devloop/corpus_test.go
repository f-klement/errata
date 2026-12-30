package devloop

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/bazel-contrib/buildtools/v10/build"

	"github.com/f-klement/errata/internal/ext/bazel"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// The readers are compared with the tools through corpora of generated
// files and what each tool made of each: skaffold diagnose --yaml-only
// for a skaffold.yaml, devspace print for a devspace.yaml, each with the
// profiles the file's first line names, and for a Tiltfile both what
// Tilt's Starlark hands each parameter of a call (testdata/oracle/tiltstub)
// and whether Tilt itself loads the file (testdata/oracle/tilt.py). The
// tools are not in the CI image, so the corpora are committed, and
// TestRegenerateOracleCorpora writes each again where its oracle runs,
// given the oracle's command:
//
//	ERRATA_DEVLOOP_SKAFFOLD="python3 testdata/oracle/skaffold.py" \
//	ERRATA_DEVLOOP_DEVSPACE="python3 testdata/oracle/devspace.py" \
//	ERRATA_DEVLOOP_TILT="tiltstub" \
//	ERRATA_DEVLOOP_TILT_REAL="python3 testdata/oracle/tilt.py" \
//	go test ./internal/ext/devloop -run TestRegenerateOracleCorpora
//
// ERRATA_DEVLOOP_TILT_REAL writes two corpora: Tilt's answers for the
// generated Tiltfiles, and for tiltArgCases; ERRATA_DEVLOOP_SKAFFOLD two
// too, Skaffold's for the generated files and for skaffoldShapeCases. The corpora of this commit
// came from Skaffold 2.26.0, DevSpace 6.3.21, Tilt 0.38.0 and the stub
// built on go.starlark.net v0.0.0-20240510163022-f457c4c2b267, Tilt
// 0.38.0's, each run in a pod.
var corpora = []struct {
	env, file string
	seed      uint64
	gen       func(*rand.Rand) string
}{
	{"ERRATA_DEVLOOP_SKAFFOLD", "testdata/oracle/skaffold.json", 95, genSkaffold},
	{"ERRATA_DEVLOOP_DEVSPACE", "testdata/oracle/devspace.json", 96, genDevspace},
	{"ERRATA_DEVLOOP_TILT", "testdata/oracle/tilt.json", 97, genTilt},
	{"ERRATA_DEVLOOP_TILT_REAL", "testdata/oracle/tilt-real.json", 97, genTilt},
}

// tiltArgsCorpus is Tilt's answers for tiltArgCases, and
// skaffoldShapesCorpus Skaffold's for skaffoldShapeCases.
const (
	tiltArgsCorpus       = "testdata/oracle/tilt-args.json"
	skaffoldShapesCorpus = "testdata/oracle/skaffold-shapes.json"
)

// TestRegenerateOracleCorpora writes each corpus whose oracle command is
// set again.
func TestRegenerateOracleCorpora(t *testing.T) {
	ran := false
	for _, c := range corpora {
		if cmd := os.Getenv(c.env); cmd != "" {
			ran = true
			extracttest.WriteCorpus(t, c.file, extracttest.GenerateCorpus(c.seed, c.gen), strings.Fields(cmd)...)
		}
	}
	if cmd := os.Getenv("ERRATA_DEVLOOP_TILT_REAL"); cmd != "" {
		extracttest.WriteCorpus(t, tiltArgsCorpus, tiltArgCases(), strings.Fields(cmd)...)
	}
	if cmd := os.Getenv("ERRATA_DEVLOOP_SKAFFOLD"); cmd != "" {
		extracttest.WriteCorpus(t, skaffoldShapesCorpus, skaffoldShapeCases(), strings.Fields(cmd)...)
	}
	if !ran {
		t.Skip("set ERRATA_DEVLOOP_SKAFFOLD, ERRATA_DEVLOOP_DEVSPACE, ERRATA_DEVLOOP_TILT or ERRATA_DEVLOOP_TILT_REAL to write a corpus again")
	}
}

// pick is one of options, drawn from r.
func pick[T any](r *rand.Rand, options ...T) T { return options[r.IntN(len(options))] }

// someOf is each of options with probability one half, in order.
func someOf(r *rand.Rand, options ...string) []string {
	var out []string
	for _, o := range options {
		if r.IntN(2) == 0 {
			out = append(out, o)
		}
	}
	return out
}

// named is the profiles a generated file applies: some of the names it
// defines, without repeats, and now and then one no profile has.
func named(r *rand.Rand, names []string) []string {
	var out []string
	for _, n := range someOf(r, names...) {
		if !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	if r.IntN(10) == 0 {
		out = append(out, "zz")
	}
	return out
}

// genArtifact is a Skaffold artifact, now and then with a key Skaffold's
// schema lacks, in it or in its docker.
func genArtifact(r *rand.Rand, indent string) string {
	s := indent + "- image: " + pick(r, "api", "web", "ghcr.io/shop/db", "'quoted'", "worker") + "\n"
	if r.IntN(2) == 0 {
		s += indent + "  context: " + pick(r, "api", "services/web", "null", ".", "\"\"") + "\n"
	}
	if r.IntN(40) == 0 {
		s += indent + "  contxt: typo\n"
	}
	if r.IntN(2) == 0 {
		s += indent + "  docker:\n" + indent + "    dockerfile: " + pick(r, "Dockerfile.dev", "build/Dockerfile", "Dockerfile") + "\n"
		if r.IntN(40) == 0 {
			s += indent + "    bogus: 1\n"
		}
	}
	return s
}

// skaffoldPaths are the paths a generated patch takes, and badPaths ones
// a patch may fail on, drawn 1 time in 8.
var (
	skaffoldPaths = []string{
		"/build/artifacts/0", "/build/artifacts/1", "/build/artifacts/-", "/build/artifacts/0/image",
		"/build/artifacts/0/context", "/build/artifacts/1/docker/dockerfile", "/build/artifacts/0/docker",
		"/build/artifacts",
	}
	badPaths = []string{"/build/artifacts/5", "/build/local", "/deploy", "build/artifacts/0", "/build/artifacts/x"}
)

// patchPath is a path a generated patch takes.
func patchPath(r *rand.Rand) string {
	if r.IntN(8) == 0 {
		return pick(r, badPaths...)
	}
	return pick(r, skaffoldPaths...)
}

// genPatch is one operation of a profile's patches.
func genPatch(r *rand.Rand) string {
	op := pick(r, "add", "replace", "remove", "move", "copy", "")
	s := "  - path: " + patchPath(r) + "\n"
	if op != "" {
		s = "  - op: " + op + "\n    path: " + patchPath(r) + "\n"
	}
	if op == "move" || op == "copy" {
		s += "    from: " + pick(r, skaffoldPaths[:7]...) + "\n"
	}
	if op != "remove" && op != "move" && op != "copy" {
		s += "    value: " + pick(r, "patched", "{image: added}", "{image: added, context: c}", "[]", "[{image: x}]", "{dockerfile: P}") + "\n"
	}
	return s
}

// copyThenPatch is a copy of an artifact followed by a patch of the copy,
// which leaves the original as it was.
const copyThenPatch = "  - op: copy\n    from: /build/artifacts/0\n    path: /build/artifacts/1\n" +
	"  - op: replace\n    path: /build/artifacts/1/image\n    value: copied\n"

// genSkaffoldProfile is a profile named name, now and then with a key
// Skaffold's schema lacks.
func genSkaffoldProfile(r *rand.Rand, name string) string {
	s := "- name: " + name + "\n"
	if r.IntN(40) == 0 {
		s += "  bogus: 1\n"
	}
	if r.IntN(6) == 0 {
		s += "  activation: " + pick(r, "[{}]", "[{env: UNSET_VAR=1}]", "[{command: dev}]") + "\n"
	}
	if r.IntN(2) == 0 {
		s += "  build:\n"
		switch r.IntN(4) {
		case 0:
			s += "    artifacts: []\n"
		case 1:
			s += "    local: {push: true}\n"
		default:
			s += "    artifacts:\n" + genArtifact(r, "    ")
		}
	}
	if r.IntN(4) == 0 {
		s += "  deploy:\n    kubectl: {}\n"
	}
	if r.IntN(3) == 0 {
		var b strings.Builder
		b.WriteString("  patches:\n")
		if r.IntN(4) == 0 {
			b.WriteString(copyThenPatch)
		}
		for range 1 + r.IntN(2) {
			b.WriteString(genPatch(r))
		}
		s += b.String()
	}
	return s
}

// genSkaffold is a skaffold.yaml whose first line names the profiles to
// apply. Now and then a key Skaffold's schema lacks stands at the top or
// in a tagger of no fields, an empty requires, or a second configuration
// has the first one's name.
func genSkaffold(r *rand.Rand) string {
	names := []string{"a", "b", "c", "d"}
	var docs, all []string
	for d := range 1 + r.IntN(2) {
		var s strings.Builder
		s.WriteString("apiVersion: skaffold/v4beta" + pick(r, "13", "14", "11", "1") + "\nkind: Config\n")
		if d > 0 || r.IntN(3) == 0 {
			n := d
			if r.IntN(10) == 0 {
				n = 0
			}
			s.WriteString("metadata:\n  name: cfg" + strconv.Itoa(n) + "\n")
		}
		if r.IntN(40) == 0 {
			s.WriteString("bogus: 1\n")
		}
		if r.IntN(20) == 0 {
			s.WriteString("requires: []\n")
		}
		s.WriteString("build:\n  artifacts:\n")
		for range 1 + r.IntN(3) {
			s.WriteString(genArtifact(r, "  "))
		}
		if r.IntN(8) == 0 {
			s.WriteString("  tagPolicy:\n    " + pick(r, "sha256: {}", "sha256: {bogus: 1}", "inputDigest: {}", "inputDigest: {bogus: 1}") + "\n")
		}
		if defined := someOf(r, names...); len(defined) > 0 {
			all = append(all, defined...)
			s.WriteString("profiles:\n")
			for _, n := range defined {
				s.WriteString(genSkaffoldProfile(r, n))
			}
		}
		docs = append(docs, s.String())
	}
	return "# profiles: " + strings.Join(named(r, all), ",") + "\n" + strings.Join(docs, "---\n")
}

// genImage is a DevSpace image of the name name.
func genImage(r *rand.Rand, name, indent string) string {
	s := indent + name + ":\n" + indent + "  image: " + pick(r, "ghcr.io/shop/"+name, "registry/"+name) + "\n"
	if r.IntN(20) == 0 {
		s = indent + name + ":\n" + indent + "  image: null\n"
	}
	if r.IntN(2) == 0 {
		s += indent + "  dockerfile: " + pick(r, "./Dockerfile", "./"+name+"/Dockerfile.dev") + "\n"
	}
	if r.IntN(3) == 0 {
		s += indent + "  context: " + pick(r, "./"+name, ".") + "\n"
	}
	if r.IntN(40) == 0 {
		s += indent + "  contxt: typo\n"
	}
	return s
}

// genDevspaceProfile is a profile named name, whose parents are among
// others.
func genDevspaceProfile(r *rand.Rand, name string, others []string) string {
	var s strings.Builder
	s.WriteString("- name: " + name + "\n")
	if r.IntN(40) == 0 {
		s.WriteString("  bogus: 1\n")
	}
	if len(others) > 0 && r.IntN(3) == 0 {
		if r.IntN(2) == 0 {
			s.WriteString("  parent: " + pick(r, others...) + "\n")
		} else {
			s.WriteString("  parents:\n  - profile: " + pick(r, others...) + "\n")
		}
	}
	if r.IntN(5) == 0 {
		s.WriteString("  activation:\n  - " + pick(r, "{}", "env: {UNSET_VAR: x}") + "\n")
	}
	for _, part := range []string{"replace", "merge"} {
		if r.IntN(2) == 0 {
			s.WriteString("  " + part + ":\n    images:\n")
			for _, n := range someOf(r, "api", "web", "db") {
				if part == "merge" && r.IntN(4) == 0 {
					s.WriteString("      " + n + ": null\n")
					continue
				}
				s.WriteString(genImage(r, n, "      "))
			}
			if !strings.HasSuffix(s.String(), "images:\n") {
				continue
			}
			s.WriteString("      x:\n        image: x\n")
		}
	}
	return s.String()
}

// genDevspace is a devspace.yaml whose first line names the profiles to
// apply.
func genDevspace(r *rand.Rand) string {
	names := []string{"a", "b", "c"}
	var s strings.Builder
	s.WriteString("version: v2beta1\nname: shop\n")
	if r.IntN(40) == 0 {
		s.WriteString("bogus: 1\n")
	}
	s.WriteString("images:\n")
	for _, n := range []string{"api", "web"} {
		s.WriteString(genImage(r, n, "  "))
	}
	defined := someOf(r, names...)
	if len(defined) > 0 {
		s.WriteString("profiles:\n")
		for i, n := range defined {
			s.WriteString(genDevspaceProfile(r, n, defined[:i]))
		}
	}
	return "# profiles: " + strings.Join(named(r, defined), ",") + "\n" + s.String()
}

// tiltStrings are argument texts a generated call passes, and
// tiltRefused ones Starlark refuses, drawn now and then.
var (
	tiltStrings = []string{
		`'api'`, `"web"`, `'''tri'''`, `r'a\b'`, `'a\tb'`, `'\x41'`, `'\101'`, `'A'`, `'a' + 'b'`,
		`"%s" % "x"`, `8080`, `-1`, `0x1F`, `0o17`, `1.5`, `True`, `None`, `['a', 'b']`, `('t',)`, `name`,
		`[x for x in ['c']]`, `'a\\b'`, `"q\"q"`, `"é"`, "'''a\nb'''", "'a\\\nb'",
		`'api:1'`, `'docker.io/library/api'`, `'localhost:5000/api'`, `'api@sha256:bad'`,
	}
	tiltRefused = []string{`'a\qb'`, `017`, `'\x80'`, `'\200'`}
)

// tiltFails are the calls of fail() a generated Tiltfile makes now and
// then: one that always runs, one that never does, one in a function that
// runs and one in a function that never does.
var tiltFails = []string{"fail('stop')\n", "if False:\n  fail('stop')\n", "def g():\n  fail('stop')\ng()\n",
	"def g():\n  fail('stop')\n"}

// tiltArg is an argument text, one Starlark refuses 1 time in 30.
func tiltArg(r *rand.Rand) string {
	if r.IntN(30) == 0 {
		return pick(r, tiltRefused...)
	}
	return pick(r, tiltStrings...)
}

// tiltCalls are the calls a generated Tiltfile makes, each with a %s for
// each argument text.
var tiltCalls = []string{
	"docker_build(%s, %s)", "docker_build(%s, %s, dockerfile=%s)", "docker_build(ref=%s, context=%s)",
	"docker_build(%s, context=%s, target=%s)", "k8s_yaml(%s)", "helm(%s, name=%s, values=%s)",
	"k8s_resource(%s, port_forwards=%s, resource_deps=%s)", "k8s_resource(workload=%s, new_name=%s)",
	"custom_build(%s, %s, %s)", "docker_build(*[%s, %s], dockerfile=%s)",
	"docker_build(%s, %s, dockerfile=%s, dockerfile_contents=%s)", "docker_build(%s, %s, build_args=%s)",
}

// tiltWraps put a call in a context that runs it once, more often, or not
// at all.
var tiltWraps = []string{"%s", "%s", "%s", "x = %s", "if True:\n  %s", "if False:\n  %s", "for i in [1, 2]:\n  %s",
	"def f():\n  %s\nf()", "[%s for _ in [1]]", "y = [%s]"}

// genTilt is a Tiltfile of a few calls, now and then with what Starlark
// refuses or a call of fail().
func genTilt(r *rand.Rand) string {
	var b strings.Builder
	b.WriteString("name = 'bound'\n")
	if r.IntN(10) == 0 {
		b.WriteString(pick(r, "None = 'n'\n", "x = name is name\n", "docker_build(context='c', 'r')\n", "docker_build('r')\n", "docker_build('r', 'c', ref='s')\n", "x = 1 < 2 < 3\n", "s = {1, 2}\n", "def docker_build(*a, **k):\n  pass\n"))
	}
	if r.IntN(10) == 0 {
		b.WriteString(pick(r, tiltFails...))
	}
	for range 1 + r.IntN(4) {
		call := pick(r, tiltCalls...)
		args := make([]any, strings.Count(call, "%s"))
		for i := range args {
			args[i] = tiltArg(r)
		}
		stmt := fmt.Sprintf(pick(r, tiltWraps...), fmt.Sprintf(call, args...))
		b.WriteString(stmt + "\n")
		if r.IntN(4) == 0 {
			b.WriteString("# a comment\n\n")
		}
	}
	return b.String()
}

// profilesOf is the profiles a generated YAML file's first line names.
func profilesOf(input string) []string {
	line, _, _ := strings.Cut(input, "\n")
	list := strings.TrimPrefix(line, "# profiles: ")
	if list == "" {
		return nil
	}
	return strings.Split(list, ",")
}

// artifact is what the oracle or the reader reads of one Skaffold
// artifact or DevSpace image: its fields, each with whether the reader
// vouches for it, and "" for one the file does not set.
type artifact struct {
	fields  []string
	literal []bool
}

// readArtifacts is what the reader reads of each artifact or image of
// each effective configuration of docs, at fields below each of items.
func readArtifacts(docs []*core.Node, items string, fields ...string) [][]artifact {
	out := make([][]artifact, len(docs))
	for d, doc := range docs {
		list := doc.Member(strings.Split(items, ".")...)
		var nodes []*core.Node
		switch {
		case isMapping(list):
			nodes = list.Vals
		case isSequence(list):
			nodes = list.Items
		}
		for _, item := range nodes {
			var a artifact
			for _, f := range fields {
				n := item.Member(strings.Split(f, ".")...)
				switch {
				case n == nil:
					a.fields, a.literal = append(a.fields, ""), append(a.literal, true)
				case n.Shape != core.Scalar:
					a.fields, a.literal = append(a.fields, "<container>"), append(a.literal, false)
				default:
					a.fields, a.literal = append(a.fields, n.Text), append(a.literal, !n.NotLiteral && !computes(skaffold, n.Text))
				}
			}
			out[d] = append(out[d], a)
		}
	}
	return out
}

// TestSkaffoldAgreesWithSkaffold reads each case of the Skaffold corpus
// with the profiles its first line names and compares the artifacts'
// image, context and dockerfile with what skaffold diagnose printed. A
// field the reader vouches for must be Skaffold's; one the file leaves
// out Skaffold fills with its default: the workspace for the context,
// Dockerfile for the dockerfile. Where Skaffold refuses the file the
// reader must refuse it too; where the reader refuses a file Skaffold
// reads, it errs on the safe side, and the test counts those cases.
// Planted break: applyProfile applying the patches without dropZero.
func TestSkaffoldAgreesWithSkaffold(t *testing.T) {
	c := corpora[0]
	cases := extracttest.ReadCorpus(t, c.file, extracttest.GenerateCorpus(c.seed, c.gen))
	read, refused, safe := 0, 0, 0
	for i, k := range cases {
		docs, err := skaffoldConfigs(wire.File{Path: "skaffold.yaml", Data: k.File()}, profilesOf(k.Input), false)
		switch {
		case k.Refused != "" && err == nil:
			t.Errorf("case %d: Skaffold refuses it (%s) and the reader reads it\n%s", i, k.Refused, k.Input)
		case k.Refused != "":
			refused++
		case err != nil:
			safe++
		default:
			read += compareArtifacts(t, i, k, readArtifacts(docs, "build.artifacts", "image", "context", "docker.dockerfile"), []string{"", "<default>", "Dockerfile"})
		}
	}
	t.Logf("%d cases: %d artifacts compared, %d refused by both, %d refused by the reader alone", len(cases), read, refused, safe)
}

// TestDevspaceAgreesWithDevspace compares each image of the DevSpace
// corpus with what devspace print printed, as the Skaffold test does.
// DevSpace prints its images by name, so both lists are sorted by name.
// Planted break: devspaceConfig skipping imageNames.
func TestDevspaceAgreesWithDevspace(t *testing.T) {
	c := corpora[1]
	cases := extracttest.ReadCorpus(t, c.file, extracttest.GenerateCorpus(c.seed, c.gen))
	read, refused, safe := 0, 0, 0
	for i, k := range cases {
		docs, err := devspaceConfig(wire.File{Path: "devspace.yaml", Data: k.File()}, profilesOf(k.Input), false)
		switch {
		case k.Refused != "" && err == nil:
			t.Errorf("case %d: DevSpace refuses it (%s) and the reader reads it\n%s", i, k.Refused, k.Input)
		case k.Refused != "":
			refused++
		case err != nil:
			safe++
		default:
			got := readArtifacts(docs, "images", "image", "dockerfile", "context")[0]
			if images := docs[0].Member("images"); isMapping(images) {
				for j := range got {
					if images.Vals[j] == nil {
						t.Fatalf("case %d: the image %s is a nil node\n%s", i, images.Keys[j], k.Input)
					}
					got[j].fields = append([]string{images.Keys[j]}, got[j].fields...)
					got[j].literal = append([]bool{!images.Vals[j].NotLiteral}, got[j].literal...)
				}
			}
			slices.SortFunc(got, func(a, b artifact) int { return strings.Compare(a.fields[0], b.fields[0]) })
			read += compareArtifacts(t, i, k, [][]artifact{got}, []string{"", "", "", ""})
		}
	}
	t.Logf("%d cases: %d images compared, %d refused by both, %d refused by the reader alone", len(cases), read, refused, safe)
}

// compareArtifacts compares the items of each configuration of got with
// the oracle's entries of case k, each ["artifact", fields...], a field
// the reader does not set with the oracle's default for it, and returns
// how many it compared. The oracle prints the items of every
// configuration in one list. A configuration whose items the reader
// vouches for none of, as a profile that may activate leaves them, need
// not hold as many items as Skaffold's, so the configurations before it
// align from the start of the list and those after it from the end; past
// a second such configuration nothing aligns.
func compareArtifacts(t *testing.T, i int, k extracttest.OracleCase, got [][]artifact, defaults []string) int {
	t.Helper()
	unsure := func(g []artifact) bool { return len(g) > 0 && !slices.ContainsFunc(g, vouched) }
	compared, start, end := 0, 0, len(k.Entries)
	front := 0
	for ; front < len(got) && !unsure(got[front]); front++ {
		if start+len(got[front]) > end {
			t.Errorf("case %d: the reader reads more items than the oracle %q\n%s", i, k.Entries, k.Input)
			return compared
		}
		compared += compareItems(t, i, k, got[front], k.Entries[start:start+len(got[front])], defaults)
		start += len(got[front])
	}
	if front == len(got) {
		if start != end {
			t.Errorf("case %d: the reader reads %d items, the oracle %q\n%s", i, start, k.Entries, k.Input)
		}
		return compared
	}
	for back := len(got) - 1; back > front && !unsure(got[back]); back-- {
		if end-len(got[back]) < start {
			t.Errorf("case %d: the reader reads more items than the oracle %q\n%s", i, k.Entries, k.Input)
			return compared
		}
		compared += compareItems(t, i, k, got[back], k.Entries[end-len(got[back]):end], defaults)
		end -= len(got[back])
	}
	return compared
}

// compareItems compares the items got with the oracle's entries want.
func compareItems(t *testing.T, i int, k extracttest.OracleCase, got []artifact, entries [][]string, defaults []string) int {
	t.Helper()
	for j, a := range got {
		want := entries[j][1:]
		for f, v := range a.fields {
			switch {
			case !a.literal[f]:
			case v == "" && want[f] != defaults[f]:
				t.Errorf("case %d item %d field %d: the reader reads none, the oracle %q, not the default %q\n%s", i, j, f, want[f], defaults[f], k.Input)
			case v == "." && want[f] == "<default>":
				// Skaffold resolves a context of . to the workspace, which
				// the oracle prints as the default.
			case v != "" && v != want[f]:
				t.Errorf("case %d item %d field %d: the reader reads %q, the oracle %q\n%s", i, j, f, v, want[f], k.Input)
			}
		}
	}
	return len(got)
}

// vouched reports whether the reader vouches for any field of a set
// value.
func vouched(a artifact) bool {
	for f, v := range a.fields {
		if v != "" && a.literal[f] {
			return true
		}
	}
	return false
}

// tiltValue is a value the reader vouches for at a call: its call, the
// line it stands on, the parameter and the text.
type tiltValue struct {
	line        int
	call, param string
	text        string
}

// callLines are, for each call of name in data that spans the line, the
// line of its parenthesis: the line the oracle gives its values.
func callLines(t *testing.T, data []byte, name string, line int) []string {
	t.Helper()
	parsed, lineOf, err := bazel.Parse(wire.File{Path: "Tiltfile", Data: data}, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	build.Walk(parsed, func(x build.Expr, _ []build.Expr) {
		c, ok := x.(*build.CallExpr)
		if !ok {
			return
		}
		_, end := c.Span()
		if id, named := c.X.(*build.Ident); named && id.Name == name && lineOf(c.ListStart.Byte) <= line && line <= lineOf(end.Byte) {
			out = append(out, strconv.Itoa(lineOf(c.ListStart.Byte)))
		}
	})
	return out
}

// readTiltValues is every literal value the reader reads in data, for each
// parameter of each call of the functions it knows, read through
// spec.readTilt as an extract request reads it, or the reader's refusal
// of the file, which list: images reads as every spec does. A spec whose
// argument holds a dict, which is no value to compare, refuses that
// spec alone, and its parameter gives no value here.
func readTiltValues(data []byte) ([]tiltValue, error) {
	f := wire.File{Path: "Tiltfile", Data: data}
	if err := (spec{list: listImages}).readTilt(f, []wire.File{f}, &output{limit: 1 << 20, values: []wire.Value{}}); err != nil {
		return nil, err
	}
	var out []tiltValue
	for _, name := range slices.Sorted(maps.Keys(signatures)) {
		for _, p := range signatures[name] {
			o := &output{limit: 1 << 20, values: []wire.Value{}}
			if err := (spec{call: name, arg: p}).readTilt(f, []wire.File{f}, o); err != nil {
				continue
			}
			for _, v := range o.values {
				if !v.NotLiteral {
					out = append(out, tiltValue{v.Line, name, p, *v.Text})
				}
			}
		}
	}
	return out, nil
}

// TestTiltAgreesWithStarlark reads each Tiltfile of the corpus and holds
// every value the reader vouches for to what Tilt's Starlark hands that
// parameter of a call that spans the value's line: a string by its value,
// any other by its Starlark text. A file Starlark refuses the reader must
// refuse, or, where the stub refuses it only as it runs, give no literal;
// a file the stub refuses to compile Tilt must refuse too, which holds the
// stub to Tilt. A file Tilt 0.38.0 refuses the reader must refuse, or give
// no literal from it, but for the two classes the plugin cannot see
// (tiltApart), each counted. One the reader refuses and Tilt reads is
// counted too. Planted breaks: call reading a None the file passes for an
// optional parameter; tiltKinds taking an int for a ref.
func TestTiltAgreesWithStarlark(t *testing.T) {
	c, real := corpora[2], corpora[3]
	cases := extracttest.ReadCorpus(t, c.file, extracttest.GenerateCorpus(c.seed, c.gen))
	tilt := extracttest.ReadCorpus(t, real.file, extracttest.GenerateCorpus(real.seed, real.gen))
	var n tiltCounts
	for i, k := range cases {
		got, err := readTiltValues(k.File())
		compile := strings.HasPrefix(k.Refused, "compile: ")
		if compile && tilt[i].Refused == "" {
			t.Errorf("case %d: the stub refuses it (%s) and Tilt reads it\n%s", i, k.Refused, k.Input)
		}
		switch {
		case err != nil && (k.Refused != "" || tilt[i].Refused != ""):
			n.refused++
		case err != nil:
			n.safe++
		case compile || k.Refused != "" && len(got) > 0:
			t.Errorf("case %d: Starlark refuses it (%s) and the reader reads it\n%s", i, k.Refused, k.Input)
		case k.Refused != "":
			n.computed++
		default:
			compareTiltValues(t, i, k, got)
			n.read += len(got)
			n.tiltRefuses(t, i, tilt[i].Refused, len(got), k.Input)
		}
	}
	t.Logf("%d cases: %d values compared, %d refused by both, %d refused by the reader alone, %d refused by the tool with no literal read; "+
		"refused by Tilt and read by the reader: %d for a file the repository lacks, %d for a check after the run", len(cases), n.read, n.refused, n.safe, n.computed, n.apart[0], n.apart[1])
}

// tiltCounts are TestTiltAgreesWithStarlark's counts.
type tiltCounts struct {
	read, refused, safe, computed int
	apart                         [2]int
}

// tiltRefuses counts a file the reader read, with literal values, when
// Tilt refuses it with refused: under its class of tiltApart, or as no
// literal read; any other refusal fails t.
func (n *tiltCounts) tiltRefuses(t *testing.T, i int, refused string, literal int, input string) {
	t.Helper()
	class := tiltApart(refused)
	switch {
	case refused == "":
	case literal == 0:
		n.computed++
	case class < 0:
		t.Errorf("case %d: Tilt refuses it (%s) and the reader reads %d literal values from it\n%s", i, refused, literal, input)
	default:
		n.apart[class]++
	}
}

// compareTiltValues fails t for each of got that Starlark does not pass.
func compareTiltValues(t *testing.T, i int, k extracttest.OracleCase, got []tiltValue) {
	t.Helper()
	for _, v := range got {
		lines := callLines(t, k.File(), v.call, v.line)
		if !slices.ContainsFunc(k.Entries, func(e []string) bool {
			return slices.Contains(lines, e[0]) && e[1] == v.call && e[2] == v.param && e[4] == v.text
		}) {
			t.Errorf("case %d: the reader reads %s %s %q at line %d, which Starlark does not pass: %q\n%s", i, v.call, v.param, v.text, v.line, k.Entries, k.Input)
		}
	}
}

// tiltApart is the class of refused, Tilt's refusal of a file, that the
// plugin cannot see and reference.md sets apart: 0 for a file a call names
// that the repository lacks, which the plugin does not open; 1 for a
// check Tilt makes once the file has run, of the resources the YAML files
// declare, which are outside the Tiltfile, a restart_container of an image
// a Kubernetes resource runs among them; and -1 for any other.
func tiltApart(refused string) int {
	switch {
	case strings.Contains(refused, "no such file or directory"), strings.Contains(refused, "Could not read Helm chart directory"):
		return 0
	case strings.Contains(refused, "k8s_resource specified unknown resource"), strings.Contains(refused, "No object identified by the fragment"),
		strings.Contains(refused, "has been deprecated for k8s resources"):
		return 1
	}
	return -1
}

// tiltBaselines are, for each of signatures, a Tiltfile Tilt loads and the
// arguments its call passes by position: before the call, the files and
// the image and the resource its arguments name (web for image_deps, dep
// for resource_deps, the ConfigMap cm for objects), so each argument
// Tilt takes is one Tilt finds once the file has run.
var tiltBaselines = map[string]struct{ before, args string }{
	"docker_build": {"k8s_yaml('k8s.yaml')\n", "'api', '.'"},
	"custom_build": {"k8s_yaml('k8s.yaml')\ndocker_build('web', '.')\n", "'api', 'echo hi', ['.']"},
	"k8s_yaml":     {"", "'k8s.yaml'"},
	"helm":         {"", "'chart'"},
	"k8s_resource": {"k8s_yaml('k8s.yaml')\nk8s_yaml('chart/templates/cm.yaml')\nlocal_resource('dep', 'true')\n", "'api'"},
}

// tiltGood is, for a parameter of signatures or helperSignatures, a
// literal Tilt takes there in the oracle's directory, where it is not 'x'.
var tiltGood = map[string]string{
	"docker_build.context": "'.'", "docker_build.dockerfile": "'Dockerfile'", "docker_build.dockerfile_contents": "'FROM scratch'",
	"docker_build.only": "'Dockerfile'", "docker_build.extra_tag": "'api:extra'", "docker_build.cache_from": "'api'",
	"docker_build.platform": "'linux/amd64'", "docker_build.network": "'host'", "docker_build.ssh": "'default'",
	"docker_build.secret": "'id=s,src=Dockerfile'", "docker_build.extra_hosts": "'h:1.2.3.4'",
	"custom_build.command": "'echo hi'", "custom_build.deps": "'.'", "custom_build.outputs_image_ref_to": "'ref.txt'",
	"custom_build.dir": "'.'", "custom_build.image_deps": "'web'",
	"k8s_yaml.yaml": "'k8s.yaml'", "helm.paths": "'chart'", "helm.values": "'chart/Chart.yaml'", "helm.set": "'a=b'",
	"helm.kube_version": "'1.30.0'", "k8s_resource.workload": "'api'", "k8s_resource.new_name": "'renamed'",
	"k8s_resource.port_forwards": "'8000'", "k8s_resource.resource_deps": "'dep'", "k8s_resource.objects": "'cm'",
	"k8s_resource.links": "'http://x'", "k8s_resource.pod_readiness": "'wait'", "k8s_resource.discovery_strategy": "'default'",
	"k8s_resource.labels": "'l'",
	"sync.local_path":     "'.'", "sync.remote_path": "'/app'", "run.cmd": "'echo hi'", "run.trigger": "'Dockerfile'",
	"fall_back_on.paths": "'Dockerfile'", "port_forward.local_port": "8000", "port_forward.container_port": "80",
	"port_forward.name": "'n'", "port_forward.link_path": "'/p'", "port_forward.host": "'localhost'", "link.url": "'http://x'",
}

// tiltKindSamples are the literals of each kind tiltArgCases passes for a
// parameter, %s standing for its good string, and a None as an item, a
// key and a value.
var tiltKindSamples = []string{"%s", "1", "1.5", "True", "[%s]", "[]", "[1]", "(%s,)", "{'a': 'b'}", "{'a': 1}", "[{'a': 'b'}]",
	"[None]", "[%s, None]", "{'a': None}", "{None: 'b'}", "[{'a': None}]"}

// tiltTextCases are Tiltfiles of an argument whose string Tilt holds to
// a rule (tiltTexts): image refs of each shape the grammar takes or
// refuses, and resource names, labels, modes and port forwards.
func tiltTextCases() []string {
	hex64 := strings.Repeat("0", 64)
	k := "k8s_yaml('k8s.yaml')\n"
	var out []string
	for _, ref := range []string{"api:1", "API", "a\\\\b", "localhost:5000/api", "gcr.io/p/api:v1", "Gcr.io/p/api", "gcr.io/P/api",
		"index.docker.io/api", "-api", "api_", "a__b", "a___b", "a--b", "[::1]:5000/api", "api@sha256:" + hex64,
		"api@sha256:bad", "api@sha512:" + strings.Repeat("0", 128), "api@sha384:" + strings.Repeat("0", 96), "api@md5:" + hex64,
		"api@sha256:" + strings.Repeat("A", 64), hex64, "api:t@sha256:" + hex64, "api:", "a/" + strings.Repeat("b", 254)} {
		out = append(out, k+"docker_build('"+ref+"', '.')\n", k+"custom_build('"+ref+"', 'echo hi', ['.'])\n")
	}
	for _, c := range []string{"workload='a/b'", "workload='.'", "workload='a%b'", "new_name='a/b'", "labels='a b'", "labels=['l', 'a/b']",
		"labels='" + strings.Repeat("l", 64) + "'", "labels='l.l-l_l'", "pod_readiness='bogus'", "pod_readiness='ignore'",
		"pod_readiness='succeeded'", "discovery_strategy='bogus'", "discovery_strategy='selectors-only'",
		"port_forwards=65536", "port_forwards=-1", "port_forwards=['8000:80', 'localhost:8001:80']", "port_forwards='bad_host:1:2'",
		"port_forwards='8000:x'", "port_forwards='+8000'", "port_forwards=0x1F90"} {
		out = append(out, k+"k8s_resource('api', "+c+")\n")
	}
	return append(out, k+"docker_build('api', '.', extra_tag='API')\n", k+"custom_build('api', 'echo hi', ['.'], image_deps=['API'])\n")
}

// tiltRunCases are Tiltfiles of a fail() and of two builds of one image,
// each where it surely runs, where it may and where it never does.
func tiltRunCases() []string {
	k := "k8s_yaml('k8s.yaml')\n"
	b := "docker_build('api', '.')\n"
	var out []string
	for _, f := range append(slices.Clone(tiltFails), "def fail(m):\n  pass\nfail('x')\n", "if True:\n  fail('stop')\n", "x = [fail('stop')]\n") {
		out = append(out, k+b+f)
	}
	for _, second := range []string{"docker_build('api', '.')\n", "custom_build('docker.io/library/api', 'echo hi', ['.'])\n",
		"docker_build('index.docker.io/library/api', '.')\n", "docker_build('api:1', '.')\n",
		"docker_build('api:latest', '.')\n", "if True:\n  docker_build('api', '.')\n", "if False:\n  docker_build('api', '.')\n",
		"for i in [1]:\n  docker_build('api', '.')\n", "docker_build('web', '.')\n"} {
		out = append(out, k+b+second)
	}
	return out
}

// tiltArgCases are the Tiltfiles whose arguments the reader refuses as
// Tilt does: for each function of signatures its baseline and paramCases,
// comprehensions for a dict, the dockerfile beside dockerfile_contents, a
// *args before and after other arguments, tiltTextCases and tiltRunCases,
// and for each of helperSignatures its paramCases and tiltHelperCases.
func tiltArgCases() []string {
	var out []string
	for _, name := range slices.Sorted(maps.Keys(signatures)) {
		b := tiltBaselines[name]
		out = append(out, paramCases(name, signatures[name], b.before+"%s\n", b.args)...)
	}
	k := "k8s_yaml('k8s.yaml')\n"
	for _, v := range []string{"[x for x in ['a']]", "{k: 'v' for k in ['a']}"} {
		out = append(out, k+"docker_build('api', '.', build_args="+v+")\n", k+"custom_build('api', 'echo hi', ['.'], env="+v+")\n")
	}
	out = append(out,
		k+"docker_build('api', '.', dockerfile='Dockerfile', dockerfile_contents='FROM scratch')\n",
		k+"docker_build('api', '.', dockerfile=None, dockerfile_contents='FROM scratch')\n",
		k+"docker_build(*['api', '.'], dockerfile='Dockerfile')\n",
		k+"docker_build('api', *['.'])\n",
		k+"docker_build(dockerfile='Dockerfile', *['api', '.'])\n",
	)
	out = append(append(out, tiltTextCases()...), tiltRunCases()...)
	for _, name := range slices.Sorted(maps.Keys(helperSignatures)) {
		b := tiltHelperBaselines[name]
		out = append(out, paramCases(name, helperSignatures[name], b.frame, b.args)...)
	}
	return append(append(out, tiltHelperCases()...), tiltNumberCases()...)
}

// tiltNumbers are number literals at the edge of Starlark's grammar, as
// numberError holds them: ones its scanner refuses or ends early, then
// ones it reads.
var tiltNumbers = []string{"1e400", "1e", "0x", "0b2", "1_0", "1j", "08", "0x1g", "0o8", "0o", "0b", "0_1", "1E+",
	"0o" + strings.Repeat("7", 22), "0b1" + strings.Repeat("0", 63), "1.8e308", "1L", "0.5j", "1e5j", "1_000", "0e", "0x_1", "07", "0755",
	"1 .5", "(1\n.5)", "0x1.5", "0o1.5",
	"0x1F", "0o17", "0b101", "1e10", "1.5e-3", "0", "00", "000", "00.5", "09.5", "0e5", "00e1", "1e-400", ".5", "1.",
	"1e+5", "1E-5", "0X1f", "0O17", "0B11", "0o" + strings.Repeat("7", 21), "0b" + strings.Repeat("1", 63),
	"0x" + strings.Repeat("f", 34), "99999999999999999999999", "1.7976931348623157e308", "1e-500", "4.9e-324", "0.0", "0.", ".0e0"}

// tiltNumberCases are Tiltfiles that bind each of tiltNumbers beside a
// build.
func tiltNumberCases() []string {
	var out []string
	for _, n := range tiltNumbers {
		out = append(out, "x = "+n+"\ndocker_build('api', '.')\nk8s_yaml('k8s.yaml')\n")
	}
	return out
}

// paramCases are the Tiltfiles of a call of name, whose parameters are
// params, in frame at its %s: the call passing args by position, and then
// passing None and each kind of tiltKindSamples for each parameter in
// turn, by position where args has one there and by keyword otherwise.
func paramCases(name string, params []string, frame, args string) []string {
	var positional []string
	if args != "" {
		positional = strings.Split(args, ", ")
	}
	call := func(a []string) string { return strings.Replace(frame, "%s", name+"("+strings.Join(a, ", ")+")", 1) }
	out := []string{call(positional)}
	for i, p := range params {
		good := tiltGood[name+"."+p]
		if good == "" {
			good = "'x'"
		}
		for _, v := range append([]string{"None"}, tiltKindSamples...) {
			a := slices.Clone(positional)
			if v = strings.ReplaceAll(v, "%s", good); i < len(a) {
				a[i] = v
			} else {
				a = append(a, p+"="+v)
			}
			out = append(out, call(a))
		}
	}
	return out
}

// tiltHelperBaselines are, for each of helperSignatures, a Tiltfile Tilt
// loads with the call at %s and the arguments the call passes by
// position: a step in a docker_build's live_update, beside a sync where
// the step alone is no live update Tilt takes, a port_forward of a
// k8s_resource's port_forwards and a link of its links.
var tiltHelperBaselines = map[string]struct{ frame, args string }{
	"sync":              {tiltLive + "[%s])\n", "'.', '/app'"},
	"run":               {tiltLive + "[%s])\n", "'echo hi'"},
	"fall_back_on":      {tiltLive + "[%s, sync('.', '/app')])\n", "'Dockerfile'"},
	"initial_sync":      {tiltLive + "[%s, sync('.', '/app')])\n", ""},
	"restart_container": {tiltLive + "[sync('.', '/app'), %s])\n", ""},
	"port_forward":      {tiltResource + "port_forwards=[%s])\n", "8000"},
	"link":              {tiltResource + "links=[%s])\n", "'http://x'"},
}

// tiltLive and tiltResource are the start of a Tiltfile whose
// docker_build's live_update, and whose k8s_resource's arguments, follow.
const (
	tiltLive     = "k8s_yaml('k8s.yaml')\ndocker_build('api', '.', live_update="
	tiltResource = "k8s_yaml('k8s.yaml')\ndocker_build('api', '.')\nk8s_resource('api', "
)

// tiltHelperCases are Tiltfiles of the helpers' texts Tilt holds to a
// rule, live updates of steps in each order, and dict literals that write
// a key twice, each where it surely runs and where it may not.
func tiltHelperCases() []string {
	var out []string
	for _, steps := range []string{"sync('.', 'app')", "sync('.', '')", "sync('.', '/')", "run('')", "run([])", "run([''])",
		"run('x', trigger={'a': 1})", "fall_back_on([])", "fall_back_on(None), sync('.', '/app')", "initial_sync()",
		"sync('.', '/app'), fall_back_on('Dockerfile')", "run('x'), sync('.', '/app')", "restart_container(), sync('.', '/app')",
		"sync('.', '/app'), initial_sync()", "initial_sync(), initial_sync(), sync('.', '/app')",
		"fall_back_on('a'), fall_back_on('b'), sync('.', '/app'), sync('.', '/b'), run('x'), run('y')",
		"sync('.', '/app'), run('x'), restart_container(), restart_container()", "sync('.', '/app'), fall_back_on([])"} {
		out = append(out, tiltLive+"["+steps+"])\n", tiltLive+"("+steps+",))\n")
	}
	out = append(out, tiltLive+"sync('.', '/app'))\n", tiltLive+"run('x'))\n", tiltLive+"fall_back_on('a'))\n")
	for _, c := range []string{"links=[link('')]", "links=[link('localhost:8000')]", "links=[link('::')]", "links=[link('http://[::1')]",
		"links=[link('%zz')]", "links=[link('http://x y')]", "links=link('http://x')", "port_forwards=port_forward(8000)",
		"port_forwards=[port_forward(70000, -1, host='bad_host', link_path='')]", "port_forwards=[port_forward(8000, link_path='%zz')]",
		"port_forwards=[port_forward(8000, link_path='http://[::1')]"} {
		out = append(out, tiltResource+c+")\n")
	}
	for _, d := range []string{"{1: 'a', 1.0: 'b'}", "{'A': 1, \"A\": 2}", "{'A': 1, r'A': 2}", "{'A': 1, '\\x41': 2}", "{True: 1, 1: 2}",
		"{None: 1, None: 2}", "{-1: 1, -1: 2}", "{0x10: 1, 16: 2}", "{('a', 1): 1, ('a', 1): 2}", "{1.5: 1, 1.50: 2}", "{0: 1, -0: 2}",
		"{1e0: 1, 1: 2}", "{(1,): 1, (1.0,): 2}", "{'a': 1, 'b': 2}", "{'a': 1, ('a'): 2}", "{0.1: 1, 0.10000000000000001: 2}", "{100000000000000000000: 1, 1e20: 2}"} {
		out = append(out, "x = "+d+"\ndocker_build('api', '.')\nk8s_yaml('k8s.yaml')\n",
			"if False:\n  x = "+d+"\ndocker_build('api', '.')\nk8s_yaml('k8s.yaml')\n")
	}
	return append(out, "k8s_yaml('k8s.yaml')\ndocker_build('api', '.', build_args={'A': 'b', 'A': 'c'})\n",
		"k8s_yaml('k8s.yaml')\ndocker_build('api', '.')\nk8s_resource('api', extra_pod_selectors={'a': 'b', 'a': 'c'})\n")
}

// TestTiltArgs holds the reader to Tilt 0.38.0 for each of tiltArgCases:
// a file Tilt reads it reads, and a file Tilt refuses it refuses or reads
// no literal from, but in a class of tiltApart, each counted. So noneRefused names each parameter Tilt refuses a
// None for, and no other, and tiltKinds and tiltTexts each kind and text.
// Planted breaks: noneRefused without container_args; compKind taking a
// list comprehension as a dict; passed taking a dockerfile beside
// dockerfile_contents; refusal passing a keyword after a *args; tiltKinds
// taking a list for a docker_build target; aStrs taking an int item;
// refRefusal passing every ref; labelPattern taking a space; constantKind
// taking None as no literal.
func TestTiltArgs(t *testing.T) {
	inputs := tiltArgCases()
	var apart [2]int
	for i, k := range extracttest.ReadCorpus(t, tiltArgsCorpus, inputs) {
		got, err := readTiltValues(k.File())
		switch {
		case k.Refused == "" && err != nil:
			t.Errorf("case %d: Tilt reads it, the reader refuses it with %v\n%s", i, err, k.Input)
		case k.Refused == "" || err != nil || len(got) == 0:
		case tiltApart(k.Refused) >= 0:
			apart[tiltApart(k.Refused)]++
		default:
			t.Errorf("case %d: Tilt refuses it with %q, the reader reads %v\n%s", i, k.Refused, got, k.Input)
		}
	}
	t.Logf("%d cases; refused by Tilt and read by the reader: %d for a file the repository lacks, %d for a check after the run",
		len(inputs), apart[0], apart[1])
}

// skaffoldShapeSlots are the places skaffoldShapeCases writes a value at,
// %s in each: a key of each shape of skaffoldShapes, outside and inside
// the types Skaffold reads leniently (skaffoldLax), in a profile, and in
// what a profile's patch adds, each in a configuration of one artifact.
var skaffoldShapeSlots = []string{
	"build:\n  local:\n    push: %s\n", "build:\n  local:\n    concurrency: %s\n", "build:\n  local:\n    useBuildkit: %s\n",
	"build:\n  tagPolicy: %s\n", "build:\n  tagPolicy:\n    gitCommit:\n      variant: %s\n", "deploy:\n  kubectl: %s\n",
	"deploy:\n  statusCheckDeadlineSeconds: %s\n", "deploy:\n  kubectl:\n    flags:\n      global: %s\n",
	"manifests:\n  rawYaml: %s\n", "manifests:\n  transform: %s\n", "portForward: %s\n",
	"portForward:\n- resourceType: deployment\n  resourceName: api\n  port: %s\n",
	"portForward:\n- resourceType: deployment\n  resourceName: api\n  port: 80\n  localPort: %s\n",
	"metadata:\n  labels: %s\n", "metadata:\n  labels:\n    a: %s\n",
	"build:\n  googleCloudBuild:\n    diskSizeGb: %s\n", "build:\n  cluster: %s\n", "build:\n  cluster:\n    namespace: %s\n",
	"build:\n  cluster:\n    concurrency: %s\n", "build:\n  cluster:\n    randomPullSecret: %s\n",
	"build:\n  cluster:\n    resources: %s\n", "build:\n  cluster:\n    tolerations: %s\n", "build:\n  cluster:\n    volumes: %s\n",
	"build:\n  cluster:\n    nodeSelector: %s\n", "deploy:\n  helm:\n    releases:\n    - name: r\n      chartPath: c\n      setValues: %s\n",
	"deploy:\n  helm:\n    releases:\n    - name: r\n      chartPath: c\n      setValues:\n        a: %s\n",
	"deploy:\n  helm:\n    releases:\n    - name: r\n      chartPath: c\n      overrides: %s\n",
	"deploy:\n  helm:\n    releases:\n    - name: r\n      chartPath: c\n      valuesFiles:\n      - %s\n",
	"verify:\n- name: t\n  container: %s\n",
	"profiles:\n- name: p\n  build:\n    local:\n      push: %s\n", "profiles:\n- name: p\n  deploy: %s\n",
}

// skaffoldArtifactSlots are skaffoldShapeSlots for a key of the artifact,
// at its indent.
var skaffoldArtifactSlots = []string{"    docker:\n      buildArgs: %s\n", "    docker:\n      buildArgs:\n        A: %s\n",
	"    docker:\n      target: %s\n", "    sync: %s\n", "    platforms: %s\n", "    platforms:\n    - %s\n", "    kaniko: %s\n",
	"    kaniko:\n      cache: %s\n", "    kaniko:\n      cache:\n        ttl: %s\n", "    kaniko:\n      env: %s\n",
	"    kaniko:\n      volumeMounts: %s\n", "    kaniko:\n      dockerfile: %s\n", "    context: %s\n"}

// skaffoldShapeSamples are the values skaffoldShapeCases writes at each
// slot: a node of each shape, and scalars of each kind yaml.v3 resolves,
// in each form it reads them.
var skaffoldShapeSamples = []string{"5", "-1", "3.5", "-3.5", "1e3", "0x10", "0o17", "017", "1_000", ".inf", "-.inf", ".nan",
	"9223372036854775807", "9223372036854775808", "9.3e18", "true", "True", "FALSE", "yes", "off", "Y", "n", "notabool", "'3'", "'yes'",
	"'true'", "abc", "''", "~", "null", "[a]", "[]", "{a: b}", "{}", "{a: {b: c}}", "[{a: b}]", "2001-12-14", "!!binary aGk=",
	"!!binary '!!'", "!!str 5", "!!int '5'", "!!float '3'", "!!bool 'yes'"}

// skaffoldShapeCases are the skaffold.yaml files whose values the reader
// holds to Skaffold's Go types as Skaffold does: each of
// skaffoldShapeSamples at each slot, in a skaffold/v4beta13
// configuration, and at a few slots in v4beta1 and through a profile's
// patch.
func skaffoldShapeCases() []string {
	head := "# profiles: \napiVersion: skaffold/v4beta13\nkind: Config\nbuild:\n  artifacts:\n  - image: api\n"
	var out []string
	for _, v := range skaffoldShapeSamples {
		for _, slot := range skaffoldShapeSlots {
			out = append(out, head+strings.Replace(strings.TrimPrefix(slot, "build:\n"), "%s", v, 1))
		}
		for _, slot := range skaffoldArtifactSlots {
			out = append(out, head+strings.Replace(slot, "%s", v, 1))
		}
		out = append(out,
			strings.Replace(head, "v4beta13", "v4beta1", 1)+"  local:\n    push: "+v+"\n",
			strings.Replace(head, "# profiles: ", "# profiles: p", 1)+"profiles:\n- name: p\n  patches:\n  - op: add\n    path: /build/local\n    value: {push: "+v+"}\n")
	}
	return out
}

// TestSkaffoldShapes holds the reader to Skaffold 2.26.0 for each of
// skaffoldShapeCases: a file Skaffold refuses it refuses, and a file
// Skaffold reads it reads, but for !!binary data where a bool or an int
// goes, which it refuses rather than read, each counted. So the shapes of
// schema_keys.go, skaffoldLax and skaffoldGoShapes hold to Skaffold's Go
// types. Planted breaks: checkSkaffold skipping checkShapes; holds taking
// a string for an int; yamlBools without yes; badShape passing over the
// items of a list; skaffoldLax empty.
func TestSkaffoldShapes(t *testing.T) {
	inputs := skaffoldShapeCases()
	apart := 0
	for i, k := range extracttest.ReadCorpus(t, skaffoldShapesCorpus, inputs) {
		_, err := skaffoldConfigs(wire.File{Path: "skaffold.yaml", Data: k.File()}, profilesOf(k.Input), false)
		switch {
		case k.Refused != "" && err == nil:
			t.Errorf("case %d: Skaffold refuses it (%s), the reader reads it\n%s", i, k.Refused, k.Input)
		case k.Refused == "" && err != nil && refusedApart(err):
			apart++
			t.Logf("case %d: refused apart: %v", i, err)
		case k.Refused == "" && err != nil:
			t.Errorf("case %d: Skaffold reads it, the reader refuses it with %v\n%s", i, err, k.Input)
		}
	}
	t.Logf("%d cases; read by Skaffold and refused by the reader, as binary data it does not follow yaml.v3 into: %d", len(inputs), apart)
}

// refusedApart reports whether err is the reader's refusal of !!binary
// data, which it refuses where Skaffold may read it (holds).
func refusedApart(err error) bool {
	return strings.Contains(err.Error(), "holds !!binary data")
}
