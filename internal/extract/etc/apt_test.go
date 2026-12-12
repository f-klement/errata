package etc

import (
	"errors"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// aptSpec is a spec of key over the files of etc/apt/apt.conf.d.
func aptSpec(key string) Spec {
	return Spec{Where: core.Where{Files: []string{"etc/apt/apt.conf.d/*"}}, Key: key}
}

// aptMainSpec is aptSpec with etc/apt/apt.conf listed first.
func aptMainSpec(key string) Spec {
	return Spec{Where: core.Where{Files: []string{"etc/apt/apt.conf", "etc/apt/apt.conf.d/*"}}, Key: key}
}

// apt reads a name as apt.conf(5) says: "Option specification is given
// with a double colon notation", and "A new scope can be opened with curly
// braces", so Scope::Key and Scope { Key } are one name; "Case is not
// significant in names"; an option set again takes the new value ("you can
// override the option in the same way as any other option by reassigning a
// new value"). apt-config 3.0.4 dumped each fixture below as the want says,
// and python-apt 3.0.0 read A::B and C for A { B "x" }; C "y";. Planted
// breaks: settle appending a scalar set again; the scope left off a nested
// name; a } that ends a statement leaving its block open.
func TestAptNamesAndScalars(t *testing.T) {
	runReads(t, []readCase{
		{"nested and :: forms are one key, the last wins", map[string]string{
			"apt.conf.d/50unattended-upgrades": "Unattended-Upgrade::Automatic-Reboot \"false\";\nunattended-upgrade {\n  Automatic-Reboot \"true\";\n};\n",
		}, one("apt.conf.d/50unattended-upgrades", "Unattended-Upgrade::Automatic-Reboot"), "apt.conf.d/50unattended-upgrades:3=true"},
		{"a later drop-in's scalar wins", map[string]string{
			"etc/apt/apt.conf.d/50unattended-upgrades": "Unattended-Upgrade::Automatic-Reboot \"false\";\n",
			"etc/apt/apt.conf.d/99-local":              "Unattended-Upgrade { Automatic-Reboot \"true\"; };\n",
			"etc/apt/apt.conf.d/20auto-upgrades":       "APT::Periodic::Unattended-Upgrade \"1\";\n",
		}, aptSpec("unattended-upgrade::automatic-reboot"), "etc/apt/apt.conf.d/99-local:1=true"},
		{"apt.conf after the drop-ins", map[string]string{
			"etc/apt/apt.conf":         "A::B \"main\";\n",
			"etc/apt/apt.conf.d/zz-99": "A::B \"part\";\n",
		}, aptMainSpec("A::B"), "etc/apt/apt.conf:1=main"},
		{"a scope's own value", map[string]string{"apt.conf": "A \"v\" { B \"w\"; };\n"}, one("apt.conf", "a"), "apt.conf:1=v"},
		{"a } ends a statement and closes the block", map[string]string{"apt.conf": "A { B \"x\" };\nC \"y\";\n"}, one("apt.conf", "c"), "apt.conf:2=y"},
		{"a statement over lines takes the line its value starts on", map[string]string{"apt.conf": "A::B\n  \"v\"\n;\n"}, one("apt.conf", "a::b"), "apt.conf:2=v"},
		// T::A:: { "a"; } is the bug apt.conf(5) names: an option named ::, not a list member.
		{"the option named ::", map[string]string{"apt.conf": "T::A:: { \"a\"; };\nT::A:: { \"b\"; };\n"}, one("apt.conf", "t::a::::"), "apt.conf:2=b"},
		{"the option named :: is a child of T::A", map[string]string{"apt.conf": "T::A:: { \"a\"; };\nT::A:: { \"b\"; };\n"}, one("apt.conf", "t::a::"), "apt.conf:2=b"},
	})
	// Options do not inherit from their scope, and T::A gains no value from
	// the :: bug: each name holds a name below it and no value, which the
	// key without :: refuses (TestAptListsAndClear).
	for _, c := range []struct{ file, key, want string }{
		{"A { B \"x\"; };\n", "a", "apt.conf:1: a holds names below it and no value of its own, or an empty one; read them as a list with the key a::"},
		{"T::A:: { \"a\"; };\n", "t::a", "apt.conf:1: t::a holds names below it and no value of its own"},
	} {
		_, err := extract(t, map[string]string{"apt.conf": c.file}, one("apt.conf", c.key))
		extracttest.WantError(t, err, c.want)
	}
}

// A list, "a scope including a single string enclosed in quotes followed by
// a semicolon" (apt.conf(5)), gives each member, and a later file adds to
// it: "Reopening a scope (or using the syntax described below with an
// appended ::) will not override previously written entries." A key that
// ends in :: reads what python-apt's value_list reads, and
// unattended-upgrades with it: every name directly below the key, named or
// not, in the order apt made them. #clear erases "the specified element and
// all its descendants", and a scope above the key with it; a child it names
// stays with the empty value (Configuration::Clear). python-apt 3.0.0 over
// libapt-pkg 3.0.4 read each fixture as the want says. Planted breaks:
// aptClearOf ignoring a clear of a scope above the key; aptOrder reading
// apt.conf first; the scalar slot kept at a #clear; a #clear of K:: taken
// as one of K; an empty value of a list's key refused as FindVector's; a
// key without :: on a list's name read as Find's empty answer, with no
// value of its own or an empty one.
func TestAptListsAndClear(t *testing.T) {
	runReads(t, []readCase{
		{"members across drop-ins in apt's order", map[string]string{
			"etc/apt/apt.conf.d/50unattended-upgrades": "Unattended-Upgrade::Origins-Pattern {\n  \"origin=Debian,codename=${distro_codename},label=Debian-Security\";\n  \"o=a\";\n};\n",
			"etc/apt/apt.conf.d/60-more":               "Unattended-Upgrade::Origins-Pattern:: \"o=c\";\n",
			"etc/apt/apt.conf":                         "unattended-upgrade { origins-pattern { \"o=d\"; }; };\n",
		}, aptMainSpec("Unattended-Upgrade::Origins-Pattern::"),
			"etc/apt/apt.conf.d/50unattended-upgrades:2=origin=Debian,codename=${distro_codename},label=Debian-Security !lit | etc/apt/apt.conf.d/50unattended-upgrades:3=o=a | etc/apt/apt.conf.d/60-more:1=o=c | etc/apt/apt.conf:1=o=d"},
		{"a named member is in the list", map[string]string{
			"apt.conf": "U::O { \"a\"; };\nU::O::extra \"o=Debian,a=proposed-updates\";\n",
		}, one("apt.conf", "u::o::"), "apt.conf:1=a | apt.conf:2=o=Debian,a=proposed-updates"},
		{"a named member alone", map[string]string{"apt.conf": "L::x \"evil\";\n"}, one("apt.conf", "l::"), "apt.conf:1=evil"},
		{"and the members beside it", map[string]string{"apt.conf": "L \"\";\nL:: \"a\";\n"}, one("apt.conf", "l::"), "apt.conf:2=a"},
		{"a member does not hide the value", map[string]string{"apt.conf": "K:: \"false\";\nK \"true\";\n"}, one("apt.conf", "k"), "apt.conf:2=true"},
		{"nor the value a member", map[string]string{"apt.conf": "K \"true\";\nK:: \"false\";\n"}, one("apt.conf", "k"), "apt.conf:1=true"},
		{"a named member set again keeps its place", map[string]string{"apt.conf": "L::x \"1\";\nL:: \"m\";\nL::x \"2\";\nL::y::z \"deep\";\n"},
			one("apt.conf", "l::"), "apt.conf:3=2 | apt.conf:2=m | apt.conf:4="},
		{"#clear drops the members before it", map[string]string{
			"etc/apt/apt.conf.d/50a": "L { \"a\"; \"b\"; };\n",
			"etc/apt/apt.conf.d/60b": "#clear l;\nL:: \"c\";\n",
		}, aptSpec("L::"), "etc/apt/apt.conf.d/60b:2=c"},
		{"#clear of a member's name empties it in place", map[string]string{"apt.conf": "L { \"a\"; };\nL::x \"evil\";\n#clear L::x;\nL::y \"z\";\n"},
			one("apt.conf", "l::"), "apt.conf:1=a | apt.conf:3= | apt.conf:4=z"},
		{"#clear K:: clears nothing", map[string]string{"apt.conf": "L { \"a\"; \"b\"; };\n#clear L::;\nL:: \"c\";\n"},
			one("apt.conf", "l::"), "apt.conf:1=a | apt.conf:1=b | apt.conf:3=c"},
		{"#clear of a scope above", map[string]string{"apt.conf": "S::K \"x\";\nS::L:: \"m\";\n#clear S;\nS::L \"y\";\n"}, one("apt.conf", "S::K"), ""},
		{"#clear of a name below leaves the key", map[string]string{"apt.conf": "S::K \"x\";\n#clear S::K::Deeper;\n#clear S::;\n"}, one("apt.conf", "S::K"), "apt.conf:1=x"},
		{"a value set, cleared and set again", map[string]string{"apt.conf": "K \"a\";\nK:: \"m\";\n#clear K;\nK \"b\";\n"}, one("apt.conf", "k"), "apt.conf:4=b"},
		{"a named member set again after a #clear comes after the others", map[string]string{"apt.conf": "L::x \"1\";\n#clear L;\nL:: \"m\";\nL::x \"2\";\n"},
			one("apt.conf", "l::"), "apt.conf:3=m | apt.conf:4=2"},
		{"a member set and cleared, then another", map[string]string{"apt.conf": "K:: \"m\";\n#clear K;\nK:: \"n\";\n"}, one("apt.conf", "k::"), "apt.conf:3=n"},
	})
	// A list's key that holds a value of its own too is read one way by
	// FindVector and another by value_list. A key without :: on a name that
	// holds names below it and no value is Find's empty answer, which a rule
	// that allows an empty result would pass whatever the list holds. An
	// empty value of its own beside the names is refused the same way: it
	// may stand for either reader's form, and a deny rule over "" passes.
	for _, c := range []struct{ file, key, want string }{
		{"K:: \"false\";\nK \"true\";\n", "k::", `apt.conf:2: k holds the value "true" of its own as well as any names below it; apt's FindVector reads that value split at commas`},
		{"U::O { \"o=Debian\"; };\nU::O::p \"a=proposed-updates\";\n", "u::o", "apt.conf:1: u::o holds names below it and no value of its own, or an empty one; read them as a list with the key u::o::"},
		{"L { \"a\"; };\nL::x \"evil\";\n", "l", "apt.conf:1: l holds names below it"},
		{"K \"\";\nK:: \"m\";\n", "k", "apt.conf:2: k holds names below it and no value of its own, or an empty one"},
		{"U::O \"\" { \"a=proposed\"; };\n", "u::o", "apt.conf:1: u::o holds names below it and no value of its own, or an empty one"},
	} {
		_, err := extract(t, map[string]string{"apt.conf": c.file}, one("apt.conf", c.key))
		extracttest.WantError(t, err, c.want)
	}
}

// A template's block may leave a #clear out of the rendered file, so one
// inside a block erases nothing, and marks what it would erase not
// literal, whether the block's tags sit in // comments or not. Planted
// break: aptClear never asking the template's blocks.
func TestAptClearInATemplateBlock(t *testing.T) {
	block := func(body string) map[string]string {
		return map[string]string{"apt.conf.d/50x.j2": "L { \"a\"; };\nL::n \"b\";\nK \"true\";\n// {% if x %}\n" + body + "\n// {% endif %}\n"}
	}
	runReads(t, []readCase{
		{"the list", block("#clear L;"), one("apt.conf.d/50x.j2", "l::"), "apt.conf.d/50x.j2:1=a !lit | apt.conf.d/50x.j2:2=b !lit"},
		{"a named member", block("#clear L::n;"), one("apt.conf.d/50x.j2", "l::"), "apt.conf.d/50x.j2:1=a | apt.conf.d/50x.j2:2=b !lit"},
		{"the value", block("#clear K;"), one("apt.conf.d/50x.j2", "k"), "apt.conf.d/50x.j2:3=true !lit"},
		{"a value set after it is literal", map[string]string{"apt.conf.d/50x.j2": "K \"true\";\n// {% if x %}\n#clear K;\n// {% endif %}\nK \"false\";\n"},
			one("apt.conf.d/50x.j2", "k"), "apt.conf.d/50x.j2:5=false"},
	})
}

// apt reads a line's comments as ReadConfigFile drops them: // and # outside
// double quotes to the end of the line, wherever on it, a # before clear,
// include or x-apt-configure-index kept as the directive, and /* */ over
// lines; a tab is eight spaces, and a vertical tab and a form feed are white
// space as C's isspace has them; quoted strings after a name join with one
// space, an empty one too, and an unquoted value reads %XX as its byte when
// both X are hex digits, in either case, and keeps it as written otherwise.
// apt-config 3.0.4 dumped T::X "v#notcomment", T::Y "a b" and T::Z "a b"
// for the first such fixture, and python-apt 3.0.0 over libapt-pkg 3.0.4
// read each fixture from "white space" on as the want says. Planted
// breaks: cutAptLineComment counting no quotes; cSpace without \v or \f;
// a */ at the start of a line, an empty /**/ and an empty "" each read as
// none; each bound of isHex and hexVal moved by one; %X at a word's end
// read as a pair; cWordStep's space for every byte of a run, or none.
func TestAptCommentsAndWords(t *testing.T) {
	runReads(t, []readCase{
		{"comments", map[string]string{"apt.conf": "// A \"1\";\n# A \"2\";\nA \"3\"; // A \"4\";\nA \"5\"; # A \"6\";\n/* A \"7\";\nA \"8\"; */ A \"9\";\nA \"x//y#z/*w\";\nA/*c*/ \"10\";\n#Clear A;\n"},
			one("apt.conf", "a"), "apt.conf:8=10"},
		{"the last of them", map[string]string{"apt.conf": "A \"x//y#z/*w\";\n"}, one("apt.conf", "a"), "apt.conf:1=x//y#z/*w"},
		{"words", map[string]string{"apt.conf": "Y \"a\"   \"b\";\nY \"a\"\n\"b\";\nZ a%20b;\nW \"%20\";\nT \"\tq\";\nU [a b]x;\n"},
			Spec{Where: where("apt.conf"), Key: "y"}, "apt.conf:2=a b"},
		{"%XX unquoted", map[string]string{"apt.conf": "Z a%20b;\n"}, one("apt.conf", "z"), "apt.conf:1=a b"},
		{"%XX kept in quotes", map[string]string{"apt.conf": "W \"%20\";\n"}, one("apt.conf", "w"), "apt.conf:1=%20"},
		{"a tab is eight spaces", map[string]string{"apt.conf": "T \"\tq\";\n"}, one("apt.conf", "t"), "apt.conf:1=        q"},
		{"a [] span is one word", map[string]string{"apt.conf": "U [a b]x;\n"}, one("apt.conf", "u"), "apt.conf:1=[a b]x"},
		{"crlf", map[string]string{"apt.conf": "A \"1\";\r\nA \"2\";\r\n"}, one("apt.conf", "a"), "apt.conf:2=2"},
		{"x-apt-configure-index sets nothing", map[string]string{"apt.conf": "#x-apt-configure-index \"/usr/share/doc/apt/examples/configure-index\";\nA \"1\";\n"}, one("apt.conf", "a"), "apt.conf:2=1"},
		{"a template's tag is not literal", map[string]string{"apt.conf.d/50x.j2": "A \"{{ a }}\";\n"}, one("apt.conf.d/50x.j2", "a"), "apt.conf.d/50x.j2:1={{ a }} !lit"},
		// unattended-upgrades reads $name, ${name} and $$ through string.Template.
		{"every $ is not literal", map[string]string{"apt.conf": "O { \"a=$distro_codename-proposed\"; \"a=${distro_id}\"; \"a$$b\"; \"a=b\"; };\n"},
			one("apt.conf", "o::"), "apt.conf:1=a=$distro_codename-proposed !lit | apt.conf:1=a=${distro_id} !lit | apt.conf:1=a$$b !lit | apt.conf:1=a=b"},
		{"a $ that starts the value", map[string]string{"apt.conf": "O:: \"$distro_id\";\n"}, one("apt.conf", "o::"), "apt.conf:1=$distro_id !lit"},
		{"white space: a vertical tab", map[string]string{"apt.conf": "A\v\"x\";\n"}, one("apt.conf", "a"), "apt.conf:1=x"},
		{"a form feed", map[string]string{"apt.conf": "B\f\"y\";\n"}, one("apt.conf", "b"), "apt.conf:1=y"},
		{"a run of them between strings", map[string]string{"apt.conf": "C \"p\"\v\f\"q\";\n"}, one("apt.conf", "c"), "apt.conf:1=p q"},
		{"a run of spaces is one", map[string]string{"apt.conf": "Y \"a\"   \"b\";\n"}, one("apt.conf", "y"), "apt.conf:1=a b"},
		{"an empty string joins too", map[string]string{"apt.conf": "A \"\" \"b\";\n"}, one("apt.conf", "a"), "apt.conf:1= b"},
		{"an empty string in a name", map[string]string{"apt.conf": "A\"\" \"v\";\n"}, one("apt.conf", "a"), "apt.conf:1=v"},
		{"a */ that starts a line", map[string]string{"apt.conf": "/* a\n*/ A \"1\";\n"}, one("apt.conf", "a"), "apt.conf:2=1"},
		{"an empty /**/", map[string]string{"apt.conf": "A/**/ \"1\";\n"}, one("apt.conf", "a"), "apt.conf:1=1"},
		{"%XX at each bound of the hex digits", map[string]string{"apt.conf": "Z %39%4F%6a%6f%4A%3a;\n"}, one("apt.conf", "z"), "apt.conf:1=9OjoJ:"},
		{"%XX past them is kept", map[string]string{"apt.conf": "Z x%g1%G1%`1%@1%:1%/1;\n"}, one("apt.conf", "z"), "apt.conf:1=x%g1%G1%`1%@1%:1%/1"},
		{"%X at the end is kept", map[string]string{"apt.conf": "Z a%2;\n"}, one("apt.conf", "z"), "apt.conf:1=a%2"},
		{"a file of comments sets nothing", map[string]string{"apt.conf": "// nothing\n"}, one("apt.conf", "a"), ""},
	})
}

// files: reads only the drop-ins apt reads, as GetListOfFilesInDir picks
// them: no extension or .conf, letters, digits, _, -, : and ., no leading
// and no trailing ., by name. apt-config 3.0.4 read 60a:b and 70a.b.conf
// and passed over 50x.dpkg-old and 80a+b. Planted breaks: aptReads taking
// any extension, or none; isAlnum refusing A.
func TestAptDropInNames(t *testing.T) {
	files := map[string]string{
		"etc/apt/apt.conf.d/50unattended-upgrades":          "K:: \"50\";\n",
		"etc/apt/apt.conf.d/50unattended-upgrades.dpkg-old": "K:: \"old\";\n",
		"etc/apt/apt.conf.d/50unattended-upgrades.ucf-dist": "K:: \"dist\";\n",
		"etc/apt/apt.conf.d/60a:b":                          "K:: \"colon\";\n",
		"etc/apt/apt.conf.d/70a.b.conf":                     "K:: \"conf\";\n",
		"etc/apt/apt.conf.d/80a+b":                          "K:: \"plus\";\n",
		"etc/apt/apt.conf.d/.hidden":                        "K:: \"hidden\";\n",
		"etc/apt/apt.conf.d/90x.":                           "K:: \"dot\";\n",
		"etc/apt/apt.conf.d/00first.j2":                     "K:: \"tpl\";\n",
		"etc/apt/apt.conf.d/Zed":                            "K:: \"upper\";\n",
		"etc/apt/apt.conf.d/40A":                            "K:: \"A\";\n",
	}
	runReads(t, []readCase{{"names", files, aptSpec("k::"),
		"etc/apt/apt.conf.d/00first.j2:1=tpl | etc/apt/apt.conf.d/40A:1=A | etc/apt/apt.conf.d/50unattended-upgrades:1=50 | etc/apt/apt.conf.d/60a:b:1=colon | etc/apt/apt.conf.d/70a.b.conf:1=conf | etc/apt/apt.conf.d/Zed:1=upper"}})
	runReads(t, []readCase{{"a file named outright is read", files, one("etc/apt/apt.conf.d/50unattended-upgrades.dpkg-old", "k::"), "etc/apt/apt.conf.d/50unattended-upgrades.dpkg-old:1=old"}})
}

// #include reads a file, or a directory's drop-ins when its path ends in /,
// in place, under /etc/apt below the directory that stands for it. One apt
// cannot read, a relative one errata cannot place, one outside the
// repository and one nested past apt's limit make the read an error, so no
// rule passes on what it would set. Planted break: an include not there
// passed over.
func TestAptIncludes(t *testing.T) {
	runReads(t, []readCase{
		{"a file and a directory", map[string]string{
			"etc/apt/apt.conf":         "K:: \"a\";\n#include \"/etc/apt/extra.conf\";\n#include /etc/apt/more.d/;\nK:: \"z\";\n",
			"etc/apt/extra.conf":       "K:: \"extra\";\n",
			"etc/apt/more.d/b":         "K:: \"b\";\n",
			"etc/apt/more.d/a.conf":    "K:: \"a2\";\n",
			"etc/apt/more.d/c.disable": "K:: \"no\";\n",
		}, one("etc/apt/apt.conf", "k::"), "etc/apt/apt.conf:1=a | etc/apt/extra.conf:1=extra | etc/apt/more.d/a.conf:1=a2 | etc/apt/more.d/b:1=b | etc/apt/apt.conf:4=z"},
		{"from a drop-in, /etc/apt is above apt.conf.d", map[string]string{
			"etc/apt/apt.conf.d/50x": "#include /etc/apt/x.conf;\n",
			"etc/apt/x.conf":         "K \"x\";\n",
		}, aptSpec("k"), "etc/apt/x.conf:1=x"},
	})
	for _, c := range []struct {
		files map[string]string
		want  string
	}{
		{map[string]string{"etc/apt/apt.conf": "#include /etc/apt/missing.conf;\n"}, "etc/apt/missing.conf"},
		{map[string]string{"etc/apt/apt.conf": "#include extra.conf;\n"}, `etc/apt/apt.conf: line 1: #include "extra.conf" names "extra.conf", a relative path, which apt opens from the directory it runs in`},
		{map[string]string{"etc/apt/apt.conf": "#include /usr/share/apt/x.conf;\n"}, `names "/usr/share/apt/x.conf", outside the repository, whose values errata cannot read; only a path under /etc/apt is read`},
		{map[string]string{"etc/apt/apt.conf": "#include /etc/apt/none.d/;\n"}, `names the directory "etc/apt/none.d", of which the repository tracks no file`},
		{map[string]string{"etc/apt/apt.conf": "#include /etc/apt/apt.conf;\n"}, "includes nest more than 11 deep, the limit of apt"},
	} {
		_, err := extract(t, c.files, one("etc/apt/apt.conf", "k"))
		extracttest.WantError(t, err, c.want)
	}
}

// A file apt refuses is an error, as is one apt reads short, where errata
// would return a value apt may not hold: a block never closed, a } that
// closes none and a /* that never closes, each of which apt 3.0.4 read to
// the end of the file without a word. Each refusal names its line, a NUL
// or a lone CR as the file's first or last byte too. Planted breaks: end
// not checking the open blocks; a CR at the end read as one before a LF;
// the NUL check passing over the first byte.
func TestAptRefuses(t *testing.T) {
	for _, c := range []struct{ file, want string }{
		{"A \"x\"\n", `apt.conf: line 1: the statement "A \"x\"" has no ; to end it`},
		{"A { B \"x\";\n", "apt.conf: line 1: a block that opens here never closes"},
		{"A \"x\";\n}\n", "apt.conf: line 2: a } closes no block"},
		{"A \"x\"; /* open\nA \"y\";\n", "apt.conf: line 1: a /* comment that opens here never closes"},
		{"A x y;\n", `apt.conf: line 1: more after the value "y"`},
		{"A { #clear X; };\n", "apt.conf: line 1: #clear inside a block, where apt runs no directive"},
		{"#clearall X;\n", "apt.conf: line 1: #clearall, a directive apt does not know"},
		{"#clear;\n", "apt.conf: line 1: #clear names no option to clear"},
		{"{ A \"x\"; };\n", "apt.conf: line 1: a block opens with no name"},
		{"\"A \"x\";\n", "apt.conf: line 1: the statement"},
		{"[A \"x\";\n", `apt.conf: line 1: a name with a " or a [ that does not close`},
		{"#clear \"v\" { B \"x\"; };\n", `apt.conf: line 1: the name "#clear" starts with #`},
		{"A \"x\";\nB \"\x00\";\n", "apt.conf: line 2: a NUL byte"},
		{"A \"x\";\rB \"y\";\n", "apt.conf: line 1: a carriage return that ends no line"},
		{"\x00A \"x\";\n", "apt.conf: line 1: a NUL byte"},
		{"\rA \"x\";\n", "apt.conf: line 1: a carriage return that ends no line"},
		{"A \"x\";\r", "apt.conf: line 1: a carriage return that ends no line"},
	} {
		_, err := extract(t, map[string]string{"apt.conf": c.file}, one("apt.conf", "a"))
		extracttest.WantError(t, err, c.want)
	}
}

// A templated drop-in whose Jinja tags stand outside quotes, as the
// common Ansible roles write {{ ansible_managed }} and {% for %} lines, is
// refused in words that name the tag, not apt's word for the { it reads;
// a tag inside a quoted value or a // comment leaves apt's refusal as it
// is. Planted breaks: readApt not asking aptTemplateTag; aptTemplateTag
// reading the // comment.
func TestAptTemplateTagRefusal(t *testing.T) {
	for _, c := range []struct{ file, want string }{
		{"{{ ansible_managed | comment }}\nA \"x\";\n", "apt.conf.d/50x.j2: line 1: Jinja template syntax, {% %}, {{ }} or {# #}, outside double quotes, which is no part of apt's grammar (apt would read: a block opens with no name)"},
		{"O {\n{% for o in origins %}\n  \"{{ o }}\";\n{% endfor %}\n};\n", "apt.conf.d/50x.j2: line 2: Jinja template syntax"},
		{"{# managed #}\n", "apt.conf.d/50x.j2: line 1: Jinja template syntax"},
		{"A \"{{ a }}\" { \"b\";\n", "apt.conf.d/50x.j2: line 1: a block that opens here never closes"},
		{"A \"x\" // {{ note }}\n", "apt.conf.d/50x.j2: line 1: the statement"},
	} {
		_, err := extract(t, map[string]string{"apt.conf.d/50x.j2": c.file}, one("apt.conf.d/50x.j2", "a"))
		extracttest.WantError(t, err, c.want)
	}
}

// files: over the drop-ins of an apt.conf.d reads the apt.conf beside it
// too, after them, when git tracks one, as pkgInitConfig reads
// Dir::Etc::parts and then Dir::Etc::main; libapt-pkg 3.0.4 read A as
// main for the first fixture. A repository with no apt.conf reads the
// drop-ins alone, and an apt.conf files: lists is read once. A directory
// of another name is no apt.conf.d, and the apt.conf above it is not read.
// Planted breaks: mains returning none; aptMain taking any directory.
func TestAptMainBesideDropIns(t *testing.T) {
	runReads(t, []readCase{
		{"apt.conf last", map[string]string{
			"etc/apt/apt.conf":         "A \"main\";\nL:: \"m\";\n",
			"etc/apt/apt.conf.d/99z":   "A \"part\";\nL:: \"p\";\n",
			"etc/apt/other/apt.conf":   "A \"other\";\n",
			"etc/apt/apt.conf.d/x.bak": "A \"no\";\n",
		}, aptSpec("a"), "etc/apt/apt.conf:1=main"},
		{"the list in apt's order", map[string]string{
			"etc/apt/apt.conf":       "A \"main\";\nL:: \"m\";\n",
			"etc/apt/apt.conf.d/99z": "A \"part\";\nL:: \"p\";\n",
		}, aptSpec("l::"), "etc/apt/apt.conf.d/99z:2=p | etc/apt/apt.conf:2=m"},
		{"no apt.conf", map[string]string{"etc/apt/apt.conf.d/99z": "A \"part\";\n", "etc/apt/preferences": "A \"no\";\n"}, aptSpec("a"), "etc/apt/apt.conf.d/99z:1=part"},
		{"a template of it", map[string]string{"etc/apt/apt.conf.j2": "A \"main\";\n", "etc/apt/apt.conf.d/99z": "A \"part\";\n"}, aptSpec("a"), "etc/apt/apt.conf.j2:1=main"},
		{"listed too", map[string]string{"etc/apt/apt.conf": "L:: \"m\";\n", "etc/apt/apt.conf.d/99z": "L:: \"p\";\n"}, aptMainSpec("l::"), "etc/apt/apt.conf.d/99z:1=p | etc/apt/apt.conf:1=m"},
		{"no apt.conf beside a directory of another name", map[string]string{"etc/apt/apt.conf": "A \"main\";\n", "etc/apt/other.d/99z": "A \"part\";\n"},
			Spec{Where: core.Where{Files: []string{"etc/apt/other.d/*"}}, Dialect: "apt", Key: "a"}, "etc/apt/other.d/99z:1=part"},
	})
}

// Build refuses an apt key no option has, and the block and match of the
// OpenSSH dialects. Build refuses an empty key before the dialect sees it,
// and checkAptKey refuses one too, as a name with one empty tag. Planted
// breaks: checkAptKey taking an empty tag; aptKey reading "" as a list.
func TestAptBuildRefuses(t *testing.T) {
	for _, c := range []struct {
		spec Spec
		want string
	}{
		{one("apt.conf", "::A"), `etc: apt: key "::a" has an empty name before or between ::; a list's key ends in one ::`},
		{one("apt.conf", "::"), `has an empty name`},
		{one("apt.conf", "#clear"), `etc: apt: key "#clear" starts with #`},
		{Spec{Where: where("apt.conf"), Key: "a", Block: str("x")}, "etc: the apt dialect has no blocks"},
		{Spec{Where: where("apt.conf"), Key: "a", Match: map[string]string{"user": "u"}}, "etc: the apt dialect has no Match blocks"},
	} {
		_, err := Build(c.spec)
		extracttest.WantError(t, err, c.want)
	}
	if err := checkAptKey(""); err == nil {
		t.Error("checkAptKey takes the empty key")
	}
	if got := Place(one("./apt.conf.d/50x", " Unattended-Upgrade::Automatic-Reboot ")); got.Dialect != "apt" || got.Key != "unattended-upgrade::automatic-reboot" {
		t.Errorf("an apt spec places as %+v", got)
	}
}

// aptTags cuts a name as apt-pkg's Lookup does: a : right after a :: never
// starts the next, so A:::: is A and a tag named ::, the option apt.conf(5)
// warns of. Planted break: i not moved past the ::.
func TestAptTags(t *testing.T) {
	for name, want := range map[string]string{"a::b": "a|b", "a::": "a|", "::a": "|a", "a::::": "a|::", "a:::b": "a|:b", "a::::b": "a|::b", "a": "a"} {
		if got := strings.Join(aptTags(name), "|"); got != want {
			t.Errorf("aptTags(%q) = %q, want %q", name, got, want)
		}
	}
}

// A #clear in a template whose blocks cannot be asked within the work
// budget stops the read, and erases nothing it might have kept. The read
// charges the meter as it goes, so the budget may run out at the #clear's
// own question. Planted break: aptClear passing over inBlock's error.
func TestAptClearPastTheBudget(t *testing.T) {
	const file = "apt.conf.d/50x.j2"
	data := []byte("K \"a\";\n{% if x %}\n#clear K;\n{% endif %}\n")
	m := core.NewMeter(len(data))
	blocks, err := core.TemplateBlocks(file, data, m)
	if err != nil {
		t.Fatal(err)
	}
	m.Budget = m.Spent
	l := &loader{apt: newAptHeld("k")}
	err = l.aptClear(&reading{file: file, blocks: blocks}, &entry{key: []byte(aptClear), value: []byte("k"), line: 3}, nil)
	if !errors.Is(err, core.ErrWork) {
		t.Fatalf("a #clear past the budget: %v, want the work error", err)
	}
}
