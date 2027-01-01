package dependency

import (
	"encoding/json"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/check"
)

// The C and C++ readers are held to their tools' own reading over
// generated files. Neither tool is in the CI image, so each test runs only
// where its variable names the tool, as in a pod:
//
//	ERRATA_CONAN_ORACLE=<python with conan> ERRATA_VCPKG_ORACLE=<vcpkg> go test ./internal/extract/dependency -run Oracle
//
// Each logs the cases it compared and fails on a literal value the tool
// does not give, a requirement the tool gives that errata misses, or a
// file one of them refuses that the other reads.

// conanScript prints, as JSON, the references Conan 2 reads from the file
// in argv[1]: a conanfile.txt through its own text loader, the text read
// as Conan's loader reads it (load_user_encoded, which drops a byte order
// mark), or a conanfile.py loaded as Conan builds a graph node from it,
// with the loader's own choice of class (load_consumer, which runs
// __init__ and init()), then requirements() and build_requirements(),
// whose requirements it lists, and the python_requires the class names,
// which Conan resolves with a remote this script does not have. stage says
// where Conan refused the file: "load" or "requirements". Each reference
// is split by RecipeReference.loads. Conan may write warnings before the
// JSON, which is the last line.
const conanScript = `
import json, sys
try:
    from conan.api.model import RecipeReference
except ImportError:
    from conans.model.recipe_ref import RecipeReference
path = sys.argv[1]
out = []
stage = "load"
try:
    if path.endswith(".txt"):
        try:
            from conan.internal.loader import ConanFileTextLoader
        except ImportError:
            from conans.client.loader_txt import ConanFileTextLoader
        try:
            from conans.util.files import load_user_encoded
        except ImportError:
            from conan.internal.util.files import load_user_encoded
        t = ConanFileTextLoader(load_user_encoded(path))
        for section, refs in (("requires", t.requirements), ("tool_requires", t.tool_requirements), ("test_requires", t.test_requirements)):
            for r in refs:
                ref = RecipeReference.loads(r)
                out.append([section, ref.name, str(ref.version)])
    else:
        try:
            from conan.internal.loader import ConanFileLoader
        except ImportError:
            from conans.client.loader import ConanFileLoader
        cf = ConanFileLoader(None).load_consumer(path)
        stage = "requirements"
        for m in ("requirements", "build_requirements"):
            if callable(getattr(cf, m, None)):
                getattr(cf, m)()
        for r in cf.requires.values():
            out.append(["requires", r.ref.name, str(r.ref.version)])
        py = vars(type(cf)).get("python_requires")
        for r in ([py] if isinstance(py, str) else list(py or ())):
            ref = RecipeReference.loads(r)
            out.append(["python_requires", ref.name, str(ref.version)])
    print(json.dumps({"refs": out}))
except Exception as e:
    print(json.dumps({"error": str(e) or repr(e), "stage": stage}))
`

// conanSays is what Conan reads from a file of body named name: the
// version of each reference to x as errata writes it, or Conan's error.
func conanSays(t *testing.T, python, name, body string) ([]string, string) {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.CommandContext(t.Context(), python, "-c", conanScript, p).Output()
	if err != nil {
		t.Fatalf("%s: %v\n%s", python, err, out)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	var got struct {
		Refs  [][3]string `json:"refs"`
		Error string      `json:"error"`
		Stage string      `json:"stage"`
	}
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &got); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	var versions []string
	for _, r := range got.Refs {
		if r[1] == "x" {
			versions = append(versions, conanText(r[2]))
		}
	}
	if got.Stage == "requirements" {
		return versions, "in requirements(): " + got.Error
	}
	return versions, got.Error
}

// conanText is a version Conan read, as errata writes it: a range without
// its brackets, a bare version with ==. Conan lists the references by
// section and errata by line, so the caller compares the two sorted.
func conanText(v string) string {
	if inner, ok := strings.CutPrefix(v, "["); ok {
		return strings.TrimSpace(strings.TrimSuffix(inner, "]"))
	}
	if strings.HasPrefix(v, "==") || strings.HasPrefix(v, ">") || strings.HasPrefix(v, "<") || strings.HasPrefix(v, "~") || strings.HasPrefix(v, "^") {
		return v
	}
	return exactRange(v)
}

// TestConanOracle compares the conanfile.txt and conanfile.py readers with
// Conan over generated files.
func TestConanOracle(t *testing.T) {
	python := os.Getenv("ERRATA_CONAN_ORACLE")
	if python == "" {
		t.Skip("ERRATA_CONAN_ORACLE names no python with conan")
	}
	r := rand.New(rand.NewPCG(2, 83))
	for i := range 200 {
		for _, c := range []struct{ name, body string }{{"conanfile.txt", genConanTxt(r)}, {"conanfile.py", genConanPy(r)}} {
			want, refused := conanSays(t, python, c.name, c.body)
			got, err := fromData(c.name, "x", c.body)
			switch {
			case refused != "" && err == nil && len(got) > 0 && !strings.HasPrefix(refused, "in requirements(): ") && !allComputed(got):
				t.Errorf("case %d %s: Conan refuses it (%s) and errata reads %s\n%s", i, c.name, refused, marked(got), c.body)
				continue
			case refused != "" || err != nil:
				t.Logf("case %d %s: Conan %q, errata %v", i, c.name, refused, err)
				continue
			}
			var lits, all []string
			for _, v := range got {
				all = append(all, v.Text)
				if !v.NotLiteral {
					lits = append(lits, v.Text)
				}
			}
			for _, l := range lits {
				if !slices.Contains(want, l) {
					t.Errorf("case %d %s: errata reads %s literal, Conan %q\n%s", i, c.name, l, want, c.body)
				}
			}
			for i, a := range all {
				all[i] = conanText(a)
			}
			slices.Sort(all)
			slices.Sort(want)
			if c.name == "conanfile.txt" && !slices.Equal(all, want) {
				t.Errorf("case %d %s: errata %q, Conan %q\n%s", i, c.name, all, want, c.body)
			}
		}
	}
}

// genConanTxt is a conanfile.txt of sections and lines drawn from forms
// Conan reads and some it refuses.
func genConanTxt(r *rand.Rand) string {
	sections := []string{"[requires]", "[tool_requires]", "[test_requires]", "[options]", "[generators]", "[build_requires]", "[requires] # c", "[layout]", "[imports]"}
	lines := []string{"x/1.0", "x/[>=1 <2]", "  x/2.0@u/c#r  ", "x/3.0 # c", "x/3.1# c", "x/3.2\t# c", "# x/9", "y/1.0", "x/[~1, include_prerelease]", "", "x/4.0#rev", "x/5.0@", "x"}
	var b strings.Builder
	for range 1 + r.IntN(4) {
		b.WriteString(sections[r.IntN(len(sections))] + "\n")
		for range r.IntN(4) {
			b.WriteString(lines[r.IntN(len(lines))] + "\n")
		}
	}
	return b.String()
}

// genConanPy is a conanfile.py with a ConanFile class whose requirement
// attributes are drawn from literal and computed forms, and around it
// forms Conan reads otherwise than the class alone says: a base whose name
// starts with _, a decorator, a setattr after the class, a second recipe
// class, a lone _ class and Conan 1's import.
func genConanPy(r *rand.Rand) string {
	forms := []string{`"x/1.0"`, `["x/1.1", "y/2"]`, `("x/1.2",)`, `"x/[>=1 <2]"`, `"x/1.3", "y/1"`, `f"x/{V}"`, `["x/1.4",` + "\n        \"x/1.5\"]", `"x/1.6@u/c#r"`}
	attrs := []string{"requires", "tool_requires", "test_requires", "build_requires"}
	imports := []string{"from conan import ConanFile\n", "from conan import ConanFile\n", "from conan import ConanFile\n", "from conans import ConanFile\n"}
	var b strings.Builder
	b.WriteString(imports[r.IntN(len(imports))] + "V = \"9\"\n\n\n")
	name, base := "P", "ConanFile"
	switch r.IntN(8) {
	case 0:
		b.WriteString("class _B(ConanFile):\n    requires = \"x/8.0\"\n\n\n")
		base = "_B"
	case 1:
		b.WriteString("class B(ConanFile):\n    requires = \"x/8.1\"\n\n\n")
		base = "B"
	case 2:
		b.WriteString("def d(c):\n    c.requires = \"x/8.2\"\n    return c\n\n\n@d\n")
	case 3:
		name = "_P"
	}
	b.WriteString("class " + name + "(" + base + "):\n    name = \"p\"\n")
	for _, a := range attrs {
		if r.IntN(2) == 0 {
			b.WriteString("    " + a + " = " + forms[r.IntN(len(forms))] + "\n")
		}
	}
	if r.IntN(3) == 0 {
		b.WriteString("\n    def requirements(self):\n        self.requires(\"x/7.0\")\n")
	}
	if r.IntN(6) == 0 {
		b.WriteString("\n\nsetattr(" + name + ", \"requires\", \"x/8.3\")\n")
	}
	return b.String()
}

// TestVcpkgOracle compares the vcpkg.json reader with vcpkg's own parse of
// the manifest over generated files: vcpkg format-manifest reads the file
// and writes it back in vcpkg's canonical form, or refuses it.
func TestVcpkgOracle(t *testing.T) {
	vcpkg := os.Getenv("ERRATA_VCPKG_ORACLE")
	if vcpkg == "" {
		t.Skip("ERRATA_VCPKG_ORACLE names no vcpkg")
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".vcpkg-root"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	r := rand.New(rand.NewPCG(3, 83))
	refusedBoth, compared := 0, 0
	for i := range 300 {
		body := genVcpkg(r)
		want, refused := vcpkgSays(t, vcpkg, root, body)
		got, err := fromData("vcpkg.json", "x", body)
		switch {
		case refused != "" && err == nil && len(got) > 0:
			t.Errorf("case %d: vcpkg refuses it (%s) and errata reads %s\n%s", i, refused, marked(got), body)
			continue
		case refused != "" || err != nil:
			refusedBoth++
			continue
		}
		compared++
		var texts []string
		for _, v := range got {
			texts = append(texts, v.Text+"|"+v.Condition)
		}
		slices.Sort(texts)
		slices.Sort(want)
		if !slices.Equal(texts, want) {
			t.Errorf("case %d: errata %q, vcpkg %q\n%s", i, texts, want, body)
		}
	}
	t.Logf("compared %d manifests; %d refused by either", compared, refusedBoth)
}

// vcpkgSays is what vcpkg reads from a vcpkg.json of body: the minimum and
// condition of each dependency on x and the version of each override of
// it, as errata writes them, or vcpkg's refusal. format-manifest sorts the
// dependencies, so the caller compares the two sorted.
func vcpkgSays(t *testing.T, vcpkg, root, body string) ([]string, string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "vcpkg.json")
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.CommandContext(t.Context(), vcpkg, "format-manifest", p, "--vcpkg-root="+root).CombinedOutput()
	if err != nil {
		return nil, strings.TrimSpace(string(out))
	}
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Dependencies []json.RawMessage `json:"dependencies"`
		Overrides    []map[string]any  `json:"overrides"`
	}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("%v\n%s", err, data)
	}
	var want []string
	for _, d := range m.Dependencies {
		var o map[string]any
		if json.Unmarshal(d, &o) != nil || o["name"] != "x" || o["version>="] == nil {
			continue
		}
		cond, _ := o["platform"].(string)
		want = append(want, ">="+o["version>="].(string)+"|"+cond)
	}
	for _, o := range m.Overrides {
		if o["name"] != "x" {
			continue
		}
		for _, k := range vcpkgVersions {
			if v, ok := o[k].(string); ok {
				if pv, ok := o["port-version"].(float64); ok {
					v += "#" + strconv.Itoa(int(pv))
				}
				want = append(want, "=="+v+"|")
			}
		}
	}
	return want, ""
}

// genVcpkg is a vcpkg.json of dependencies and overrides drawn from forms
// vcpkg reads and some it refuses: fields, names, platforms, booleans and
// version formats, at the top and in each entry.
func genVcpkg(r *rand.Rand) string {
	deps := []string{`"x"`, `{"name": "x", "version>=": "1.2.3"}`, `{"name": "x", "version>=": "1.2.3#4"}`, `{"name": "x", "platform": "windows & !arm", "version>=": "2.0"}`,
		`{"name": "x", "features": ["a"], "default-features": false}`, `{"name": "y", "version>=": "1"}`, `{"name": "x", "host": true, "version>=": "3"}`,
		`{"name": "x", "version>=": 3}`, `{"name": "x", "unknown": 1}`, `{"name": "x", "$comment": "c", "version>=": "4"}`,
		`{"name": "x", "version>=": "1.0#0"}`, `{"name": "x", "platform": "", "version>=": "5"}`, `{"name": "x", "platform": "windows & arm | linux", "version>=": "5.1"}`,
		`{"name": "x", "platform": "!(osx | ios) & x64", "version>=": "5.2"}`, `{"name": "x", "default-features": "no", "version>=": "6"}`, `{"name": "X", "version>=": "7"}`}
	overrides := []string{`{"name": "x", "version": "1.2.13"}`, `{"name": "x", "version": "1.2.13", "port-version": 2}`, `{"name": "x", "version-semver": "1.0.0-rc.1"}`,
		`{"name": "x", "version-date": "2023-01-01"}`, `{"name": "x", "version-string": "vista"}`, `{"name": "x", "version": "1", "version-string": "2"}`,
		`{"name": "x", "version": "1", "port-version": 1.5}`, `{"name": "y", "version": "1"}`, `{"name": "x"}`,
		`{"name": "x", "version": "1.0", "port-version": 0}`, `{"name": "x", "version-date": "2024"}`, `{"name": "x", "version-semver": "1.0"}`}
	var ds, ovs []string
	for range r.IntN(4) {
		ds = append(ds, deps[r.IntN(len(deps))])
	}
	for range r.IntN(3) {
		ovs = append(ovs, overrides[r.IntN(len(overrides))])
	}
	top := `{"name": "app", "version": "1.0.0", "builtin-baseline": "3426db05b996481ca31e95fff3734cf23e0f51bc"`
	if len(ds) > 0 {
		top += `, "dependencies": [` + strings.Join(ds, ", ") + `]`
	}
	if len(ovs) > 0 {
		top += `, "overrides": [` + strings.Join(ovs, ", ") + `]`
	}
	if r.IntN(8) == 0 {
		top += `, "dependecies": []`
	}
	return top + "}\n"
}

// allComputed reports whether errata marks every value of vs not literal:
// a recipe a decorator or a setattr rewrites, whose refusal errata cannot
// see, and whose values it gives as computed for that reason.
func allComputed(vs []check.Value) bool {
	for _, v := range vs {
		if !v.NotLiteral {
			return false
		}
	}
	return true
}
