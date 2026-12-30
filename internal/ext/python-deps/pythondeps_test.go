package pythondeps

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// ext is the plugin under test, each reply read as errata reads it.
var ext = accepttest.Plugin{Respond: Respond, MaxBytes: 1 << 20}

// tb is what the helpers need of a test, which a rapid.T has too.
type tb interface {
	Helper()
	Fatal(args ...any)
	Fatalf(format string, args ...any)
}

// cells is a reply written out: each value as file:line=text, with
// " (not literal)" and " [condition]" when they apply, or the error or the
// reason for no value.
func cells(r wire.ExtractReply) []string {
	switch {
	case r.Error != nil:
		return []string{"error: " + *r.Error}
	case r.NoValue != nil:
		return []string{"no value: " + *r.NoValue}
	}
	var out []string
	for _, v := range r.Values {
		c := v.File + ":" + strconv.Itoa(v.Line) + "=" + *v.Text
		if v.NotLiteral {
			c += " (not literal)"
		}
		if v.Condition != nil {
			c += " [" + *v.Condition + "]"
		}
		out = append(out, c)
	}
	return out
}

// read is the cells of the package name over files.
func read(t tb, name string, files ...wire.File) string {
	t.Helper()
	return strings.Join(cells(ext.Extract(t, `{"name":"`+name+`"}`, files...)), "\n")
}

// expectCells fails the test unless the package name over files reads
// want, or, for a want that starts with "error: " or "no value: ", a reply
// that starts so and holds the rest.
func expectCells(t *testing.T, name, want string, files ...wire.File) {
	t.Helper()
	got := read(t, name, files...)
	for _, prefix := range []string{"error: ", "no value: "} {
		if rest, ok := strings.CutPrefix(want, prefix); ok {
			if !strings.HasPrefix(got, prefix) || !strings.Contains(got, rest) {
				t.Errorf("%s\ngot  %q\nwant %q", name, got, want)
			}
			return
		}
	}
	if got != want {
		t.Errorf("%s\ngot  %q\nwant %q", name, got, want)
	}
}

// describe offers protocol 1 and the plugin chooses it, naming its one
// field; offered only another, it answers with the version it speaks.
// Planted break: fields leaving name optional.
func TestDescribeChoosesProtocol1(t *testing.T) {
	var reply wire.DescribeReply
	if err := json.Unmarshal(ext.Send(t, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: []int{1, 2}}), &reply); err != nil {
		t.Fatal(err)
	}
	if reply.Protocol != 1 || reply.Name != "python-deps" || reply.Where != wire.WhereFiles || len(reply.Fields) != 1 || reply.Fields[0].Name != "name" || !reply.Fields[0].Required {
		t.Fatalf("describe: %+v", reply)
	}
	var v wire.Version
	if err := json.Unmarshal(ext.Send(t, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: []int{2}}), &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Protocols) != 1 || v.Protocols[0] != 1 {
		t.Fatalf("offered 2 alone: %+v", v)
	}
}

// A spec is refused for what it cannot read, each naming the reason; one
// that builds is written back as it came, with a description that says
// some values are not literal. Planted breaks: parseSpec passing an empty
// name; isNameByte passing a blank.
func TestASpecIsRefusedForWhatItCannotRead(t *testing.T) {
	for spec, want := range map[string]string{
		`{}`:                         "name is required",
		`{"name":""}`:                "name is empty",
		`{"name":"num py"}`:          "holds letters, digits",
		`{"name":"numpy>=1"}`:        "holds letters, digits",
		`{"name":1}`:                 "name",
		`{"name":"numpy","bogus":1}`: "bogus",
		`{"name":"` + strings.Repeat("n", maxName+1) + `"}`: "over the limit",
	} {
		b := ext.Build(t, spec)
		if b.Error == nil || !strings.Contains(*b.Error, want) {
			t.Errorf("%.40s: built %+v, want a refusal naming %q", spec, b, want)
		}
	}
	b := ext.Build(t, `{"name":"Zope.Interface"}`)
	if b.Error != nil || string(b.Spec) != `{"name":"Zope.Interface"}` || !b.Description.NotLiteral {
		t.Fatalf("built %s %+v", b.Spec, b.Description)
	}
}

// Names compare as PEP 503 folds them, in every file: a run of -, _ and .
// is one -, and case does not count. Planted break: spec.is comparing the
// names as written.
func TestNamesFoldAsPEP503(t *testing.T) {
	expectCells(t, "Zope.Interface", "Pipfile:2=>=5\nsetup.cfg:3=>=5",
		accepttest.File("Pipfile", "[packages]\nzope_interface = \">=5\"\n"),
		accepttest.File("setup.cfg", "[options]\ninstall_requires =\n    ZOPE--interface>=5\n"))
}

// A Pipfile's entry reads as the range pipenv hands pip: a string as
// written, a bare version as ==, "*" and a table with no version as any
// version, not literal, and a git, path or file entry as its location, not
// literal. Planted breaks: pipenvVersion leaving "*" literal; location
// passing over git.
func TestAPipfileEntryReadsAsPipenvReadsIt(t *testing.T) {
	expectCells(t, "numpy", strings.Join([]string{
		"Pipfile:2=>=1.26",
		"Pipfile:4===1.26.4",
	}, "\n"), accepttest.File("Pipfile", "[packages]\nnumpy = \">=1.26\"\n[dev-packages]\nnumpy = {version = \"1.26.4\", extras = [\"x\"]}\n"))
	for entry, want := range map[string]string{
		`"*"`:                                   "Pipfile:2=* (not literal)",
		`"1.26"`:                                "Pipfile:2===1.26",
		`"===1.26"`:                             "Pipfile:2====1.26 (not literal)",
		`{extras = ["x"]}`:                      "Pipfile:2=* (not literal)",
		`{git = "https://g/n.git", ref = "v1"}`: "Pipfile:2=https://g/n.git (not literal)",
		`{path = ".", editable = true}`:         "Pipfile:2=. (not literal)",
		`{file = "https://x/n-1.0.tar.gz"}`:     "Pipfile:2=https://x/n-1.0.tar.gz (not literal)",
		`{version = "~=1.26", index = "pypi"}`:  "Pipfile:2=~=1.26",
	} {
		expectCells(t, "numpy", want, accepttest.File("Pipfile", "[packages]\nnumpy = "+entry+"\n"))
	}
	expectCells(t, "numpy", "error: Pipfile: line 2: ", accepttest.File("Pipfile", "[packages]\nnumpy = {version = \"1\", commit = \"x\"}\n"))
	expectCells(t, "numpy", "error: Pipfile: line 2: ", accepttest.File("Pipfile", "[packages]\nzope.interface = \"*\"\nnumpy = \"*\"\n"))
	expectCells(t, "numpy", "no value: no file names the package numpy; read Pipfile", accepttest.File("Pipfile", "[packages]\nscipy = \"*\"\n"))
}

// A Pipfile.lock's default and develop entries read as the version pipenv
// pinned, without its ==, and a lock of a pipfile-spec other than 6 is
// refused, naming the file. Planted break: lockEntry keeping the ==.
func TestAPipfileLockReadsThePinnedVersion(t *testing.T) {
	lock := "{\n  \"_meta\": {\"pipfile-spec\": 6},\n  \"default\": {\"numpy\": {\"version\": \"==1.26.4\"}},\n  \"develop\": {\n    \"NumPy\": {\"version\": \"==1.26.3\"}\n  }\n}\n"
	expectCells(t, "numpy", "Pipfile.lock:3=1.26.4\nPipfile.lock:5=1.26.3", accepttest.File("Pipfile.lock", lock))
	expectCells(t, "numpy", `error: Pipfile.lock: line 2: _meta.pipfile-spec is "7"`, accepttest.File("Pipfile.lock", strings.Replace(lock, "6}", "7}", 1)))
	expectCells(t, "numpy", "error: Pipfile.lock: line 1: the lock has no _meta.pipfile-spec", accepttest.File("Pipfile.lock", "{\"default\": {}}\n"))
}

// A conda environment file's dependencies read as match specs, the pip
// list's as PEP 508: a match spec is a PEP 440 range only in the forms
// that mean the same, =X as ==X.*, its channel the condition; a build
// string, an alternation and any other form are as written and not
// literal; a dependencies or pip that is no list is refused. Planted
// breaks: condaRange turning =X into ==X; withChannel leaving the channel
// out; condaList passing a string.
func TestACondaEnvironmentReadsItsMatchSpecs(t *testing.T) {
	env := strings.Join([]string{
		"name: app",
		"channels: [conda-forge]",
		"dependencies:",
		"  - numpy=1.26",
		"  - conda-forge::numpy>=1.26,<2",
		"  - numpy==1.26.4",
		"  - numpy=1.26=py312_0",
		"  - numpy 1.26|1.27",
		"  - numpy",
		"  - pip:",
		"      - numpy>=1.26  # a comment",
		"      - numpy @ https://x/n.whl",
		"",
	}, "\n")
	expectCells(t, "numpy", strings.Join([]string{
		"environment.yml:4===1.26.*",
		"environment.yml:5=>=1.26,<2 [channel conda-forge]",
		"environment.yml:6===1.26.4",
		"environment.yml:7==1.26=py312_0 (not literal)",
		"environment.yml:8=1.26|1.27 (not literal)",
		"environment.yml:11=>=1.26",
		"environment.yml:12=https://x/n.whl (not literal)",
	}, "\n"), accepttest.File("environment.yml", env))
	expectCells(t, "numpy", "environment.yaml:2=<2", accepttest.File("environment.yaml", "dependencies:\n  - numpy<2\n"))
	expectCells(t, "numpy", "error: environment.yml: ", accepttest.File("environment.yml", "dependencies:\n  - [numpy]\n"))
	expectCells(t, "numpy", "error: environment.yml: line 1: dependencies is a string, not a list", accepttest.File("environment.yml", "dependencies: numpy\n"))
	expectCells(t, "numpy", "error: environment.yml: line 2: pip is a string, not a list", accepttest.File("environment.yml", "dependencies:\n  - pip: numpy\n"))
}

// A pixi.toml's [dependencies] read as match specs and its
// [pypi-dependencies] as PEP 440, a table's version as written, its
// channel the condition, and a git, path or url entry as its location, not
// literal. Planted breaks: pixiConda reading a table's build as literal;
// pixiConda leaving a built entry's channel out.
func TestAPixiManifestReadsItsDependencies(t *testing.T) {
	manifest := strings.Join([]string{
		"[workspace]",
		"name = \"app\"",
		"[dependencies]",
		"numpy = \">=1.26,<2\"",
		"[pypi-dependencies]",
		"NumPy = { version = \"==1.26.4\" }",
		"",
	}, "\n")
	expectCells(t, "numpy", "pixi.toml:4=>=1.26,<2\npixi.toml:6===1.26.4", accepttest.File("pixi.toml", manifest))
	for entry, want := range map[string]string{
		`"1.26.*"`: "pixi.toml:2=1.26.* (not literal)",
		`"*"`:      "pixi.toml:2=* (not literal)",
		`{ version = "=1.26", channel = "conda-forge" }`:          "pixi.toml:2===1.26.* [channel conda-forge]",
		`{ version = ">=1.26", build = "py312*" }`:                "pixi.toml:2=>=1.26 (not literal)",
		`{ version = ">=1.26", build = "py312*", channel = "c" }`: "pixi.toml:2=>=1.26 (not literal) [channel c]",
		`{ git = "https://g/n.git" }`:                             "pixi.toml:2=https://g/n.git (not literal)",
	} {
		expectCells(t, "numpy", want, accepttest.File("pixi.toml", "[dependencies]\nnumpy = "+entry+"\n"))
	}
}

// A pixi.lock reads as the version of each package that names the
// package, a conda archive's from its file name, in the lock layouts 6 and
// 7; another layout is refused. A version YAML reads as a number, such as
// an unquoted 1.10, is refused, as rattler refuses it ("invalid type:
// floating point 1.1, expected a string"), in a conda entry and a PyPI one,
// and so is a PyPI version that is no PEP 440 version. Planted breaks:
// readPixiLock passing version 5; pixiLockedConda and pixiLockedPyPI taking
// a number's text; pixiLockedPyPI taking any version.
func TestAPixiLockReadsTheResolvedVersions(t *testing.T) {
	lock := strings.Join([]string{
		"version: 6",
		"packages:",
		"- conda: https://conda.anaconda.org/conda-forge/linux-64/numpy-1.26.4-py312h8753938_0.conda",
		"  sha256: 00",
		"- pypi: https://files.pythonhosted.org/packages/numpy-1.26.3.tar.gz",
		"  name: NumPy",
		"  version: 1.26.3",
		"",
	}, "\n")
	expectCells(t, "numpy", "pixi.lock:3=1.26.4\npixi.lock:7=1.26.3", accepttest.File("pixi.lock", lock))
	expectCells(t, "numpy", `error: pixi.lock: line 1: the lock's version is "5"`, accepttest.File("pixi.lock", strings.Replace(lock, "version: 6", "version: 5", 1)))
	conda := "version: 6\npackages:\n- conda: https://conda.anaconda.org/conda-forge/linux-64/numpy-1.20.0-py312h8753938_0.conda\n  name: numpy\n  version: 1.20\n"
	expectCells(t, "numpy", "error: pixi.lock: line 5: version is a number, not a string", accepttest.File("pixi.lock", conda))
	expectCells(t, "numpy", "error: pixi.lock: line 7: version is a number, not a string", accepttest.File("pixi.lock", strings.Replace(lock, "version: 1.26.3", "version: 1.10", 1)))
	// rattler holds a PyPI entry's version to PEP 440 ("expected version to
	// start with a number").
	for _, v := range []string{"yes", "1:20", "1.2e", "'1,2'", "1 2", "1.0+", "1..0"} {
		expectCells(t, "numpy", "error: pixi.lock: line 7: the version ", accepttest.File("pixi.lock", strings.Replace(lock, "version: 1.26.3", "version: "+v, 1)))
	}
	for _, v := range []string{"1!2.0.1", "2.1.0+cu121", "1.0rc1.post2.dev3", "1.0RC1"} {
		expectCells(t, "numpy", "pixi.lock:3=1.26.4\npixi.lock:7="+v, accepttest.File("pixi.lock", strings.Replace(lock, "version: 1.26.3", "version: "+v, 1)))
	}
}

// A version of one or two numbers is written out to three (writtenOut),
// alone, with an epoch or a local version, or after <= or >, since PEP 440
// and conda compare 1.26 as 1.26.0; any other clause stays as written, a
// wildcard among them.
// Planted breaks: threeNumbers adding one zero only; shortClause missing
// <=; shortVersion dropping the local version.
func TestAShortVersionIsWrittenOut(t *testing.T) {
	pdm := func(v string) wire.File {
		return accepttest.File("pdm.lock", "[metadata]\nlock_version = \"4.5.0\"\n\n[[package]]\nname = \"numpy\"\nversion = \""+v+"\"\n")
	}
	for v, want := range map[string]string{
		"1.26": "1.26.0", "2": "2.0.0", "1!2.0": "1!2.0.0", "1.26+cpu": "1.26.0+cpu",
		"1.26.4": "1.26.4", "1.26rc1": "1.26rc1", "1.26.post1": "1.26.post1",
	} {
		expectCells(t, "numpy", "pdm.lock:6="+want, pdm(v))
	}
	expectCells(t, "numpy", "Pipfile.lock:1=1.26.0", accepttest.File("Pipfile.lock", `{"_meta": {"pipfile-spec": 6}, "default": {"numpy": {"version": "==1.26"}}}`+"\n"))
	expectCells(t, "numpy", "Pipfile:2===1.26", accepttest.File("Pipfile", "[packages]\nnumpy = \"1.26\"\n"))
	cfg := func(r string) wire.File {
		return accepttest.File("setup.cfg", "[options]\ninstall_requires = numpy"+r+"\n")
	}
	expectCells(t, "numpy", "setup.cfg:2=<=1.26.0,>1.0.0", cfg("<=1.26,>1"))
	expectCells(t, "numpy", "setup.cfg:2=>=1.26,<2,!=1.5,~=1.2,==1.3", cfg(">=1.26,<2,!=1.5,~=1.2,==1.3"))
	expectCells(t, "numpy", "setup.cfg:2===1.*", cfg("==1.*"))
	expectCells(t, "numpy", "setup.cfg:3=>%(v)s (not literal)", accepttest.File("setup.cfg", "[options]\nv = 1\ninstall_requires = numpy>%(v)s\n"))
	expectCells(t, "numpy", "pixi.lock:3=1.26.0", accepttest.File("pixi.lock", "version: 6\npackages:\n- conda: https://conda.anaconda.org/conda-forge/linux-64/numpy-1.26-py312h8753938_0.conda\n  sha256: 00\n"))
}

// A pdm.lock reads as the version of each [[package]] that names the
// package, in the lock_version PDM reads, and another is refused. Planted
// break: pdmLockVersion passing major 5.
func TestAPDMLockReadsTheResolvedVersions(t *testing.T) {
	lock := "[metadata]\nlock_version = \"4.5.0\"\n\n[[package]]\nname = \"scipy\"\nversion = \"1.14.0\"\n\n[[package]]\nname = \"NumPy\"\nversion = \"1.26.4\"\n"
	expectCells(t, "numpy", "pdm.lock:10=1.26.4", accepttest.File("pdm.lock", lock))
	expectCells(t, "numpy", "pdm.lock:10=1.26.4", accepttest.File("pdm.lock", strings.Replace(lock, "4.5.0", "4.0", 1)))
	for _, v := range []string{"5.0.0", "4.7.0", "3.0.0"} {
		expectCells(t, "numpy", "error: pdm.lock: line 2: ", accepttest.File("pdm.lock", strings.Replace(lock, "4.5.0", v, 1)))
	}
}

// A setup.cfg reads [options] install_requires and each key of
// [options.extras_require] as setuptools does: a key in any case and with
// - for _, a value one requirement a line, or split at ; on one line, a %
// value not literal, and a value a build refuses refused. Planted breaks:
// view leaving the key's case; cfgChunks splitting a multi-line value at ;;
// nextLine stripping as Go does.
func TestASetupCfgReadsItsRequirements(t *testing.T) {
	cfg := strings.Join([]string{
		"[metadata]",
		"name = app",
		"[options]",
		"Install-Requires =",
		"    requests",
		"    # a comment",
		"    numpy>=1.26; python_version<'3.13'",
		"[options.extras_require]",
		"fast = scipy; numpy (>=1.26.4)",
		"",
	}, "\n")
	expectCells(t, "numpy", "setup.cfg:7=>=1.26\nsetup.cfg:9=>=1.26.4", accepttest.File("setup.cfg", cfg))
	// Python strips \x1c as white space, so the line below reads empty.
	expectCells(t, "numpy", "setup.cfg:4=>=1", accepttest.File("setup.cfg", "[options]\ninstall_requires =\n    \x1c\n    numpy>=1\n"))
	expectCells(t, "numpy", "setup.cfg:3=>=%(v)s (not literal)", accepttest.File("setup.cfg", "[options]\nv = 1.26\ninstall_requires = numpy>=%(v)s\n"))
	expectCells(t, "numpy", "setup.cfg:2=file: requirements.txt (not literal)", accepttest.File("setup.cfg", "[options]\ninstall_requires = file: requirements.txt\n"))
	expectCells(t, "numpy", "error: setup.cfg: line 2: ", accepttest.File("setup.cfg", "[options]\ninstall_requires = numpy; python_version<'3.13'\n"))
	expectCells(t, "numpy", "error: setup.cfg: line 1: ", accepttest.File("setup.cfg", "install_requires = numpy\n"))
}

// A value of several lines splits at every line end Python's str.splitlines
// takes, as setuptools 84.2 splits it, and not only at the \n configparser
// joined its lines with. A value of one line splits at ; alone, so
// numpy\f>=1.0 there is one requirement, which packaging refuses, since its
// tokenizer skips no white space but blanks and tabs. Planted breaks:
// pyLineBreak leaving out \x85; cfgOddSpace passing \f; cfgValid taking a
// name that starts with -.
func TestASetupCfgValueSplitsAtPythonsLineEnds(t *testing.T) {
	for _, sep := range []string{"\v", "\f", "\x1c", "\x1d", "\x1e", "\u0085", "\u2028", "\u2029"} {
		expectCells(t, "numpy", "setup.cfg:3=>=1", accepttest.File("setup.cfg", "[options]\ninstall_requires =\n    scipy<2"+sep+"numpy>=1\n"))
		// setuptools reads numpy and >=1.0, which is no requirement.
		expectCells(t, "numpy", "error: setup.cfg: line 3: ", accepttest.File("setup.cfg", "[options]\ninstall_requires =\n    numpy"+sep+">=1.0\n"))
	}
	expectCells(t, "numpy", "error: setup.cfg: line 2: ", accepttest.File("setup.cfg", "[options]\ninstall_requires = numpy\f>=1.0\n"))
	// A name starts with a letter or a digit.
	expectCells(t, "numpy", "error: setup.cfg: line 3: ", accepttest.File("setup.cfg", "[options]\ninstall_requires =\n    -e\n    numpy>=1\n"))
	expectCells(t, "numpy", "error: setup.cfg: line 2: ", accepttest.File("setup.cfg", "[options]\ninstall_requires = _a; numpy>=1\n"))
}

// A specifier setuptools refuses makes the file refused, and one it takes
// reads as written: a .* or a local label only after == and !=, ~= with two
// release numbers or more, a version that starts with a digit, a v or an
// epoch, and the spellings packaging's Specifier takes in any case.
// Planted breaks: cfgClause taking .* after >=, ~= with one number, and a
// local label after >=.
func TestASetupCfgSpecifierIsHeldToPackaging(t *testing.T) {
	for _, spec := range []string{">=abc", "~=1", ">=1.0.*", ">=1.0+local", "==1.0rc1.*", "===a, >=1", ">=1 <2", "==1.0+", "~=1.*"} {
		expectCells(t, "numpy", "error: setup.cfg: line 2: ", accepttest.File("setup.cfg", "[options]\ninstall_requires = numpy"+spec+"\n"))
	}
	for _, spec := range []string{"==1.0+local", "==1.*", "!=1.0.*", "~=1.2", ">=1.0RC1", "<=1-2", "===foo", ">= 1.0 , <2", ">=v1!2.0.post1.dev3", "==1.0+Ubuntu-1.2", ">1.0a", "<1.0.r", "<2,", "===a,>=1", ">=1.0preview"} {
		expectCells(t, "numpy", "setup.cfg:2="+spec, accepttest.File("setup.cfg", "[options]\ninstall_requires = numpy"+spec+"\n"))
	}
}

// A requirement packaging 26.3's grammar refuses for its marker, its
// extras or a parenthesis makes the file refused, and one it takes reads
// as written. A comment from " #" on is dropped, as setuptools'
// drop_comment drops it, and numpy>=1#c, with no blank before the #, is
// refused. packaging folds only ASCII letters, so ſ is no s and K (U+212A)
// no k. A marker nested past 50 parentheses is refused, though packaging
// reads 400 (cfgMaxDepth). Planted breaks:
// the marker, the extras and the closing parenthesis unchecked; the
// comment kept, and cut at a # with no blank; the specifier matched with
// (?i); an identifier taken with no word boundary after it; a backslash in a quoted string and SpecifierSet's step unchecked;
// the nesting unbounded, and never closed.
func TestASetupCfgRequirementIsHeldToPackagingsGrammar(t *testing.T) {
	file := func(req string) wire.File {
		return accepttest.File("setup.cfg", "[options]\ninstall_requires =\n    "+req+"\n")
	}
	for _, req := range []string{
		"numpy>=1; bogus", "numpy>=1;", "numpy>=1 ; python_version", "numpy>=1; os_name == 'nt' and",
		"numpy>=1; (python_version>'3'", "numpy>=1; python_version>'3' python_version",
		"numpy>=1,<2 ;python_version>'3';os_name=='a'", "numpy>=1; os_name == 'a' OR os_name == 'b'",
		"numpy>=1; 'a' notin os_name", "numpy>=1; os_name <> 'a'", "numpy>=1; os_name == 'a",
		"numpy[x,]>=1", "numpy[,x]>=1", "numpy[x y]>=1", "numpy[-x]>=1", "numpy[x-]>=1", "numpy[x;y]>=1", "numpy[x]]>=1",
		"numpy(>=1", "numpy (>=1", "numpy>=1)", "numpy>=1#c", "numpy>=1\t# c",
		"numpy>=1.0po\u017ft1", "numpy==1.0+\u212a", "numpy>=1; python_version > '3' andos_name=='a'",
		`numpy>=1; os_name == '\x'`, "numpy===a,>=b", "numpy>=1; " + strings.Repeat("(", 51) + "os_name=='a'" + strings.Repeat(")", 51),
	} {
		expectCells(t, "numpy", "error: setup.cfg: line 3: ", file(req))
	}
	for req, want := range map[string]string{
		"numpy[x]>=1": ">=1", "numpy[]>=1": ">=1", "numpy [x] >=1": ">=1", "numpy[x.y_z, a]>=1": ">=1",
		"numpy( >=1 , <2 )": ">=1 , <2", "numpy(>=1);python_version>'3'": ">=1",
		"numpy>=1; python_version >= \"3\" or (os_name=='a')": ">=1", "numpy>=1; 'a' not in os_name": ">=1",
		"numpy>=1; python_version in '3.8 3.9'": ">=1", "numpy>=1; os_name=='a'and extra=='b'": ">=1",
		"numpy>=1 # c": ">=1", "numpy>=1 #c": ">=1", "numpy>=1; os_name == 'a' # c": ">=1",
		"numpy==1.0+ABC": "==1.0+ABC", "numpy @ https://x/n.whl # c": "https://x/n.whl (not literal)",
		"numpy>=1; " + strings.Repeat("(", 50) + "os_name=='a'" + strings.Repeat(")", 50): ">=1",
		"numpy>=1; " + strings.Repeat("(os_name=='a') and ", 60) + "os_name=='a'":         ">=1",
	} {
		expectCells(t, "numpy", "setup.cfg:3="+want, file(req))
	}
}

// A file the kind does not read is refused, naming it and the files it
// reads, as is a file that does not parse, before any value. Planted
// break: read skipping a file it has no row for.
func TestAFileTheKindDoesNotReadIsRefused(t *testing.T) {
	expectCells(t, "numpy", "error: poetry.lock: python-deps reads Pipfile, Pipfile.lock, environment.yml", accepttest.File("Pipfile", "[packages]\nnumpy = \"*\"\n"), accepttest.File("poetry.lock", "[[package]]\n"))
	for file, data := range map[string]string{
		"Pipfile":         "[packages\n",
		"Pipfile.lock":    "{",
		"environment.yml": "dependencies: [\n",
		"pixi.toml":       "[dependencies]\nnumpy = \n",
		"pixi.lock":       "version: 6\n---\nversion: 6\n",
		"pdm.lock":        "[[package]\n",
		"setup.cfg":       "[options\n",
	} {
		expectCells(t, "numpy", "error: "+file+": ", accepttest.File(file, data))
	}
}

// A file whose bytes errata and the tool could read apart is refused, in
// every format, before it is parsed. Planted break: checkBytes passing a
// lone CR.
func TestAFileErrataAndTheToolCouldReadApartIsRefused(t *testing.T) {
	for _, file := range []string{"Pipfile", "Pipfile.lock", "environment.yml", "pixi.toml", "pixi.lock", "pdm.lock", "setup.cfg"} {
		for data, want := range map[string]string{"\n\ra\n": "line 2: the file holds a CR that ends no CRLF", "a\x00\n": "line 1: the file holds a NUL byte", "a\xff\n": "the file is not UTF-8"} {
			expectCells(t, "numpy", "error: "+file+": "+want, accepttest.File(file, data))
		}
	}
}

// Main writes the reply to a request it can answer and exits 0, and exits
// 2 with the reason on stderr and nothing on stdout for one it cannot.
// Planted break: Main exiting 0 on an error.
func TestMainExitsTwoOnARequestItCannotAnswer(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := Main(strings.NewReader(`{"op":"render"}`), &stdout, &stderr); code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "errata-ext-python-deps: ") {
		t.Errorf("a request outside the protocol: exit %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := Main(strings.NewReader(`{"op":"describe","protocols":[1]}`), &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), `"name":"python-deps"`) || stderr.Len() != 0 {
		t.Errorf("a describe: exit %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
}

// A line of a value that cfgChunks cannot find in the file below the key
// is refused, rather than given a line the value is not on. configparser
// and the ini reader keep the lines a value is made of, so no file the
// fuzz targets found reaches it; the entry here is built by hand. Planted
// break: cfgChunks passing a line nextLine did not find.
func TestALineOfAValueThatCannotBePlacedIsRefused(t *testing.T) {
	_, err := cfgChunks(cfgEntry{key: "install_requires", value: "\nnumpy>=1", line: 1}, []string{"install_requires =", "    scipy"})
	if err == nil || !strings.Contains(err.Error(), "on no line of the file") {
		t.Fatalf("err %v, want a refusal of the line", err)
	}
}
