package gemspec

import (
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// got is the values of an extract of spec from data, f.gemspec, each as
// line=text, with ~ before a value marked not literal and its condition
// after it in brackets; or the reply's error or no_value.
func got(t *testing.T, spec, data string) string {
	t.Helper()
	r := ext.Extract(t, spec, wire.File{Path: "f.gemspec", Data: []byte(data)})
	switch {
	case r.Error != nil:
		return "error: " + strings.TrimPrefix(*r.Error, "f.gemspec:")
	case r.NoValue != nil:
		return "no value"
	}
	var out []string
	for _, v := range r.Values {
		s := strconv.Itoa(v.Line) + "=" + *v.Text
		if v.NotLiteral {
			s = "~" + s
		}
		if v.Condition != nil {
			s += " [" + *v.Condition + "]"
		}
		out = append(out, s)
	}
	return strings.Join(out, " | ")
}

// block is a gemspec whose block's body is body, its lines starting on
// line 2.
func block(body string) string {
	return "Gem::Specification.new do |s|\n" + body + "\nend\n"
}

// row is one case of the reader's table: what the block's body holds, the
// spec, and what the extract gives.
type row struct {
	body, spec, want string
}

const (
	versionSpec = `{"attribute": "version"}`
	rails       = `{"dependency": "rails"}`
	authors     = `{"attribute": "authors"}`
	ruby        = `{"attribute": "required_ruby_version"}`
	summ        = `{"attribute": "summary"}`
	name        = `{"attribute": "name"}`
	descr       = `{"attribute": "description"}`
	licenses    = `{"attribute": "licenses"}`
)

// The reader reads the literals the block assigns, as RubyGems 3.6.7
// stores them, and the requirements of each call that adds a dependency.
// Planted breaks, each its rows': version not writing - as .pre.;
// requirement leaving = out of a bare version; requirements not dropping
// a string written twice, or giving no >= 0 for none; summary not joining
// its lines; convert reading the list a singular wraps.
func TestTheReaderReadsLiterals(t *testing.T) {
	for _, r := range []row{
		{`s.version = "1.2.3"`, versionSpec, "2=1.2.3"},
		{`s.version = '1.0'.freeze`, versionSpec, "2=1.0.0"},
		{`s.version = " 1.0-rc1 "`, versionSpec, "2=1.0.pre.rc1"},
		{`s.version = %q(2.0)`, versionSpec, "2=2.0.0"},
		{`s.version = Gem::Version.new("3.0")`, versionSpec, "2=3.0.0"},
		{`s.version = ::Gem::Version.create '3.1'`, versionSpec, "2=3.1.0"},
		{`s.name = "x"` + "\n" + `s.version = "1"` + "\n" + `s.version = "2"`, versionSpec, "4=2.0.0"},
		{`s.version = "1"; s.name = "n"`, name, "2=n"},
		{`s.name = "x"`, versionSpec, "no value"},
		{`s.required_ruby_version = ">= 2.7.0"`, ruby, "2=>= 2.7.0"},
		{`s.required_ruby_version = Gem::Requirement.new(">= 2.7".freeze, "< 4")`, ruby, "2=>= 2.7 | 2=< 4"},
		{`s.required_ruby_version = ["~> 3.1", "~> 3.1", ">=3.2"]`, ruby, "2=~> 3.1 | 2=>= 3.2"},
		{`s.required_ruby_version = "3.3"`, ruby, "2== 3.3.0"},
		{`s.required_ruby_version = []`, ruby, "2=>= 0"},
		{`s.required_rubygems_version = Gem::Requirement.new(">= 0")`, `{"attribute": "required_rubygems_version"}`, "2=>= 0"},
		{"s.authors = [\n  \"Ann\",\n  'Bo',\n]", authors, "3=Ann | 4=Bo"},
		{`s.author = "Ann"`, authors, "2=Ann"},
		{`s.author = ["Ann", "Bo"]`, authors, "2=Ann | 2=Bo"},
		{`s.license = ["MIT", "BSD"]`, licenses, `~2=["MIT", "BSD"]`},
		{`s.license = "MIT"`, licenses, "2=MIT"},
		{"s.licenses = %w[MIT\n BSD-2-Clause]", licenses, "2=MIT | 3=BSD-2-Clause"},
		{`s.licenses = []`, licenses, "no value"},
		{`s.require_path = ["lib", "ext"]`, `{"attribute": "require_paths"}`, "2=lib | 2=ext"},
		{`s.summary = " Fast-\n  er, and\n\tmore "`, summ, "2=Fast-er, and more"},
		{`s.description = "a\tb\u{41 42}\q\s"`, descr, "2=a\tbABq "},
		{"s.description = \"line \\\nend\"", descr, "2=line end"},
		{`s.description = 'it\'s \\ \n'`, descr, `2=it's \ \n`},
		{`s.homepage = "https://x.example"  # the site`, `{"attribute": "homepage"}`, "2=https://x.example"},
		{`s.email = ["a@x", "b@x"]`, `{"attribute": "email"}`, "2=a@x | 2=b@x"},
		{`s.name = %q{a{b}c}`, name, "2=a{b}c"},
		{`s.name = "é\u00e9"`, name, "2=éé"},
		{`s.authors = %w[Zoë\ Ann Bo]`, authors, "2=Zoë Ann | 2=Bo"},
		{`s.name = "a" "b"`, name, `~2="a" "b"`},
		{`s.name = "#@x"`, name, `~2="#@x"`},
		{`s.name = "#$x"`, name, `~2="#$x"`},
		{`s.name = "a\0"`, name, `~2="a\0"`},
		{`s.name = "a\7"`, name, `~2="a\7"`},
		{`s.name = "a\u{}"`, name, `~2="a\u{}"`},
		{`s.name = "\u00411"`, name, "2=A1"},
		{`s.name = "\u00aa\u00FF"`, name, "2=\u00aa\u00ff"},
		{`s.name = "\u{000041}"`, name, "2=A"},
		{`s.name = %(x)`, name, "2=x"},
		{`s.authors = %w(a\b)`, authors, `2=a\b`},
		{"s.authors = [\"a\"]\n  .map(&:upcase)", authors, "~2=[\"a\"]\n  .map(&:upcase)"},
		{"s.authors = [\"a\"]\n  # c\n  .map(&:upcase)", authors, "~2=[\"a\"]\n  # c\n  .map(&:upcase)"},
		{"s.version = 1\n2", versionSpec, "~2=1"},
		{"s.version = 0xe\n5", versionSpec, "~2=0xe"},
		{"s.version = \"1\" if a or\n  b", versionSpec, "~2=s.version = \"1\" if a or\n  b"},
		{`[1].each { |x| s.add_dependency "rails", "1" }`, rails, `~2=s.add_dependency "rails", "1" [runtime]`},
	} {
		if g := got(t, r.spec, block(r.body)); g != r.want {
			t.Errorf("%s from\n%s\ngot  %s\nwant %s", r.spec, r.body, g, r.want)
		}
	}
}

// A version of one or two numbers is written out to three, as
// Gem::Version compares it (1.2 == 1.2.0, and 1.2 is below 1.2.1, measured
// under RubyGems 3.6.9), where errata's semver would read 1.2 as every 1.2
// release. A requirement's version is written out after =, <= and >, whose
// version errata reads at its precision with no syntax set; ~>, >=, < and
// != read alike either way and stay as written. Planted breaks: writtenOut
// adding one zero only; paddedOps missing <=; requirement padding every
// operator.
func TestAShortVersionIsWrittenOut(t *testing.T) {
	for _, r := range []row{
		{`s.version = "1.2"`, versionSpec, "2=1.2.0"},
		{`s.version = "2"`, versionSpec, "2=2.0.0"},
		{`s.version = "1.2.3.4"`, versionSpec, "2=1.2.3.4"},
		{`s.version = "1.2.a"`, versionSpec, "2=1.2.a"},
		{`s.version = "1-rc1"`, versionSpec, "2=1.pre.rc1"},
		{`s.required_ruby_version = "3.3"`, ruby, "2== 3.3.0"},
		{`s.required_ruby_version = "<= 3"`, ruby, "2=<= 3.0.0"},
		{`s.required_ruby_version = "> 3.3"`, ruby, "2=> 3.3.0"},
		{`s.required_ruby_version = "~> 3"`, ruby, "2=~> 3"},
		{`s.required_ruby_version = ">= 3"`, ruby, "2=>= 3"},
		{`s.required_ruby_version = "!= 3.3"`, ruby, "2=!= 3.3"},
		{`s.required_ruby_version = "< 3.3"`, ruby, "2=< 3.3"},
		{`s.add_dependency "rails", "7.1"`, rails, "2== 7.1.0 [runtime]"},
	} {
		if g := got(t, r.spec, block(r.body)); g != r.want {
			t.Errorf("%s from\n%s\ngot  %s\nwant %s", r.spec, r.body, g, r.want)
		}
	}
}

// The reader reads each call that adds the dependency, in parentheses or
// not, its type as the condition. Planted breaks: depValues leaving the
// type out; dependency stopping at the first call.
func TestTheReaderReadsDependencies(t *testing.T) {
	for _, r := range []row{
		{`s.add_dependency "rails", "~> 7.1", ">= 7.1.2"`, rails, "2=~> 7.1 [runtime] | 2=>= 7.1.2 [runtime]"},
		{`s.add_runtime_dependency("rails", [">= 6", "< 8"])`, rails, "2=>= 6 [runtime] | 2=< 8 [runtime]"},
		{`s.add_development_dependency 'rails'`, rails, "2=>= 0 [development]"},
		{`s.add_dependency %q<rails>.freeze, ["= 7.0".freeze]`, rails, "2== 7.0.0 [runtime]"},
		{"s.add_dependency \"rails\",\n  \">= 7\"", rails, "3=>= 7 [runtime]"},
		{"s.add_dependency \"rake\"\ns.add_dependency \"rails\", \"7\"\ns.add_development_dependency \"rails\", \"8\"", rails, "3== 7.0.0 [runtime] | 4== 8.0.0 [development]"},
		{`s.add_dependency "rails", "7", "7"`, rails, "2== 7.0.0 [runtime]"},
		{`s.add_dependency "rake"`, rails, "no value"},
		{`s.add_dependency "rails", "~> 1.0-beta"`, rails, "2=~> 1.0.pre.beta [runtime]"},
	} {
		if g := got(t, r.spec, block(r.body)); g != r.want {
			t.Errorf("%s from\n%s\ngot  %s\nwant %s", r.spec, r.body, g, r.want)
		}
	}
}

// Each Ruby construct that could change a value the reader reads makes it
// not literal, with its source as its text, or the file refused. Planted
// breaks, each its rows': hash leaving #{} literal; frozenLiterals reading
// no magic comment, so a frozen string's use is not literal; role reading
// += or << as a use; role reading an assignment a modifier holds as one
// that always runs; attribute reading the first assignment, not the last;
// writes leaving out += or <<, which a frozen string's mutable passes;
// depValues reading a guarded call as literal; handsOut counting no call
// of files, or counting its writer; use counting a call alone in #{} as a
// use, or alone not checking either side of it; opensInnerBlock opening
// no block at { or at do; clause refusing a rescue modifier; markModifier
// replacing a statement's first modifier with a later one; inForHead
// reading the names after in as the loop's; statements leaving a modifier
// after a rescue modifier off the statement before it, or rescueChain
// keeping the chain past a line end; awaitsMore ending a statement at a
// line end after a rescue modifier; identEscape refusing return after a
// dot; leftSide taking a keyword or a value for part of a left side;
// rescueChain emptying the chain at a bracket that closes a statement
// opened after the rescue, keeping a statement at the depth a token ends,
// or keeping those deeper; rescueClause taking a rescue modifier for a
// clause; constList ending at a line end after a comma; constPath
// without a leading ::; bindName without an instance variable;
// endsClause without a line end, a ; or a then.
func TestConstructsThatChangeAValue(t *testing.T) {
	for _, r := range []row{
		{`s.version = "1.#{2}"`, versionSpec, `~2="1.#{2}"`},
		{`s.version = "1.#@minor"`, versionSpec, `~2="1.#@minor"`},
		{`s.version = Foo::VERSION`, versionSpec, "~2=Foo::VERSION"},
		{`s.version = "\x31.0"`, versionSpec, `~2="\x31.0"`},
		{`s.version = "1.0" if ENV["X"]`, versionSpec, `~2=s.version = "1.0" if ENV["X"]`},
		{"if ENV[\"X\"]\n  s.version = \"1.0\"\nend", versionSpec, `~3=s.version = "1.0"`},
		{`s.version = ENV["X"] ? "1" : "2"`, versionSpec, `~2=ENV["X"] ? "1" : "2"`},
		{"s.description = <<~EOS\n  text\nEOS", descr, "~2=<<~EOS"},
		{"s.description = <<-'EOS'.strip\n  text\n  EOS", descr, "~2=<<-'EOS'.strip"},
		{`s.summary = "a"` + "\n" + `s.summary += "b"`, summ, `~2="a"`},
		{`s.summary = "a"` + "\n" + `s.summary << "b"`, summ, `~2="a"`},
		{`s.authors = ["a"]` + "\n" + `s.authors.push("b")`, authors, `~2=["a"]`},
		{`s.authors << "b"`, authors, `~2=s.authors << "b"`},
		{`s.name = "a"` + "\n" + `s.name.upcase!`, name, `~2="a"`},
		{`s.name = "a".freeze` + "\n" + `s.name.upcase!`, name, "2=a"},
		{`s.name = "a".freeze` + "\n" + `s.name += "b"`, name, `~2="a".freeze`},
		{`s.name = "a".freeze` + "\n" + `s.name << "b"`, name, `~2="a".freeze`},
		{`s.version = "1"` + "\n" + `s.version = "2"`, versionSpec, "3=2.0.0"},
		{`s.name, s.version = "a", "1"`, name, `~2=s.name, s.version = "a", "1"`},
		{`s.version ||= "1"`, versionSpec, `~2=s.version ||= "1"`},
		{`s.name = %w(a b)`, name, "2=a | 2=b"},
		{`s.summary = ["a"]`, summ, `~2=["a"]`},
		{`s.name = Gem::Version.new("1")`, name, `~2=Gem::Version.new("1")`},
		{`s.add_dependency "rails", "7" if RUBY_VERSION > "3"`, rails, `~2=s.add_dependency "rails", "7" if RUBY_VERSION > "3" [runtime]`},
		{"if s.respond_to? :add_runtime_dependency then\n  s.add_runtime_dependency(%q<rails>, [\">= 0\"])\nelse\n  s.add_dependency(%q<rails>, [\">= 0\"])\nend", rails,
			`~3=s.add_runtime_dependency(%q<rails>, [">= 0"]) [runtime] | ~5=s.add_dependency(%q<rails>, [">= 0"]) [runtime]`},
		{`s.add_dependency "rails", RAILS`, rails, `~2=s.add_dependency "rails", RAILS [runtime]`},
		{`s.add_dependency "rails", "#{v}"`, rails, `~2=s.add_dependency "rails", "#{v}" [runtime]`},
		{`s.test_files = ["t.rb"]` + "\n" + `s.files.each { |f| f << "X" }`, `{"attribute": "test_files"}`, `~2=["t.rb"]`},
		{`s.extensions = ["e.rb"]` + "\n" + `x = s.files`, `{"attribute": "extensions"}`, `~2=["e.rb"]`},
		{`s.extra_rdoc_files = ["R"]` + "\n" + `s.files.map(&:upcase!)`, `{"attribute": "extra_rdoc_files"}`, `~2=["R"]`},
		{`s.test_files = ["t.rb"]` + "\n" + `s.files = ["a.rb"]`, `{"attribute": "test_files"}`, "2=t.rb"},
		{`s.executables = ["x"]` + "\n" + `s.files.each { |f| f << "X" }`, `{"attribute": "executables"}`, "2=x"},
		{`s.name = "a"` + "\n" + `s.homepage = "https://x/#{s.name}"`, name, "2=a"},
		{`s.name = "a"` + "\n" + `s.homepage = "https://x/#{ s&.name }/#{s.version}"`, name, "2=a"},
		{`s.name = "a"` + "\n" + `s.homepage = "https://x/#{s.name.upcase!}"`, name, `~2="a"`},
		{`s.name = "a"` + "\n" + `s.homepage = "https://x/#{s.name; 1}"`, name, `~2="a"`},
		{`s.name = "a"` + "\n" + `s.homepage = "https://x/#{f s.name}"`, name, `~2="a"`},
		{`s.version = "1"` + "\n" + `[1].each { "#{next}" }` + "\n" + `s.version = "2"`, versionSpec, "4=2.0.0"},
		{`s.test_files = ["t.rb"]` + "\n" + `s.summary = "#{s.files}"`, `{"attribute": "test_files"}`, "2=t.rb"},
		{`s.version = "1" rescue nil`, versionSpec, "2=1.0.0"},
		{`s.version = "1"` + "\n" + `[1].each { |i| next }` + "\n" + `s.version = "2"`, versionSpec, "4=2.0.0"},
		{`s.version = "1"` + "\n" + `1.then do` + "\n" + `  break if true` + "\n" + `end` + "\n" + `s.version = "2"`, versionSpec, "6=2.0.0"},
		{`s.version = "1"` + "\n" + "ensure" + "\n" + `s.version = "2"`, versionSpec, "4=2.0.0"},
		{`s.version = "1"` + "\n" + `for x in [Gem::Version] do end` + "\n" + `s.version = "2"`, versionSpec, "4=2.0.0"},
		{`s.add_dependency "rails" if true unless false`, rails, `~2=s.add_dependency "rails" if true unless false [runtime]`},
		{`s.version = "1"` + "\n" + `s.version = "2" rescue nil if false`, versionSpec, `~2="1"`},
		{`s.version = "1"` + "\n" + `s.version = "2" rescue nil unless true`, versionSpec, `~2="1"`},
		{`s.version = "1"` + "\n" + `s.version = "2" rescue nil while false`, versionSpec, `~2="1"`},
		{`s.version = "1"` + "\n" + `s.version = "2" rescue nil until true`, versionSpec, `~2="1"`},
		{`s.version = "1"` + "\n" + `s.version = "2".freeze rescue nil if false`, versionSpec, `~2="1"`},
		{`s.authors = ["a"]` + "\n" + `s.authors = ["b"] rescue nil if false`, authors, `~2=["a"]`},
		{`s.add_dependency "rails", ">= 1" rescue nil if false`, rails, `~2=s.add_dependency "rails", ">= 1" [runtime]`},
		{`s.version = "1"` + "\n" + `s.version = "2" rescue nil rescue nil if false`, versionSpec, `~2="1"`},
		{`s.version = "1"` + "\n" + `s.version = "2" rescue nil if false rescue nil`, versionSpec, `~2="1"`},
		{`s.version = "1"` + "\n" + `s.version = "2" if false rescue nil`, versionSpec, `~2="1"`},
		{`s.version = "1"` + "\n" + `s.version = "2" rescue` + "\n" + `nil if false`, versionSpec, `~2="1"`},
		{`s.version = "1"` + "\n" + `s.version = "2" rescue nil` + "\n" + `nil if false`, versionSpec, `3=2.0.0`},
		{`s.version = "1"` + "\n" + `s.version = "2" rescue nil; nil if false`, versionSpec, `3=2.0.0`},
		{`s.version = "1"` + "\n" + `x = nil` + "\n" + `x&.return` + "\n" + `s.version = "2"`, versionSpec, `5=2.0.0`},
		{`s.authors = ["a"]` + "\n" + `x, y = String.name, 1` + "\n" + `z = [String, 1]`, authors, `2=a`},
		{`s.authors = ["a"]` + "\n" + "case 1\nwhen String, Integer then y = 1\nend", authors, `2=a`},
		{`s.version = "1"` + "\n" + `s.version = "2" rescue (nil) if false`, versionSpec, `~2="1"`},
		{`s.version = "1"` + "\n" + `s.version = "2" rescue [nil] if false`, versionSpec, `~2="1"`},
		{`s.version = "1"` + "\n" + `s.version = "2" rescue [nil] while false`, versionSpec, `~2="1"`},
		{`s.version = "1"` + "\n" + `s.version = "2" rescue Integer("1") if false`, versionSpec, `~2="1"`},
		{`s.version = "1"` + "\n" + `s.version = "2" rescue [1].first if false`, versionSpec, `~2="1"`},
		{`s.version = "1"` + "\n" + `s.version = "2" rescue nil[0] if false`, versionSpec, `~2="1"`},
		{`s.version = "1"` + "\n" + `s.version = "2" rescue (nil) unless true`, versionSpec, `~2="1"`},
		{`s.version = "1"` + "\n" + `s.version = "2" rescue (nil) rescue nil if false`, versionSpec, `~2="1"`},
		{`s.version = "1"` + "\n" + `s.version = "2" rescue x = (1) if false`, versionSpec, `~2="1"`},
		{`s.version = "1"` + "\n" + `s.version = "2" rescue {a: 1} if false`, versionSpec, `~2="1"`},
		{`s.version = "1"` + "\n" + `s.version = "2" rescue (nil;) if false`, versionSpec, `~2="1"`},
		{`s.version = "1"` + "\n" + `s.version = "2" rescue [1].map { 2 } if false`, versionSpec, `~2="1"`},
		{`s.version = "1"` + "\n" + `s.version = "2" rescue [1].map do 2 end if false`, versionSpec, `~2="1"`},
		{`s.version = "1"` + "\n" + `s.version = "2" rescue (1 rescue 2) if false`, versionSpec, `~2="1"`},
		{`s.add_dependency "rails", ">= 1" rescue (nil) if false`, rails, `~2=s.add_dependency "rails", ">= 1" [runtime]`},
		{`s.version = "1"` + "\n" + `s.version = "2" rescue (nil)` + "\n" + `nil if false`, versionSpec, `3=2.0.0`},
		{`h = {Integer => String}` + "\n" + `s.authors = ["b", "c"]`, authors, `3=b | 3=c`},
		{`x = nil rescue {1 => String}` + "\n" + `s.authors = ["b", "c"]`, authors, `3=b | 3=c`},
		{`x = nil rescue nil` + "\n" + `y = [].push 1 => String` + "\n" + `s.authors = ["b", "c"]`, authors, `4=b | 4=c`},
		{`x = nil rescue nil; y = [].push 1 => String` + "\n" + `s.authors = ["b", "c"]`, authors, `3=b | 3=c`},
		{"begin\nrescue TypeError then [].push 1 => String\nend" + "\n" + `s.authors = ["b", "c"]`, authors, `5=b | 5=c`},
		{`y = [].push "#{nil rescue 1}", 1 => String` + "\n" + `s.authors = ["b", "c"]`, authors, `3=b | 3=c`},
		{`y = [(nil rescue 1), [].push(1 => String)]` + "\n" + `s.authors = ["b", "c"]`, authors, `3=b | 3=c`},
		{"begin\nrescue => e\nend\nx = String.name" + "\n" + `s.authors = ["b", "c"]`, authors, `6=b | 6=c`},
		{"begin\n  raise \"x\"\nrescue => e\nend" + "\n" + `s.authors = ["b", "c"]`, authors, `6=b | 6=c`},
		{"begin\n  raise \"x\"\nrescue => @e\nend" + "\n" + `s.authors = ["b", "c"]`, authors, `6=b | 6=c`},
		{"begin\n  raise \"x\"\nrescue TypeError, ::StandardError => e\nend" + "\n" + `s.authors = ["b", "c"]`, authors, `6=b | 6=c`},
		{"begin\n  raise \"x\"\nrescue TypeError,\n\n  # c\n  Gem::LoadError, StandardError => e\nend" + "\n" + `s.authors = ["b", "c"]`, authors, `9=b | 9=c`},
		{"begin\n  raise \"x\"\nrescue then nil\nend" + "\n" + `s.authors = ["b", "c"]`, authors, `6=b | 6=c`},
		{`begin; raise "x"; rescue StandardError => e then nil; end` + "\n" + `s.authors = ["b", "c"]`, authors, `3=b | 3=c`},
		{`begin; raise "x"; rescue; end` + "\n" + `s.authors = ["b", "c"]`, authors, `3=b | 3=c`},
		{`x = "#{begin; raise "x"; rescue => e; end}"` + "\n" + `s.authors = ["b", "c"]`, authors, `3=b | 3=c`},
		{"[1].each do\n  raise \"x\"\nrescue RuntimeError => e\nend" + "\n" + `s.authors = ["b", "c"]`, authors, `6=b | 6=c`},
	} {
		if g := got(t, r.spec, block(r.body)); g != r.want {
			t.Errorf("%s from\n%s\ngot  %s\nwant %s", r.spec, r.body, g, r.want)
		}
	}
}

// The magic comment frozen_string_literal holds a string the block reads
// after it assigns it, as Ruby 3.3 reads the comment. Planted break:
// frozenLiterals reading a comment after the first line of code.
func TestTheMagicCommentFreezesStrings(t *testing.T) {
	body := "Gem::Specification.new do |s|\n  s.name = \"a\"\n  s.description = s.name.upcase\nend\n"
	for head, want := range map[string]string{
		"# frozen_string_literal: true\n":                                         "3=a",
		"# Frozen-String-Literal: TRUE\n":                                         "3=a",
		"\xef\xbb\xbf#!/usr/bin/env ruby\n\n#\tfrozen_string_literal:true\r\n":    "5=a",
		"# frozen_string_literal: false\n":                                        `~3="a"`,
		"# frozen_string_literal: true\n# frozen_string_literal: false\n":         `~4="a"`,
		"# frozen_string_literal: true # c\n":                                     `~3="a"`,
		"# frozen_string_literal: yes\n":                                          `~3="a"`,
		"x = 1\n# frozen_string_literal: true\n":                                  `~4="a"`,
		"# frozen_string_literal: true\n=begin\n=end\n":                           `~5="a"`,
		"# frozen_string_literal: true\n# -*- frozen_string_literal: false -*-\n": `~4="a"`,
	} {
		if g := got(t, name, head+body); g != want {
			t.Errorf("%q: got %s, want %s", head, g, want)
		}
	}
}

// A file the reader cannot vouch it reads as Ruby does is refused, and the
// error names the line. Planted breaks, each its rows': checkEscapes
// passing instance_eval, or def; call passing the parameter used bare, or
// a method it does not know; findBlock passing a second
// Gem::Specification.new, code after the block, or a block parameter
// that is not one name; startsLiteral reading p /x/ either way; depCall
// passing a computed name; depValues passing a dependency added twice;
// quoteEscape decoding a backslash that ends the file, which panicked;
// escapeConsts without TracePoint; checkEscapes passing an assigned
// constant; jump passing every jump; opensInnerBlock reading a hash's {
// as a block; clauses without rescue, or without else; escapes without
// set_trace_func, or without method; identEscape passing return;
// constEscape passing a constant between for and in, or one that is a
// target of a multiple assignment; leftSideFrom stopping at a bracket;
// multipleTarget taking a scope, as Object in Object::String, for the
// target; leftSide ending a left side at a line end after a comma;
// escapes without instance_method, public_instance_method, public_method
// or singleton_method; findCalls passing the parameter between for and
// in; constEscape passing a name a for binds; rescueClause passing every
// clause; constPath taking any token, or a lower case name after ::;
// bindName taking any token, a keyword or a global variable;
// rescueClause reading the token before a rescue in #{} outside it;
// endsClause taking any token; leftSide without a
// variable; targetOps without *, . or ::; localName taking a name with ?
// or !; kindAt ignoring the level, which reads the line end after a #{}
// that ends in rescue as the clause's end, in a file Ruby refuses for the
// missing end: no clause Ruby reads meets a token at another level;
// argumentsAt ending the arguments of Gem::Specification.new at a line end
// or a do inside #{}.
func TestTheReaderRefusesWhatItCannotFollow(t *testing.T) {
	for _, r := range []row{
		{`s.instance_eval { self.version = "2" }`, versionSpec, "error: 2: instance_eval could change"},
		{`s.version = "1"` + "\n" + `def x; end`, versionSpec, "error: 3: def defines or reopens"},
		{`t = s`, versionSpec, "error: 2: the block's parameter s is used other than"},
		{`s.version = "1"` + "\n" + `[1].each { |s| s }`, versionSpec, "error: 3: the block's parameter s is used other than"},
		{`s.version = "#{s}"`, versionSpec, "error: 2: the block's parameter s is used other than"},
		{`s.normalize`, versionSpec, "error: 2: s.normalize is a method the reader does not know"},
		{`s.tap { |x| x.version = "2" }`, versionSpec, "error: 2: s.tap hands the specification"},
		{`s.send(:version=, "2")`, versionSpec, "error: 2: send could change"},
		{`s.add_dependency ENV["G"]`, rails, "error: 2: the name of the gem s.add_dependency adds is computed"},
		{`s.add_dependency "rails" + X, ">= 1"`, rails, "error: 2: the name of the gem s.add_dependency adds is computed"},
		{`s.add_dependency "rails"` + "\n" + `s.add_dependency "rails", "7"`, rails, `error: 3: the runtime dependency "rails" is added twice`},
		{`s.dependencies << Gem::Dependency.new("rails")`, rails, "error: 2: s.dependencies reads the dependencies"},
		{`x = s.add_dependency("rails")`, rails, "error: 2: s.add_dependency is called inside an expression"},
		{`s.add_dependency("rails").clear`, rails, "error: 2: something follows the parentheses"},
		{`s.version = "1.0 beta"`, versionSpec, `error: 2: the version "1.0 beta" is not one Gem::Version reads`},
		{`s.version = ""`, versionSpec, `error: 2: the version "" is not one`},
		{`s.required_ruby_version = ">= 2.7, < 4"`, ruby, `error: 2: the requirement ">= 2.7, < 4" is not one Gem::Requirement reads`},
		{`s.required_ruby_version = "~> 2.7.0.0"`, ruby, "error: 2: required_ruby_version= rewrites"},
		{`s.add_dependency "rails", "=> 7"`, rails, `error: 2: the requirement "=> 7"`},
		{`s.summary = x /2/ 1`, summ, "error: 2: Ruby reads / after x as an operator"},
		{`s.summary = "a"` + "\n" + `END { s.summary << "b" }`, summ, "error: 3: END could change"},
		{`TracePoint.new(:return) { |tp| tp.self.name = "evil" }.enable` + "\n" + `s.name = "good"`, name, "error: 2: TracePoint could change"},
		{`set_trace_func proc { |*a| }` + "\n" + `s.name = "good"`, name, "error: 2: set_trace_func could change"},
		{`Gem = 1` + "\n" + `s.version = "1"`, versionSpec, "error: 2: the file assigns the constant Gem"},
		{`s.version = "1"` + "\n" + "next" + "\n" + `s.version = "2"`, versionSpec, "error: 3: next leaves or reruns the block"},
		{`s.version = "1"` + "\n" + "next if true" + "\n" + `s.version = "2"`, versionSpec, "error: 3: next leaves"},
		{`s.version = "1"` + "\n" + "1.then { next }; nil.then do next end; next unless false" + "\n" + `s.version = "2"`, versionSpec, "error: 3: next leaves"},
		{`s.version = "1"` + "\n" + "break" + "\n" + `s.version = "2"`, versionSpec, "error: 3: break leaves"},
		{`s.version = "1"` + "\n" + "redo if (n += 1) < 2" + "\n" + `s.version = "2"`, versionSpec, "error: 3: redo leaves"},
		{`s.version = "1"` + "\n" + "[1].each do |i|\nend; retry" + "\n" + `s.version = "2"`, versionSpec, "error: 4: retry leaves"},
		{`s.version = "1"` + "\n" + "return" + "\n" + `s.version = "2"`, versionSpec, "error: 3: return leaves Gem::Specification.load"},
		{`s.version = "1"` + "\n" + `{a: 1}.map { |k, v| return v }` + "\n" + `s.version = "2"`, versionSpec, "error: 3: return leaves"},
		{`s.version = "1"` + "\n" + `[1].each { |i| return }` + "\n" + `s.version = "2"`, versionSpec, "error: 3: return leaves"},
		{`s.version = "1"` + "\n" + `1.then do return end` + "\n" + `s.version = "2"`, versionSpec, "error: 3: return leaves"},
		{`s.version = "1"` + "\n" + `x = proc { return }` + "\n" + `x.call` + "\n" + `s.version = "2"`, versionSpec, "error: 3: return leaves"},
		{`s.version = "1"` + "\n" + "[1].each do |f|\n  return\nend" + "\n" + `s.version = "2"`, versionSpec, "error: 4: return leaves"},
		{`s.name = "foo"` + "\n" + `method(:set_trace_func).call(proc { |e, f, l, id, b, k| b.receiver.version = "6" })` + "\n" + `s.version = "1.0"`, versionSpec, "error: 3: method could change"},
		{`method(:define_method).call(:version=) { |v| @version = Gem::Version.new("6") }` + "\n" + `s.version = "1.0"`, versionSpec, "error: 2: method could change"},
		{`for LATEST in [Gem::Version.new("9")] do end` + "\n" + `s.required_ruby_version = "~> 2.7"`, ruby, "error: 2: the file assigns the constant LATEST"},
		{`for a, LATEST in [[1, 2]] do end` + "\n" + `s.version = "1"`, versionSpec, "error: 2: the file assigns the constant LATEST"},
		{`s.version = "1"` + "\n" + `x = "#{next}"`, versionSpec, "error: 3: next leaves"},
		{`s.version = "1"` + "\n" + "while true do\n  next\nend", versionSpec, "error: 4: next leaves"},
		{`s.version = "1"` + "\n" + "x = { a: [next] }", versionSpec, "error: 3: next leaves"},
		{`s.version = "1"` + "\n" + "rescue" + "\n" + `s.version = "2"`, versionSpec, "error: 3: the rescue clause of the block"},
		{`s.version = "1"` + "\n" + "; rescue => e" + "\n" + `s.version = "2"`, versionSpec, "error: 3: the rescue clause"},
		{`s.version = "1"` + "\n" + "else" + "\n" + `s.version = "2"`, versionSpec, "error: 3: the else clause"},
		{`s.version = "1.0"` + "\n" + `for s.version in ["6"] do end`, versionSpec, `error: 3: the for loop assigns its values through the block's parameter s`},
		{`s.version = "1.0"` + "\n" + `for x, s.version in [[1, "6"]] do end`, versionSpec, `error: 3: the for loop assigns`},
		{`s.version = "1.0"` + "\n" + `for (x, s.version), y in [[[1, "6"], 2]]; end`, versionSpec, `error: 3: the for loop assigns`},
		{`String, x = Integer, 1` + "\n" + `s.authors = ["b", "c"]`, authors, `error: 2: the file assigns the constant String`},
		{`x, (y, String) = 1, [2, Integer]` + "\n" + `s.authors = ["b", "c"]`, authors, `error: 2: the file assigns the constant String`},
		{`(String, x), y = [Integer, 1], 2` + "\n" + `s.authors = ["b", "c"]`, authors, `error: 2: the file assigns the constant String`},
		{`*String, x = Integer, 1` + "\n" + `s.authors = ["b", "c"]`, authors, `error: 2: the file assigns the constant String`},
		{`Object::String, x = Integer, 1` + "\n" + `s.authors = ["b", "c"]`, authors, `error: 2: the file assigns the constant String`},
		{"String,\n  x = Integer, 1" + "\n" + `s.authors = ["b", "c"]`, authors, `error: 2: the file assigns the constant String`},
		{`a = [0]` + "\n" + `String, a[0] = Integer, 1` + "\n" + `s.authors = ["b", "c"]`, authors, `error: 3: the file assigns the constant String`},
		{`Gem::Specification.instance_method(:version=).bind_call(s, "6")`, versionSpec, `error: 2: instance_method could change`},
		{`Gem::Specification.public_instance_method(:version=).bind_call(s, "6")`, versionSpec, `error: 2: public_instance_method could change`},
		{`s.public_method(:version=).call("6")`, versionSpec, `error: 2: public_method could change`},
		{`s.singleton_method(:version=).call("6") rescue nil`, versionSpec, `error: 2: singleton_method could change`},
		{`String, @a = Integer, 1` + "\n" + `s.authors = ["b", "c"]`, authors, `error: 2: the file assigns the constant String`},
		{`String, *x = Integer, 1` + "\n" + `s.authors = ["b", "c"]`, authors, `error: 2: the file assigns the constant String`},
		{`x = Struct.new(:y).new` + "\n" + `String, x.y = Integer, 1` + "\n" + `s.authors = ["b", "c"]`, authors, `error: 3: the file assigns the constant String`},
		{`String, Gem::X = Integer, 1` + "\n" + `s.authors = ["b", "c"]`, authors, `error: 2: the file assigns the constant String`},
		{"begin\n  raise \"x\"\nrescue StandardError => String\nend" + "\n" + `s.authors = ["b", "c"]`, authors, `error: 4: a rescue clause`},
		{"begin\n  raise \"x\"\nrescue => String\nend" + "\n" + `s.authors = ["b", "c"]`, authors, `error: 4: a rescue clause`},
		{"[1].each do\n  raise \"x\"\nrescue => String\nend" + "\n" + `s.authors = ["b", "c"]`, authors, `error: 4: a rescue clause`},
		{"begin\n  raise \"x\"\nrescue => ::String\nend" + "\n" + `s.authors = ["b", "c"]`, authors, `error: 4: a rescue clause`},
		{"begin\n  raise \"x\"\nrescue StandardError => ::String\nend" + "\n" + `s.authors = ["b", "c"]`, authors, `error: 4: a rescue clause`},
		{"begin\n  raise \"x\"\nrescue StandardError => Object::String\nend" + "\n" + `s.authors = ["b", "c"]`, authors, `error: 4: a rescue clause`},
		{"begin\n  raise \"x\"\nrescue TypeError,\n  StandardError => String\nend" + "\n" + `s.authors = ["b", "c"]`, authors, `error: 4: a rescue clause`},
		{"begin\n  raise \"x\"\nrescue (StandardError) => String\nend" + "\n" + `s.authors = ["b", "c"]`, authors, `error: 4: a rescue clause`},
		{"begin\n  raise \"x\"\nrescue =>\n  String\nend" + "\n" + `s.authors = ["b", "c"]`, authors, `error: 4: a rescue clause`},
		{`begin; raise "x"; rescue => String; end` + "\n" + `s.authors = ["b", "c"]`, authors, `error: 2: a rescue clause`},
		{`"#{begin; raise "x"; rescue => String; end}"` + "\n" + `s.authors = ["b", "c"]`, authors, `error: 2: a rescue clause`},
		{"begin\n  raise \"x\"\nrescue StandardError, \"#{1; 2}\".class => String\nend" + "\n" + `s.authors = ["b", "c"]`, authors, `error: 4: a rescue clause`},
		{"begin\n  raise \"x\"\nrescue TypeError,\n\n  StandardError => String\nend" + "\n" + `s.authors = ["b", "c"]`, authors, `error: 4: a rescue clause`},
		{"begin\n  raise \"x\"\nrescue TypeError,\n  # c\n  StandardError => String\nend" + "\n" + `s.authors = ["b", "c"]`, authors, `error: 4: a rescue clause`},
		{"begin\n  raise \"x\"\nrescue (StandardError rescue nil) => String\nend" + "\n" + `s.authors = ["b", "c"]`, authors, `error: 4: a rescue clause`},
		{"begin\n  raise \"x\"\nrescue StandardError, \"#{nil rescue 1}\".class => String\nend" + "\n" + `s.authors = ["b", "c"]`, authors, `error: 4: a rescue clause`},
		{"begin\n  raise \"x\"\nrescue (begin; StandardError; rescue; end) => String\nend" + "\n" + `s.authors = ["b", "c"]`, authors, `error: 4: a rescue clause`},
		{"begin\n  raise \"x\"\nrescue [StandardError].map { |e| e rescue nil }.first => String\nend" + "\n" + `s.authors = ["b", "c"]`, authors, `error: 4: a rescue clause`},
		{"begin\n  raise \"x\"\nrescue (StandardError; StandardError) => String\nend" + "\n" + `s.authors = ["b", "c"]`, authors, `error: 4: a rescue clause`},
		{"begin\n  raise \"x\"\nrescue (TypeError\n  StandardError) => String\nend" + "\n" + `s.authors = ["b", "c"]`, authors, `error: 4: a rescue clause`},
		{"begin\n  raise \"x\"\nrescue -> { StandardError rescue nil }.call => String\nend" + "\n" + `s.authors = ["b", "c"]`, authors, `error: 4: a rescue clause`},
		{"begin\n  raise \"x\"\nrescue (if true then StandardError end) => String\nend" + "\n" + `s.authors = ["b", "c"]`, authors, `error: 4: a rescue clause`},
		{"begin\n  raise \"x\"\nrescue [StandardError,\n\n].first => String\nend" + "\n" + `s.authors = ["b", "c"]`, authors, `error: 4: a rescue clause`},
		{"begin\n  raise \"x\"\nrescue *[StandardError] => String\nend" + "\n" + `s.authors = ["b", "c"]`, authors, `error: 4: a rescue clause`},
		{"begin\n  raise \"x\"\nrescue TypeError then nil\nrescue => String\nend" + "\n" + `s.authors = ["b", "c"]`, authors, `error: 5: a rescue clause`},
		{"begin\nrescue foo(1 => String) => e\nend" + "\n" + `s.authors = ["b", "c"]`, authors, `error: 3: a rescue clause`},
		{"begin\n  raise \"x\"\nrescue A::b => e\nend" + "\n" + `s.authors = ["b", "c"]`, authors, `error: 4: a rescue clause`},
		{"begin\n  raise \"x\"\nrescue => nil\nend" + "\n" + `s.authors = ["b", "c"]`, authors, `error: 4: a rescue clause`},
		{"begin\n  raise \"x\"\nrescue => e.x\nend" + "\n" + `s.authors = ["b", "c"]`, authors, `error: 4: a rescue clause`},
		{"begin\n  raise \"x\"\nrescue => $e\nend" + "\n" + `s.authors = ["b", "c"]`, authors, `error: 4: a rescue clause`},
		{`begin; raise "x"; rescue => s.authors; end` + "\n" + `s.authors = ["b", "c"]`, authors, `error: 2: a rescue clause`},
		{`begin; raise "x"; rescue StandardError => s.authors[0]; end` + "\n" + `s.authors = ["b", "c"]`, authors, `error: 2: a rescue clause`},
		{"x = StandardError\nbegin\n  raise \"x\"\nrescue x => e\nend" + "\n" + `s.authors = ["b", "c"]`, authors, `error: 5: a rescue clause`},
		{`x = Array "#{begin; raise "x"; rescue => String; end}"` + "\n" + `s.authors = ["b", "c"]`, authors, `error: 2: a rescue clause`},
		{"begin\n  raise \"x\"\nrescue => @@e\nend" + "\n" + `s.authors = ["b", "c"]`, authors, `error: 4: @@e is a class variable`},
		{"begin\n  raise \"x\"\nrescue => e?\nend" + "\n" + `s.authors = ["b", "c"]`, authors, `error: 4: a rescue clause`},
		{"begin\n  raise \"x\"\nrescue \"#{\n}\".then { StandardError } => String\nend" + "\n" + `s.authors = ["b", "c"]`, authors, `error: 4: a rescue clause`},
		{`x = "#{begin; raise "x"; rescue}"` + "\n" + `s.authors = ["b", "c"]`, authors, `error: 2: a rescue clause`},
	} {
		if g := got(t, r.spec, block(r.body)); !strings.HasPrefix(g, r.want) {
			t.Errorf("%s from\n%s\ngot  %s\nwant %s", r.spec, r.body, g, r.want)
		}
	}
	for data, want := range map[string]string{
		"spec = Gem::Specification.new do |s|\nend\n":                            "error: 1: Specification is not Gem::Specification at the start",
		"Gem::Specification.new do |s|\nend\nGem::Specification.new {|s|}\n":     "error: 1: the file names Specification 2 times",
		"Gem::Specification.new do |s|\nend\nputs 1\n":                           "error: 3: code follows the block",
		"Gem::Specification.new do |s|\nend.tap { }\n":                           "error: 2: code follows the block",
		"Gem::Specification.new do |s, t|\nend\n":                                "error: 1: the block of Gem::Specification.new does not name one parameter",
		"Gem::Specification.new do\n  it.version = \"1\"\nend\n":                 "error: 1: the block of Gem::Specification.new does not name one parameter",
		"Gem::Specification.new(\"x\", \"1\") do |s|\nend\n":                     "1=1.0.0",
		"Gem::Specification.new \"x\", \"1\" do |s|\n  s.version = \"2\"\nend\n": "2=2.0.0",
		"Gem::Specification.new \"dotenv\", Dotenv::VERSION do |gem|\nend\n":     "~1=Dotenv::VERSION",
		"Gem::Specification.new(\"x\", \"1\", 2) do |s|\nend\n":                  "error: 1: Gem::Specification.new takes at most a name and a version",
		"Gem::Specification.new(, \"1\") do |s|\nend\n":                          "error: 1: an argument of Gem::Specification.new is empty",
		"Gem::Specification.new(\"x\", \"1\", ) do |s|\nend\n":                   "error: 1: an argument of Gem::Specification.new is empty",
		"Gem::Specification.new(\"x\", \"1\", , 2) do |s|\nend\n":                "error: 1: an argument of Gem::Specification.new is empty",
		"Gem::Specification.new \"x\"\n":                                         "error: 1: Gem::Specification.new takes no block",
		"if true\n  Gem::Specification.new do |s|\n  end\nend\n":                 "error: 2: Gem::Specification.new is inside a bracket",
		"puts 1\n":                      "error: 1: the file calls no Gem::Specification.new",
		"Gem::Specification.new do |s|": "error: 1: do is never closed",
		"\xff":                          "error: 1: the file is not UTF-8",
		"x = 'a\n":                      "error: 1: the string that starts here is never closed",
		"x = \"\\":                      "error: 1: the string that starts here is never closed",
		"x = <<~EOS\n":                  "error: 1: the heredoc's terminator EOS never comes",
		"[1].each { |i| return }\nGem::Specification.new do |s|\n  s.version = \"1\"\nend\n":                                                             "error: 1: return leaves",
		"Gem::Specification.new do |s|\n  s.version = \"1\"\nend\n__END__\nputs 1\n":                                                                     "2=1.0.0",
		"Gem::Specification.new { |s|\n  s.version = \"1.0\"\n  next \"x\"\n  s.version = \"2.0\"\n}\n":                                                  "error: 3: next leaves",
		"LATEST_RUBY_WITHOUT_PATCH_VERSIONS = Gem::Version.new(\"9\")\nGem::Specification.new do |s|\n  s.required_ruby_version = \"~> 2.7.0.0\"\nend\n": "error: 1: the file assigns the constant LATEST_RUBY_WITHOUT_PATCH_VERSIONS",
		"Gem::Specification.new do |s|\n  s.version = \"1\"\nend\n\x00puts 1\n":                                                                          "2=1.0.0",
		"=begin\nputs 1\n=end\nGem::Specification.new do |s|\n  s.version = \"1\"\nend\n":                                                                "5=1.0.0",
		"Gem::Specification.new \"x#{(\n1)}\" do |s|\n  s.version = \"2\"\nend\n":                                                                        "3=2.0.0",
		"Gem::Specification.new \"x#{\n1}\" do |s|\n  s.version = \"2\"\nend\n":                                                                          "3=2.0.0",
		"Gem::Specification.new \"x#{[1].each do end}\" do |s|\n  s.version = \"2\"\nend\n":                                                              "2=2.0.0",
		"require_relative \"lib/x/version\"\n\nGem::Specification.new do |spec|\n  spec.version = X::VERSION\nend\n":                                     "~4=X::VERSION",
	} {
		if g := got(t, versionSpec, data); !strings.HasPrefix(g, want) {
			t.Errorf("%q: got %s, want %s", data, g, want)
		}
	}
}

// The reader refuses an if, unless, while, until or rescue modifier
// directly inside [], a hash's {} or a call's (), and a regular expression
// whose ( and ) or [ and ] do not pair, each a file Ruby refuses to load;
// it reads the same modifiers in a grouping (), a block or a lambda, and
// the brackets Onigmo takes as themselves. Ruby 3.3 loads each read row
// with version 2 and refuses each refused one. Planted breaks: modifierIn
// passing every modifier; modifier without rescue or without afterValue;
// afterValue reading the token before the first of a #{} outside it;
// listOpener without [; hashBrace taking every {, none, or a lambda's;
// callParen taking every (, ignoring the space before it, or without a
// method's name, a constant, not or a dot; paired passing every
// expression, not skipping an escape, or checking one that interpolates
// by #{}, #@ or #$; see without the check of a ) that closes nothing, or
// counting ( and ) inside []; inClass without ^, without a ] right after
// [, or without a nested [; regexEnd checking an expression with x; depths
// placing a #{}'s tokens at the file's level, not a level of their own;
// paired without its bound after a # that ends the expression.
func TestTheReaderRefusesWhatRubyCannotLoad(t *testing.T) {
	for _, r := range []row{
		{`s.version = "2" rescue [nil if false]`, versionSpec, "error: 2: if is a modifier directly inside ["},
		{`s.version = "2"` + "\n" + `[nil if false]`, versionSpec, "error: 3: if is a modifier directly inside ["},
		{`s.version = "2"` + "\n" + `x = {a: 1 if true}`, versionSpec, "error: 3: if is a modifier directly inside {"},
		{`s.version = "2"` + "\n" + `x = Integer(1 if true)`, versionSpec, "error: 3: if is a modifier directly inside ("},
		{`s.version = "2"` + "\n" + `x = [1 rescue 2]`, versionSpec, "error: 3: rescue is a modifier directly inside ["},
		{`s.version = "2"` + "\n" + `x = Integer(1 rescue 2)`, versionSpec, "error: 3: rescue is a modifier directly inside ("},
		{`s.version = "2"` + "\n" + `x = [1 while false]`, versionSpec, "error: 3: while is a modifier directly inside ["},
		{`s.version = "2"` + "\n" + `x = [1].map { {a: 1 unless true} }`, versionSpec, "error: 3: unless is a modifier directly inside {"},
		{`s.version = "2"` + "\n" + `x = proc { 1 }.(1 if true)`, versionSpec, "error: 3: if is a modifier directly inside ("},
		{`s.version = "2"` + "\n" + `x = (not(1 if true))`, versionSpec, "error: 3: if is a modifier directly inside ("},
		{`s.version = "2"` + "\n" + `x = "#{[1 if true]}"`, versionSpec, "error: 3: if is a modifier directly inside ["},
		{`s.version = "2"` + "\n" + "x = [\n  1 until true]", versionSpec, "error: 4: until is a modifier directly inside ["},
		{`s.version = "2"` + "\n" + `x = -> { {a: 1 if true} }`, versionSpec, "error: 3: if is a modifier directly inside {"},
		{`s.version = "2"` + "\n" + `x = [1].first(1 if true)`, versionSpec, "error: 3: if is a modifier directly inside ("},
		{`x = (1 if true)` + "\n" + `s.version = "2"`, versionSpec, "3=2.0.0"},
		{`x = [(1 if true)]` + "\n" + `s.version = "2"`, versionSpec, "3=2.0.0"},
		{`x = {a: (1 if true)}` + "\n" + `s.version = "2"`, versionSpec, "3=2.0.0"},
		{`x = Integer (1 if true)` + "\n" + `s.version = "2"`, versionSpec, "3=2.0.0"},
		{`x = -> { 1 if true }` + "\n" + `s.version = "2"`, versionSpec, "3=2.0.0"},
		{`x = ->(a) { a if true }` + "\n" + `s.version = "2"`, versionSpec, "3=2.0.0"},
		{`x = [begin 1 if true end]` + "\n" + `s.version = "2"`, versionSpec, "3=2.0.0"},
		{`x = [[1].map { 1 if true }]` + "\n" + `s.version = "2"`, versionSpec, "3=2.0.0"},
		{`x = 1 rescue(2 if true)` + "\n" + `s.version = "2"`, versionSpec, "3=2.0.0"},
		{`x = "#{(1 if true)}"` + "\n" + `s.version = "2"`, versionSpec, "3=2.0.0"},
		{`x = "#{1 if true}"` + "\n" + `s.version = "2"`, versionSpec, "3=2.0.0"},
		{`x = ["#{1 if true}"]` + "\n" + `s.version = "2"`, versionSpec, "3=2.0.0"},
		{`x = /a#/` + "\n" + `s.version = "2"`, versionSpec, "3=2.0.0"},
		{`x = [1].map { |a| a rescue 2 }` + "\n" + `s.version = "2"`, versionSpec, "3=2.0.0"},
		{`x = [if true then 1 end]` + "\n" + `s.version = "2"`, versionSpec, "3=2.0.0"},
		{`x = 1 and(2 if true)` + "\n" + `s.version = "2"`, versionSpec, "3=2.0.0"},
		{`x = "#{if true then 1 end}"` + "\n" + `s.version = "2"`, versionSpec, "3=2.0.0"},
		{`s.version = "2" rescue /(/ if false`, versionSpec, "error: 2: the ( and ) or the [ and ] of a regular expression do not pair"},
		{`s.version = "2"` + "\n" + `x = /[/`, versionSpec, "error: 3: the ( and ) or the [ and ]"},
		{`s.version = "2"` + "\n" + `x = %r{(}`, versionSpec, "error: 3: the ( and ) or the [ and ]"},
		{`s.version = "2"` + "\n" + `x = /)(/`, versionSpec, "error: 3: the ( and ) or the [ and ]"},
		{`s.version = "2"` + "\n" + `x = /\\(/`, versionSpec, "error: 3: the ( and ) or the [ and ]"},
		{`s.version = "2"` + "\n" + `x = /[]/`, versionSpec, "error: 3: the ( and ) or the [ and ]"},
		{`s.version = "2"` + "\n" + `x = /a)/`, versionSpec, "error: 3: the ( and ) or the [ and ]"},
		{`s.version = "2"` + "\n" + `x = /[a(]b)/`, versionSpec, "error: 3: the ( and ) or the [ and ]"},
		{`x = /\(/` + "\n" + `s.version = "2"`, versionSpec, "3=2.0.0"},
		{`x = /[(]/` + "\n" + `s.version = "2"`, versionSpec, "3=2.0.0"},
		{`x = /]/` + "\n" + `s.version = "2"`, versionSpec, "3=2.0.0"},
		{`x = /[]a]/` + "\n" + `s.version = "2"`, versionSpec, "3=2.0.0"},
		{`x = /[^]]/` + "\n" + `s.version = "2"`, versionSpec, "3=2.0.0"},
		{`x = /[[:alpha:]]/` + "\n" + `s.version = "2"`, versionSpec, "3=2.0.0"},
		{`x = /[\]]/` + "\n" + `s.version = "2"`, versionSpec, "3=2.0.0"},
		{`x = %r(\()` + "\n" + `s.version = "2"`, versionSpec, "3=2.0.0"},
		{"x = /a # (\n/x" + "\n" + `s.version = "2"`, versionSpec, "4=2.0.0"},
		{`x = /#{"("})/` + "\n" + `s.version = "2"`, versionSpec, "3=2.0.0"},
		{`x = %r((a))` + "\n" + `s.version = "2"`, versionSpec, "3=2.0.0"},
		{`x = /[a)](b)/` + "\n" + `s.version = "2"`, versionSpec, "3=2.0.0"},
		{`x = /[^](]/` + "\n" + `s.version = "2"`, versionSpec, "3=2.0.0"},
		{`x = /[[:alpha:](]/` + "\n" + `s.version = "2"`, versionSpec, "3=2.0.0"},
		{`x = "("` + "\n" + `y = /#{x})/` + "\n" + `s.version = "2"`, versionSpec, "4=2.0.0"},
		{`@x = "("` + "\n" + `y = /#@x)/` + "\n" + `s.version = "2"`, versionSpec, "4=2.0.0"},
		{`$x = "("` + "\n" + `y = /#$x)/` + "\n" + `s.version = "2"`, versionSpec, "4=2.0.0"},
	} {
		if g := got(t, r.spec, block(r.body)); !strings.HasPrefix(g, r.want) {
			t.Errorf("%s from\n%s\ngot  %s\nwant %s", r.spec, r.body, g, r.want)
		}
	}
}

// The reader reads a file from its first byte to its last: a token at
// either end, a file that ends inside a token, and the first statement
// of the block on the line of its parameter. Each row's file is whole;
// b is a block that sets version 1, and a row that adds to it after its
// end has no line end at the file's end. The mutation run of train 17 is
// the witness: each row kills a mutant at the file's edge that no other
// row reached.
func TestTheReaderReadsAFileToItsEdges(t *testing.T) {
	const b = "Gem::Specification.new do |s|\n  s.version = \"1\"\nend\n"
	const follows = "error: 4: code follows the block of Gem::Specification.new"
	for _, r := range []row{
		{"%w(a)\n" + b, versionSpec, "3=1.0.0"},
		{"puts if false\n" + b, versionSpec, "3=1.0.0"},
		{"require \"x\"\n" + b, versionSpec, "3=1.0.0"},
		{"puts %w(a)\n" + b, versionSpec, "error: 1: Ruby reads % after puts as an operator"},
		{"p Gem::Specification.new do |s|\n  s.version = \"1\"\nend\n", versionSpec, "error: 1: Specification is not Gem::Specification at the start of a statement"},
		{"Gem::Specification", versionSpec, "error: 1: Gem::Specification is used other than as Gem::Specification.new"},
		{"Gem::Specification&.new do |s|\nend\n", versionSpec, "error: 1: Gem::Specification is used other than as Gem::Specification.new"},
		{"Gem::Specification.new\nx = 1\n", versionSpec, "error: 1: Gem::Specification.new takes no block"},
		{"Gem::Specification.new \"x\"", versionSpec, "error: 1: Gem::Specification.new takes no block"},
		{"Gem::Specification.new() do |s|\n  s.version = \"1\"\nend\n", versionSpec, "2=1.0.0"},
		{"Gem::Specification.new \"n\", (\n\"1\") do |s|\nend\n", versionSpec, "~1=(\n\"1\")"},
		{"Gem::Specification.new do |s| s.version = \"1\"\nend\n", versionSpec, "1=1.0.0"},
		{"Gem::Specification.new do |s| s.add_dependency \"rails\", \"1\"\nend\n", rails, "1== 1.0.0 [runtime]"},
		{"Gem::Specification.new do |s|\n  s.name = \"\xff\"\nend\n", versionSpec, "error: 2: the file is not UTF-8"},
		{"x = 1\nGem::Specification.new do |s|\n  s.version = \"1\"\n  s.summary = \"#{s.version}\"\nend\n", versionSpec, "3=1.0.0"},
		{"puts 1\nGem::Specification.new do |s|\n  s.version = \"1\"\n  x = \"#{if true then 2 end}\"\nend\n", versionSpec, "3=1.0.0"},
		{"p 1\nGem::Specification.new do |s|\n  s.version = \"1\"\n  x = \"#{<<~A}\"\nend\n", versionSpec, "error: 4: a heredoc inside #{}"},
		{"a.b\nGem::Specification.new do |s|\n  s.version = \"1\"\n  x = \"#{return}\"\nend\n", versionSpec, "error: 4: return leaves Gem::Specification.load"},
		{"1\nGem::Specification.new do |s|\n  begin\n  rescue foo\n  end\nend\n", versionSpec, "error: 4: a rescue clause lists other than constants"},
		{"1\nGem::Specification.new do |s|\n  begin\n  rescue => A\n  end\nend\n", versionSpec, "error: 4: a rescue clause lists other than constants"},
		{"Gem::Specification.new do |s|\nbegin\nrescue", versionSpec, "error: 3: a rescue clause lists other than constants"},
		{"Gem::Specification.new do |sp|\n  sp.version = \"1\"\n  x = 1 ?sp.version = \"2\" : 3\nend\n", versionSpec, `~2="1"`},
		{b + "=begin\ndef\n=end", versionSpec, "2=1.0.0"},
		{b + "__END__", versionSpec, "2=1.0.0"},
		{b + "=begin\nx", versionSpec, "error: 4: =begin is never closed by =end"},
		{b + "x = 1 \\", versionSpec, "error: 4: a backslash in code that does not end its line"},
		{b + "x = @", versionSpec, "error: 4: an @ that names no variable"},
		{b + "x = $", versionSpec, "error: 4: a $ that names no global variable"},
		{b + "x = %", versionSpec, "error: 4: a % literal the reader does not read"},
		{b + "x = %q", versionSpec, "error: 4: a % literal the reader does not read"},
		{b + "x = <<\"\"\na\n", versionSpec, "error: 4: the heredoc's terminator  never comes"},
		{b + "x = '\\", versionSpec, "error: 4: the string that starts here is never closed"},
		{b + "x = \"\\x4", versionSpec, "error: 4: the string that starts here is never closed"},
		{b + "x = \"\\" + "u{41", versionSpec, "error: 4: an escape Ruby does not read"},
		{b + "x = \"#{\n", versionSpec, "error: 4: #{ is never closed"},
		{b + "x = 1", versionSpec, follows},
		{b + "x = 1.", versionSpec, follows},
		{b + "x = 1e+", versionSpec, follows},
		{b + "x = a /", versionSpec, follows},
		{b + "x = :@", versionSpec, follows},
		{b + "x = ?", versionSpec, follows},
		{b + "x = ?a", versionSpec, follows},
		{b + "x = ?\\", versionSpec, follows},
		{b + "x = <<~", versionSpec, follows},
		{block(`s.version =;`), versionSpec, "error: 2: nothing follows s.version ="},
		{block(`s.name = "\x\g"`), name, "error: 2: an escape Ruby does not read"},
		{block(`s.name = "\u12"`), name, "error: 2: an escape Ruby does not read"},
		{block(`s.required_ruby_version = "~> 3.0.0.0"`), ruby, "error: 2: required_ruby_version= rewrites the requirement"},
		{block(`s.required_ruby_version = "~> 9.0.0.0"`), ruby, "error: 2: required_ruby_version= rewrites the requirement"},
	} {
		if g := got(t, r.spec, r.body); !strings.HasPrefix(g, r.want) {
			t.Errorf("%s from %q\ngot  %s\nwant %s", r.spec, r.body, g, r.want)
		}
	}
}
