package gemspec

import (
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// The reader is compared with RubyGems through a corpus: generated
// gemspecs, the installed specifications and hand written gemspecs of
// testdata/corpus, and what Gem::Specification.load stored for each, as
// testdata/oracle/oracle.rb writes it. Ruby is not in the CI image, so the
// corpus is committed, and TestRegenerateOracleCorpora writes it again
// where Ruby is installed:
//
//	ERRATA_RUBY=$(command -v ruby) go test ./internal/ext/gemspec -run TestRegenerateOracleCorpora
//
// The corpus of this commit came from Ruby 3.3.14 and RubyGems 3.6.7, as
// Debian trixie packages them.
const rubyCorpus = "testdata/oracle/gemspec-ruby.json"

// TestRegenerateOracleCorpora writes the corpus again from ERRATA_RUBY,
// one Ruby process for each input: a file that assigns a constant such as
// String would change what Ruby loads after it in the same process.
func TestRegenerateOracleCorpora(t *testing.T) {
	ruby := os.Getenv("ERRATA_RUBY")
	if ruby == "" {
		t.Skip("set ERRATA_RUBY to write the oracle corpus again")
	}
	oracle, err := filepath.Abs("testdata/oracle/oracle.rb")
	if err != nil {
		t.Fatal(err)
	}
	extracttest.WriteCorpusEach(t, rubyCorpus, corpusInputs(t), ruby, oracle)
}

// heads are what a generated gemspec starts with: nothing, a magic
// comment either way, and a require the reader does not read.
var heads = []string{"", "# frozen_string_literal: true\n", "# frozen_string_literal: false\n", "require \"json\"\n"}

// statements are what a generated gemspec's block is made of: an
// assignment of each attribute the reader reads, in each form of literal
// and in the forms it does not read, the constructs that change a value,
// and calls that add a dependency.
var statements = []string{
	`s.name = "gem"`, `s.name = 'gem'.freeze`, `s.name = %q{g{e}m}`, `s.name.upcase!`, `s.description = s.name.upcase`,
	`s.version = "1.2.3"`, `s.version = " 1.0-rc1 "`, `s.version = Gem::Version.new("2.0.a")`, `s.version = "1.#{1 + 1}"`,
	`s.version = "1.0" if true`, `s.version = "9.0" unless true`, `s.version ||= "3"`, `s.version = "\x31.5"`,
	"if false\n  s.version = \"9\"\nend", `s.version = '0.0.1'; s.homepage = "https://h.example"`,
	"s.summary = \" Fast-\n  er, and\n\tmore \"", `s.summary = "x"`, `s.summary << "y"`, `s.summary += "z"`,
	"s.description = <<~EOS\n  text\nEOS", "s.description = <<-'EOS'\n  raw \\n\n  EOS", `s.description = "a\tb\u{41 42}\q\s"`,
	"s.description = \"line \\\nend\"", `s.description = 'it\'s \\ \n'`,
	`s.authors = ["A", "B"]`, `s.author = "C"`, `s.authors << "D"`, `s.authors = %w[E F]`, `s.author = ["G", ["H"]]`,
	`s.license = "MIT"`, `s.licenses = ["MIT", "Apache-2.0"]`, `s.license = ["BSD"]`, `s.licenses.push("X")`,
	`s.required_ruby_version = ">= 2.7"`, `s.required_ruby_version = Gem::Requirement.new("~> 3.1", ">= 3.1.2")`,
	`s.required_ruby_version = ["< 4", "< 4", ">=3"]`, `s.required_ruby_version = "~> 2.7.0.0"`, `s.required_ruby_version = "3.3"`,
	`s.required_rubygems_version = Gem::Requirement.new("> 1.3.1".freeze)`, `s.required_rubygems_version = []`,
	`s.add_dependency "rails", "~> 7.0"`, `s.add_runtime_dependency("rake", [">= 12", "< 14"])`,
	`s.add_development_dependency 'rails'`, `s.add_dependency "rails", ">= 6" if true`,
	`s.add_dependency %q<rake>.freeze, ["= 13.0".freeze]`, `s.add_dependency "rails", "~> 1.0-beta", ">=1"`,
	`s.email = ["e@x.example", "f@x.example"]`, `s.email = "e@x.example" # a comment`, `s.bindir = "exe"`,
	`s.executable = "tool"`, `s.executables = %w(a b)`, `s.require_path = "ext"`, `s.require_paths = ["lib", "ext"]`,
	`s.test_file = "t.rb"`, `s.extra_rdoc_files = ["README"]`, `s.rdoc_options = ["--main", "README"]`,
	`s.post_install_message = "thanks"`, `s.requirements = "libfoo"`, `s.extensions = ["ext/x/extconf.rb"]`,
	`s.files = Dir["lib/**/*"]`, `s.metadata = { "a" => "b" }`, `s.homepage = "https://h.example".freeze`,
}

// generated is a gemspec drawn from heads and statements.
func generated(r *rand.Rand) string {
	var b strings.Builder
	b.WriteString(heads[r.IntN(len(heads))])
	b.WriteString("Gem::Specification.new do |s|\n")
	for range r.IntN(8) {
		b.WriteString("  " + statements[r.IntN(len(statements))] + "\n")
	}
	b.WriteString("end\n")
	return b.String()
}

// corpusInputs is the corpus's files: an empty block first, whose values
// are RubyGems' defaults, the generated gemspecs, and the files of
// testdata/corpus in order.
func corpusInputs(t *testing.T) []string {
	t.Helper()
	inputs := append([]string{"Gem::Specification.new do |s|\nend\n"}, extracttest.GenerateCorpus(5, generated)...)
	names, err := filepath.Glob("testdata/corpus/*.gemspec")
	if err != nil || len(names) == 0 {
		t.Fatalf("testdata/corpus holds no gemspec: %v", err)
	}
	slices.Sort(names)
	for _, n := range names {
		data, err := os.ReadFile(n)
		if err != nil {
			t.Fatal(err)
		}
		inputs = append(inputs, string(data))
	}
	return inputs
}

// oracleValues is what RubyGems stored for one case: each attribute's
// values, and each dependency's values, each as type and requirement.
type oracleValues struct {
	attrs map[string][]string
	deps  map[string][]string
}

// readOracle reads a case's entries.
func readOracle(entries [][]string) oracleValues {
	o := oracleValues{attrs: map[string][]string{}, deps: map[string][]string{}}
	for _, e := range entries {
		if e[0] == "attr" {
			o.attrs[e[1]] = e[2:]
			continue
		}
		for _, r := range e[3:] {
			o.deps[e[1]] = append(o.deps[e[1]], e[2]+" "+r)
		}
	}
	return o
}

// tally counts what the comparison saw.
type tally struct{ same, unvouched, refused, rubyRefused int }

// The reader agrees with RubyGems on every value it vouches for: each
// value it reads as literal is the one Gem::Specification.load stored, and
// an attribute it finds no assignment of holds RubyGems' default. A value
// it marks not literal, and a file it refuses, agree with anything.
// Planted breaks: version leaving a version unstripped; summary not
// joining its lines; requirements not dropping a string written twice;
// mutable reading a string as frozen whatever the magic comment says.
func TestTheReaderAgreesWithRubyGems(t *testing.T) {
	cases := extracttest.ReadCorpus(t, rubyCorpus, corpusInputs(t))
	defaults := readOracle(cases[0].Entries)
	var n tally
	for i, c := range cases {
		if c.Refused != "" {
			n.rubyRefused++
			continue
		}
		want := readOracle(c.Entries)
		for attr := range attributes {
			def := strings.Join(defaults.attrs[attr], "|")
			compare(t, i, `{"attribute": "`+attr+`"}`, c.File(), want.attrs[attr], def, &n)
		}
		for _, dep := range depNames(want) {
			compare(t, i, `{"dependency": "`+dep+`"}`, c.File(), want.deps[dep], "", &n)
		}
	}
	// The corpus must vouch for values in number, or it compares little.
	if n.same < 1000 || n.unvouched < 200 || n.refused < 30 {
		t.Errorf("the corpus compares %+v", n)
	}
	if testing.Verbose() {
		t.Logf("%+v", n)
	}
}

// depNames is the dependencies RubyGems stored, and the ones the
// generator names that it did not, sorted.
func depNames(o oracleValues) []string {
	names := []string{"rails", "rake"}
	for d := range o.deps {
		if !slices.Contains(names, d) {
			names = append(names, d)
		}
	}
	slices.Sort(names)
	return names
}

// compare fails the test when the reader vouches for values of spec in
// data, case i, other than want, or finds none where RubyGems holds other
// than def.
func compare(t *testing.T, i int, spec string, data []byte, want []string, def string, n *tally) {
	t.Helper()
	r := extractBuilt(t, spec, wire.File{Path: "f.gemspec", Data: data})
	switch {
	case r.Error != nil:
		n.refused++
		return
	case r.NoValue != nil:
		if strings.Join(want, "|") != def {
			t.Errorf("case %d, %s: the reader finds no value, RubyGems holds %q\n%s", i, spec, want, data)
		}
		return
	}
	var got []string
	for _, v := range r.Values {
		if v.NotLiteral {
			n.unvouched++
			return
		}
		text := *v.Text
		if v.Condition != nil {
			text = *v.Condition + " " + text
		}
		got = append(got, text)
	}
	want = writtenOutAll(spec, want)
	if !slices.Equal(got, want) {
		t.Errorf("case %d, %s: the reader vouches for %q, RubyGems holds %q\n%s", i, spec, got, want, data)
		return
	}
	n.same++
}

// writtenOutAll is the values RubyGems holds for spec, want, with each
// version of one or two numbers written out as the reader writes it
// (writtenOut): Gem::Version compares 1.2 and 1.2.0 as equal, which
// TestAShortVersionIsWrittenOut pins, and to_s keeps the text as written.
func writtenOutAll(spec string, want []string) []string {
	out := make([]string, len(want))
	for i, w := range want {
		f := strings.Fields(w)
		switch {
		case spec == `{"attribute": "version"}`:
			w = writtenOut(w)
		case strings.Contains(spec, "required_") || strings.Contains(spec, "dependency"):
			if n := len(f); n >= 2 && paddedOps[f[n-2]] {
				f[n-1] = writtenOut(f[n-1])
				w = strings.Join(f, " ")
			}
		}
		out[i] = w
	}
	return out
}

// builtSpecs is the build result of each spec of the corpus, so the
// comparison builds each once.
var builtSpecs = map[string]wire.Built{}

// extractBuilt is ext.Extract with the spec built once.
func extractBuilt(t *testing.T, spec string, f wire.File) wire.ExtractReply {
	t.Helper()
	b, ok := builtSpecs[spec]
	if !ok {
		b = ext.Build(t, spec)
		builtSpecs[spec] = b
	}
	return ext.ExtractBuilt(t, b, f)
}
