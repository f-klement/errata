package devloop

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// ext is the plugin under test, each reply read as errata reads it.
var ext = accepttest.Plugin{Respond: Respond}

// shown writes a reply as the tests compare it: each value as
// file:line=text, with ! for one not literal and its condition in braces,
// or the error or the reason for no value.
func shown(r wire.ExtractReply) []string {
	switch {
	case r.Error != nil:
		return []string{"error: " + *r.Error}
	case r.NoValue != nil:
		return []string{"no value: " + *r.NoValue}
	}
	out := []string{}
	for _, v := range r.Values {
		s := v.File + ":" + strconv.Itoa(v.Line) + "=" + *v.Text
		if v.NotLiteral {
			s += " !"
		}
		if v.Condition != nil {
			s += " {" + *v.Condition + "}"
		}
		out = append(out, s)
	}
	return out
}

// want compares a reply with the values it should hold, or with an error
// or a no value whose message holds the text after "error: " or "no
// value: ".
func want(t *testing.T, got wire.ExtractReply, values ...string) {
	t.Helper()
	s := shown(got)
	if len(values) == 1 && (strings.HasPrefix(values[0], "error: ") || strings.HasPrefix(values[0], "no value: ")) {
		if len(s) != 1 || !strings.HasPrefix(s[0], values[0][:strings.Index(values[0], ": ")+2]) || !strings.Contains(s[0], strings.SplitN(values[0], ": ", 2)[1]) {
			t.Fatalf("got %q, want %q", s, values[0])
		}
		return
	}
	if !slices.Equal(s, values) {
		t.Fatalf("got %q\nwant %q", s, values)
	}
}

// The describe offers protocol 1, names the plugin devloop at its version,
// with its fields in order, for a files entry. Planted break: Where set to
// file, which a files entry then could not use.
func TestDescribe(t *testing.T) {
	d := ext.Describe(t)
	var names []string
	for _, f := range d.Fields {
		names = append(names, f.Name+":"+f.Type)
	}
	w := "tool:string profiles:strings key:string call:string arg:string where:map list:string"
	if d.Protocol != 1 || d.Name != "devloop" || d.Version != Version || d.Where != wire.WhereFiles || strings.Join(names, " ") != w {
		t.Fatalf("got %+v", d)
	}
}

// A spec the kind cannot read is refused when the config loads, each with
// what to write instead. Planted breaks: checkChoice counting list as no
// choice; checkTool taking any tool; checkProfiles taking a name twice;
// checkSignature passing an arg docker_build does not take.
func TestRefusedSpecs(t *testing.T) {
	for spec, msg := range map[string]string{
		`{}`:                                                                       "set one of key",
		`{"key": "a", "list": "images"}`:                                           "set one of key",
		`{"tool": "garden", "key": "a"}`:                                           `tool "garden" is not one`,
		`{"tool": "tilt", "key": "a"}`:                                             "a Tiltfile has no key path",
		`{"tool": "skaffold", "call": "x", "arg": "y"}`:                            "call reads a Tiltfile",
		`{"key": "a", "profiles": ["p", "p"]}`:                                     `names "p" twice`,
		`{"key": "a", "profiles": [""]}`:                                           "profiles[0] is no profile's name",
		`{"key": "a", "profiles": ["-p"]}`:                                         "turns none off",
		`{"call": "docker_build", "arg": "ref", "profiles": ["p"]}`:                "a Tiltfile has none",
		`{"call": "docker_build"}`:                                                 "arg is required",
		`{"key": "a", "arg": "ref"}`:                                               "write call too",
		`{"call": "docker build", "arg": "ref"}`:                                   "write the name of the function",
		`{"call": "docker_build", "arg": "1x"}`:                                    "no argument's name",
		`{"call": "docker_build", "arg": "dockerfil"}`:                             "docker_build takes no argument dockerfil",
		`{"call": "helm", "arg": "name", "where": [{"key": "foo", "value": "x"}]}`: "helm takes no argument foo",
		`{"call": "f", "arg": "a", "where": [{"key": "a", "value": "x"}]}`:         "where names the arg a",
		`{"call": "f", "arg": "a", "where": [{"key": "b", "value": "x"}, {"key": "b", "value": "y"}]}`: "where names b twice",
		`{"list": "artifacts"}`:                   `list "artifacts" is not one`,
		`{"list": "profiles", "profiles": ["a"]}`: "leave out profiles",
		`{"list": "profiles", "tool": "tilt"}`:    "has no profiles to list",
		`{"key": "a[", "tool": "devspace"}`:       "devloop",
	} {
		if got := ext.Refusal(t, spec); !strings.Contains(got, msg) {
			t.Errorf("%s: got %q, want it to hold %q", spec, got, msg)
		}
	}
}

// A built spec carries what the entry wrote and nothing else. Planted
// break: written leaving out where.
func TestWrittenSpec(t *testing.T) {
	b := ext.Build(t, `{"call": "docker_build", "arg": "dockerfile", "where": [{"key": "ref", "value": "api"}]}`)
	got := string(b.Spec)
	if !strings.Contains(got, `"call":"docker_build"`) || !strings.Contains(got, `"where":`) || !strings.Contains(got, `"api"`) || strings.Contains(got, "profiles") {
		t.Fatalf("got %s", got)
	}
}

// A file whose name says no tool is refused, unless tool names one; a key
// for a Tiltfile and a call for a YAML file are refused at the file.
// Planted break: toolOf taking any .yaml for Skaffold.
func TestToolByName(t *testing.T) {
	want(t, ext.Extract(t, `{"key": "a"}`, accepttest.File("deploy.yaml", "a: 1\n")), "error: no Skaffold, DevSpace or Tilt file by its name")
	want(t, ext.Extract(t, `{"key": "a"}`, accepttest.File("Tiltfile", "x = 1\n")), "error: is a Tiltfile, which has no key path")
	want(t, ext.Extract(t, `{"call": "docker_build", "arg": "ref"}`, accepttest.File("skaffold.yaml", skaffoldBase)), "error: call reads a Tiltfile")
	want(t, ext.Extract(t, `{"list": "profiles"}`, accepttest.File("ci/Tiltfile.dev", "x = 1\n")), "error: no profiles to list")
	want(t, ext.Extract(t, `{"tool": "skaffold", "key": "build.artifacts[*].image"}`, accepttest.File("dev.yaml", skaffoldBase)), "dev.yaml:5=api", "dev.yaml:9=web")
}

// A name of 1024 bytes loads and one of 1025 does not, for a profile, a
// call, an arg, a where key and a where value; and the reply that gives
// no value names what the entry reads, a key, a call's arg or a list.
// Planted breaks: checkProfiles refusing a name of 1024 bytes; nothing
// naming the first file when there are two.
func TestNamesAndWhatAnEntryReads(t *testing.T) {
	long, longer := strings.Repeat("a", maxName), strings.Repeat("a", maxName+1)
	for _, f := range []string{
		`{"key": "a", "profiles": ["%s"]}`,
		`{"call": "%s", "arg": "a"}`,
		`{"call": "f", "arg": "%s"}`,
		`{"call": "f", "arg": "a", "where": [{"key": "%s", "value": "x"}]}`,
		`{"call": "f", "arg": "a", "where": [{"key": "b", "value": "%s"}]}`,
	} {
		if _, err := parseSpec([]byte(strings.Replace(f, "%s", long, 1))); err != nil {
			t.Errorf("%s of %d bytes: %v", f, maxName, err)
		}
		if _, err := parseSpec([]byte(strings.Replace(f, "%s", longer, 1))); err == nil {
			t.Errorf("%s of %d bytes loads", f, maxName+1)
		}
	}
	empty := "apiVersion: skaffold/v4beta14\nkind: Config\n"
	for spec, want := range map[string]string{
		`{"key": "build.artifacts[*].image"}`: `skaffold.yaml gives no value of the key "build.artifacts[*].image"`,
		`{"list": "images"}`:                  "skaffold.yaml gives no value of the images to list",
	} {
		if got := strings.Join(shown(ext.Extract(t, spec, accepttest.File("skaffold.yaml", empty))), " "); !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want %q", spec, got, want)
		}
	}
	two := ext.Extract(t, `{"key": "build.artifacts[*].image"}`, accepttest.File("skaffold.yaml", empty), accepttest.File("skaffold-dev.yaml", empty))
	if got := strings.Join(shown(two), " "); !strings.Contains(got, "the 2 files give no value") {
		t.Errorf("two files: got %q", got)
	}
}
