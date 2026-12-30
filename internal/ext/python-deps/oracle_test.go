package pythondeps

import (
	"encoding/json"
	"maps"
	"os"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core/pep508"
	"github.com/f-klement/errata/internal/plugin/wire"
	"github.com/f-klement/errata/internal/semver"
)

// The kind is held to the tools themselves through corpora of generated
// files and what each tool read in them, which testdata/oracle/oracle.py
// wrote in the image condaforge/miniforge3 with the pins of
// testdata/oracle/requirements.txt (its header says how to run it). None of
// the tools is in the CI image, so the corpora are committed.

// loadCorpus reads testdata/oracle/<name>.json into v.
func loadCorpus(t *testing.T, name string, v any) {
	t.Helper()
	data, err := os.ReadFile(path.Join("testdata", "oracle", name+".json"))
	if err == nil {
		err = json.Unmarshal(data, v)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// matchAnswer is what conda or rattler made of a match spec: a refusal,
// the name, whether it named a build, the channel, whether it takes any
// version, and whether each version of the corpus matched it, T or F, or -
// where the tool raised.
type matchAnswer struct {
	Refused string  `json:"refused"`
	Name    string  `json:"name"`
	Build   bool    `json:"build"`
	Channel *string `json:"channel"`
	Any     bool    `json:"any"`
	Match   string  `json:"match"`
}

// Every match spec the kind returns as a PEP 440 range admits, under
// errata's pep440 reading, exactly the versions conda's MatchSpec and
// rattler's NamelessMatchSpec, which pixi reads its dependencies with,
// admit; every spec it names a version for, conda names one for too, with
// the name the kind cut; and every spec it leaves without a value, conda
// takes any version of. On a pre, dev, post or local version the readings
// may part, and the test counts where they do. Planted breaks: the count
// taking a release, condaClause taking ~=, and =X turned into ==X, which
// conda and rattler read as X.*.
func TestMatchSpecsAgreeWithCondaAndRattler(t *testing.T) {
	var corpus struct {
		Versions []string `json:"versions"`
		Cases    []struct {
			Channel, Name, Rest string
			Conda               matchAnswer `json:"conda"`
			Rattler             matchAnswer `json:"rattler"`
		} `json:"cases"`
	}
	loadCorpus(t, "matchspec", &corpus)
	versions := make([]semver.Version, len(corpus.Versions))
	for i, v := range corpus.Versions {
		var err error
		if versions[i], err = semver.PEP440.ParseVersion(v); err != nil {
			t.Fatal(err)
		}
	}
	literal, opaque := 0, 0
	// parted counts, by tool and version, the ranges the tool reads apart
	// from pep440 on a version that is no release of digits and dots, on
	// which the two orders part (matchspec.go).
	parted := map[string]int{}
	for _, c := range corpus.Cases {
		spec := c.Name + c.Rest
		if c.Channel != "" {
			spec = c.Channel + "::" + spec
		}
		channel, name, rest := matchSpec(spec)
		text, isLiteral, none := condaRange(rest)
		switch {
		case none:
			if c.Conda.Refused == "" && !c.Conda.Any {
				t.Errorf("%q: the kind names no version, and conda reads one", spec)
			}
			continue
		case !isLiteral:
			opaque++
			continue
		case c.Conda.Refused != "" || c.Rattler.Refused != "":
			t.Errorf("%q: the kind reads %q, and conda refuses it (%s) or rattler does (%s)", spec, text, c.Conda.Refused, c.Rattler.Refused)
			continue
		case c.Conda.Name != name || channel != "" && c.Conda.Channel == nil || c.Conda.Build || c.Rattler.Build:
			t.Errorf("%q: the kind cuts %q in channel %q, and conda reads %+v, rattler %+v", spec, name, channel, c.Conda, c.Rattler)
			continue
		}
		literal++
		r, err := semver.PEP440.ParseRange(text)
		if err != nil {
			t.Errorf("%q: the kind's range %q does not parse: %v", spec, text, err)
			continue
		}
		for i, v := range versions {
			want := semver.Satisfies(v, r)
			for tool, answers := range map[string]string{"conda": c.Conda.Match, "rattler": c.Rattler.Match} {
				switch got := answers[i] == 'T'; {
				case got == want:
				case condaRelease.MatchString(corpus.Versions[i]):
					t.Errorf("%q, read as %q: %s satisfies it %v under pep440, and %s says %v", spec, text, corpus.Versions[i], want, tool, got)
				default:
					parted[tool+" "+corpus.Versions[i]]++
				}
			}
		}
	}
	t.Logf("%d specs read as PEP 440 ranges, %d not literal", literal, opaque)
	if literal < 300 {
		t.Errorf("only %d specs of the corpus read as ranges; the corpus no longer tries the forms the kind reads", literal)
	}
	for _, k := range slices.Sorted(maps.Keys(parted)) {
		t.Logf("%s: %d ranges read apart from pep440", k, parted[k])
	}
	if parted["conda 1.26.0rc1"] == 0 || parted["conda 1.26.0+local"] == 0 {
		t.Errorf("no range reads 1.26.0rc1 or 1.26.0+local apart from pep440; the corpus no longer tries the versions the kind's documentation says conda reads otherwise")
	}
}

// oracleNames are the names each file corpus is read for, some written
// otherwise than its files write them, which PEP 503 folds together.
var oracleNames = []string{"numpy", "NumPy", "scipy", "six", "zope.interface", "zope-interface", "python-dateutil", "requests"}

// got is a value as the oracle tests compare it: its text, and !, for not
// literal, before it.
func got(v wire.Value) string {
	if v.NotLiteral {
		return "!" + *v.Text
	}
	return *v.Text
}

// readAs reads data as the file file for the package name, directly
// through the kind's read, and returns its values as got writes them.
func readAs(name, file, data string) ([]string, error) {
	s, err := parseSpec(json.RawMessage(`{"name":"` + name + `"}`))
	if err != nil {
		return nil, err
	}
	values, err := s.read([]wire.File{{Path: file, Data: []byte(data)}}, 1<<20)
	out := []string{}
	for _, v := range values {
		out = append(out, got(v))
	}
	return out, err
}

// tally counts how the kind's reading of a corpus compares with the
// tool's: agreements, and refusals of a file the tool reads, which cost a
// value and never give a wrong one.
type tally struct{ agree, overRefused int }

// compare holds the kind's reading of file data for name to want, the
// values the tool's reading makes, or, with refused, to an error or no
// literal value. An error where the tool read the file is an over refusal.
func (ta *tally) compare(t *testing.T, file, data, name string, want []string, refused bool) {
	t.Helper()
	have, err := readAs(name, file, data)
	switch {
	case refused:
		for _, v := range have {
			if err == nil && !strings.HasPrefix(v, "!") {
				t.Errorf("%s for %s, which the tool refuses: the kind reads %q\n%s", file, name, have, data)
				return
			}
		}
		ta.agree++
	case err != nil:
		ta.overRefused++
	case !slices.Equal(sorted(have), sorted(writtenOutAll(want))):
		t.Errorf("%s for %s: the kind reads %q, the tool %q\n%s", file, name, have, want, data)
	default:
		ta.agree++
	}
}

// writtenOutAll is want, the values the tool's reading makes, with each
// literal one written out as the kind writes it (writtenOut): the tool
// compares 1.26 as 1.26.0, which TestAShortVersionIsWrittenOut cites,
// and keeps the text as written.
func writtenOutAll(want []string) []string {
	out := slices.Clone(want)
	for i, w := range out {
		if !strings.HasPrefix(w, "!") {
			out[i] = writtenOut(w)
		}
	}
	return out
}

// sorted is a sorted copy of s.
func sorted(s []string) []string {
	out := slices.Clone(s)
	slices.Sort(out)
	return out
}

// check fails the test when the corpus agreed on fewer than min readings.
func (ta tally) check(t *testing.T, min int) {
	t.Helper()
	t.Logf("%d readings agree with the tool's, %d refused where the tool reads the file", ta.agree, ta.overRefused)
	if ta.agree < min {
		t.Errorf("only %d readings agree, fewer than %d: the corpus no longer tries what the kind reads", ta.agree, min)
	}
}

// pipWant is the value a pip requirement line that pipenv wrote for the
// package makes: its specifier, "*" for none, not literal for a location
// or an arbitrary equality.
func pipWant(line string) string {
	r := pep508.Parse(strings.TrimPrefix(line, "-e "))
	switch {
	case strings.HasPrefix(line, "-e ") || r.HasURL || r.Name == "" || strings.ContainsAny(r.Name, "/"):
		return "!"
	case r.Spec == "":
		return "!*"
	case strings.HasPrefix(r.Spec, "==="):
		return "!" + r.Spec
	}
	return r.Spec
}

// Each Pipfile entry reads as the range pipenv hands pip for it, and a
// Pipfile plette refuses gives no literal value. A location's text is the
// file's and pipenv's is its own, so a location compares as not literal
// alone. Planted breaks: pipenvVersion leaving a bare version without its
// ==, and pipfileShapes passing a bare dotted key.
func TestPipfilesAgreeWithPipenv(t *testing.T) {
	var corpus []struct {
		File    string                `json:"file"`
		Pip     map[string][][]string `json:"pip"`
		Refused string                `json:"refused"`
	}
	loadCorpus(t, "pipfile", &corpus)
	var ta tally
	for _, c := range corpus {
		for _, name := range oracleNames {
			want := []string{}
			for _, sect := range []string{"packages", "dev-packages"} {
				for _, kv := range c.Pip[sect] {
					if pep508.Normalize(kv[0]) == pep508.Normalize(name) {
						want = append(want, pipWant(kv[1]))
					}
				}
			}
			have, err := readAs(name, "Pipfile", c.File)
			if err == nil && c.Refused == "" {
				// A location's text is the file's own.
				for i, v := range have {
					if strings.HasPrefix(v, "!") && i < len(want) && want[i] == "!" {
						have[i] = "!"
					}
				}
				if !slices.Equal(have, writtenOutAll(want)) {
					t.Errorf("Pipfile for %s: the kind reads %q, pipenv %q\n%s", name, have, want, c.File)
					continue
				}
				ta.agree++
				continue
			}
			ta.compare(t, "Pipfile", c.File, name, want, c.Refused != "")
		}
	}
	ta.check(t, 1000)
}

// Each Pipfile.lock entry reads as the version pipenv pins, and the kind
// reads a lock of pipfile-spec 6 alone. Planted break: lockEntry keeping
// the == of the version.
func TestPipfileLocksAgreeWithPipenv(t *testing.T) {
	var corpus []struct {
		File    string                `json:"file"`
		Spec    any                   `json:"spec"`
		Pip     map[string][][]string `json:"pip"`
		Refused string                `json:"refused"`
	}
	loadCorpus(t, "pipfile-lock", &corpus)
	var ta tally
	for _, c := range corpus {
		for _, name := range oracleNames {
			want := []string{}
			for _, sect := range []string{"default", "develop"} {
				for _, kv := range c.Pip[sect] {
					if pep508.Normalize(kv[0]) != pep508.Normalize(name) {
						continue
					}
					w := pipWant(kv[1])
					if v, ok := strings.CutPrefix(w, "=="); ok {
						w = strings.TrimSpace(v)
					}
					want = append(want, w)
				}
			}
			have, err := readAs(name, "Pipfile.lock", c.File)
			if c.Spec != 6.0 {
				if err == nil {
					t.Errorf("Pipfile.lock of pipfile-spec %v: the kind reads %q, a layout it does not know", c.Spec, have)
				}
				continue
			}
			if err == nil {
				for i, v := range have {
					if strings.HasPrefix(v, "!") && i < len(want) && want[i] == "!" {
						have[i] = "!"
					}
				}
			}
			switch {
			case err != nil:
				ta.overRefused++
			case !slices.Equal(have, writtenOutAll(want)):
				t.Errorf("Pipfile.lock for %s: the kind reads %q, pipenv %q\n%s", name, have, want, c.File)
			default:
				ta.agree++
			}
		}
	}
	ta.check(t, 700)
}

// Each dependency of a conda environment file reads as the kind reads the
// match spec or pip requirement conda kept for it, under the name conda
// reads, from the items conda installs: its strings, and the pip list of
// the last mapping that holds one. A file conda refuses gives no literal
// value. Planted breaks: matchSpec ending a name at a -, and
// readEnvironment keeping the first pip list.
func TestEnvironmentsAgreeWithConda(t *testing.T) {
	var corpus []struct {
		File    string     `json:"file"`
		Conda   [][]string `json:"conda"`
		Pip     []string   `json:"pip"`
		Refused string     `json:"refused"`
	}
	loadCorpus(t, "environment", &corpus)
	var ta tally
	for _, c := range corpus {
		for _, name := range oracleNames {
			s, _ := parseSpec(json.RawMessage(`{"name":"` + name + `"}`))
			rd := &reading{s: s, r: readerOf("environment.yml"), file: "environment.yml", maxBytes: 1 << 20}
			for _, item := range c.Conda {
				channel, cut, rest := matchSpec(item[1])
				// conda reads a name in lower case.
				if strings.ToLower(cut) != item[0] {
					t.Errorf("%q: the kind cuts the name %q, conda reads %q", item[1], cut, item[0])
				}
				if !s.is(cut) {
					continue
				}
				if f, ok := condaFound(rest, channel, 1); ok {
					_ = rd.add(f)
				}
			}
			for _, p := range c.Pip {
				_ = pipLine(rd, p, 1)
			}
			want := []string{}
			for _, v := range rd.out {
				want = append(want, got(v))
			}
			ta.compare(t, "environment.yml", c.File, name, want, c.Refused != "")
		}
	}
	ta.check(t, 3000)
}

// A pdm.lock reads as the versions of its packages that name the package,
// in a lock_version PDM 2.30 reads; one PDM does not read is refused.
// Planted break: pdmMaxMinor 7, which read 4.7.0.
func TestPDMLocksAgreeWithPDM(t *testing.T) {
	var corpus []struct {
		File     string      `json:"file"`
		Readable bool        `json:"readable"`
		Packages [][]*string `json:"packages"`
	}
	loadCorpus(t, "pdm-lock", &corpus)
	var ta tally
	for _, c := range corpus {
		for _, name := range oracleNames {
			want := []string{}
			for _, p := range c.Packages {
				if p[0] != nil && pep508.Normalize(*p[0]) == pep508.Normalize(name) && p[1] != nil {
					want = append(want, *p[1])
				}
			}
			if !c.Readable {
				if _, err := readAs(name, "pdm.lock", c.File); err == nil {
					t.Errorf("pdm.lock, which PDM does not read: the kind reads it\n%s", c.File)
				}
				ta.agree++
				continue
			}
			ta.compare(t, "pdm.lock", c.File, name, want, false)
		}
	}
	ta.check(t, 1500)
}

// A setup.cfg reads as the requirements setuptools' Distribution, through
// parse_config_files, gives install_requires and extras_require, each read as PEP 508 says,
// and one setuptools refuses gives no literal value. Planted breaks: view
// leaving install-requires unnormalized, and cfgChunks splitting a
// multi-line value at ;.
func TestSetupCfgsAgreeWithSetuptools(t *testing.T) {
	var corpus []struct {
		File    string              `json:"file"`
		Install []string            `json:"install_requires"`
		Extras  map[string][]string `json:"extras_require"`
		Refused string              `json:"refused"`
	}
	loadCorpus(t, "setup-cfg", &corpus)
	var ta tally
	for _, c := range corpus {
		reqs := slices.Clone(c.Install)
		for _, r := range c.Extras {
			reqs = append(reqs, r...)
		}
		for _, name := range oracleNames {
			want := []string{}
			for _, req := range reqs {
				r := pep508.Parse(req)
				switch {
				case r.Name == "" || pep508.Normalize(r.Name) != pep508.Normalize(name):
				case r.HasURL:
					want = append(want, "!"+r.URL)
				case r.Spec != "":
					want = append(want, r.Spec)
				}
			}
			if c.Refused != "" {
				ta.compare(t, "setup.cfg", c.File, name, want, true)
				continue
			}
			have, err := readAs(name, "setup.cfg", c.File)
			switch {
			case err != nil:
				ta.overRefused++
			case !slices.Equal(sorted(clauses(have)), sorted(clauses(writtenOutAll(want)))):
				t.Errorf("setup.cfg for %s: the kind reads %q, setuptools %q\n%s", name, have, want, c.File)
			default:
				ta.agree++
			}
		}
	}
	ta.check(t, 10000)
}

// clauses is each specifier of values with its clauses sorted, without
// blanks and without an empty clause, as packaging writes a Requirement it
// parsed back, so that >=1.2, <2 and <2,>=1.2 compare equal, and so do <2,
// and <2. A value not literal, written with a ! before it, stays as it
// is; a specifier of != is literal.
func clauses(values []string) []string {
	out := []string{}
	for _, v := range values {
		if strings.HasPrefix(v, "!") && !strings.HasPrefix(v, "!=") {
			out = append(out, v)
			continue
		}
		parts := slices.DeleteFunc(strings.Split(strings.ReplaceAll(v, " ", ""), ","), func(p string) bool { return p == "" })
		slices.Sort(parts)
		out = append(out, strings.Join(parts, ","))
	}
	return out
}

// A pixi.lock reads as the versions rattler_lock reads for the package,
// in each environment and platform, compared as sets, since the kind reads
// each entry once and rattler lists it once for each platform that uses
// it; a lock rattler refuses is refused. Planted break: archiveParts
// cutting at the first dash.
func TestPixiLocksAgreeWithRattler(t *testing.T) {
	var corpus []struct {
		File     string     `json:"file"`
		Packages [][]string `json:"packages"`
		Refused  string     `json:"refused"`
	}
	loadCorpus(t, "pixi-lock", &corpus)
	var ta tally
	for _, c := range corpus {
		for _, name := range oracleNames {
			want := []string{}
			for _, p := range c.Packages {
				if pep508.Normalize(p[0]) == pep508.Normalize(name) && !slices.Contains(want, p[1]) {
					want = append(want, p[1])
				}
			}
			have, err := readAs(name, "pixi.lock", c.File)
			switch {
			case c.Refused != "":
				if err == nil && len(have) > 0 {
					t.Errorf("pixi.lock, which rattler refuses (%s): the kind reads %q\n%s", c.Refused, have, c.File)
				}
				ta.agree++
				continue
			case err != nil:
				ta.overRefused++
				continue
			}
			set := []string{}
			for _, v := range have {
				if v = strings.TrimPrefix(v, "!"); !slices.Contains(set, v) {
					set = append(set, v)
				}
			}
			// The kind writes a literal version out and leaves the others
			// as written, and the two forms compare alike in rattler.
			for i, v := range set {
				set[i] = writtenOut(v)
			}
			for i, v := range want {
				want[i] = writtenOut(v)
			}
			if !slices.Equal(sorted(set), sorted(want)) {
				t.Errorf("pixi.lock for %s: the kind reads %q, rattler %q\n%s", name, set, want, c.File)
				continue
			}
			ta.agree++
		}
	}
	ta.check(t, 1500)
}
