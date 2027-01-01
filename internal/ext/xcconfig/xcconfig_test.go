package xcconfig

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// ext is the plugin under test, each reply read as errata reads it.
var ext = accepttest.Plugin{Respond: Respond, Protocol: wire.Protocol3}

// shown are the values of an extract reply, each as file:line=text, with ~
// for a value not literal, or the reply's error or no_value as error: and
// no value:.
func shown(r wire.ExtractReply) string {
	switch {
	case r.Error != nil:
		return "error: " + *r.Error
	case r.NoValue != nil:
		return "no value: " + *r.NoValue
	}
	out := []string{}
	for _, v := range r.Values {
		s := v.File + ":" + strconv.Itoa(v.Line) + "="
		if v.NotLiteral {
			s += "~"
		}
		out = append(out, s+*v.Text)
	}
	return strings.Join(out, "|")
}

// files are the files of a request, path then content, the first the
// entry's xcconfig.
func files(pairs ...string) []wire.File {
	var out []wire.File
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, accepttest.File(pairs[i], pairs[i+1]))
	}
	return out
}

// read is what an entry of spec reads in fs.
func read(t accepttest.T, spec map[string]any, fs []wire.File) string {
	t.Helper()
	raw, _ := json.Marshal(spec)
	return shown(ext.Extract(t, string(raw), fs...))
}

// setting is the spec that reads name.
func setting(name string) map[string]any { return map[string]any{"setting": name} }

// expect fails t unless an entry of spec reads want in fs, or, for a want
// that starts with error: or no value:, a reply that starts with want.
func expect(t *testing.T, spec map[string]any, fs []wire.File, want string) {
	t.Helper()
	got := read(t, spec, fs)
	if strings.HasPrefix(want, "error: ") || strings.HasPrefix(want, "no value: ") {
		if !strings.HasPrefix(got, want) {
			t.Errorf("%v over %v:\ngot  %s\nwant %s...", spec, fs, got, want)
		}
		return
	}
	if got != want {
		t.Errorf("%v over %v:\ngot  %s\nwant %s", spec, fs, got, want)
	}
}

// The newest assignment of the setting is its value, at its line, with
// Xcode's syntax: // starts a comment anywhere, even in a URL, one
// trailing ; and the blanks around it are dropped, quotes are kept, a
// backslash at a line's end continues the value on the next line joined
// by a space. Planted break: the first assignment taken.
func TestReadsTheNewestAssignment(t *testing.T) {
	for _, c := range []struct{ data, want string }{
		{"MARKETING_VERSION = 1.0\nMARKETING_VERSION = 2.4.0\n", "a.xcconfig:2=2.4.0"},
		{"MARKETING_VERSION = 2.4.0 ;\n", "a.xcconfig:1=2.4.0"},
		{"MARKETING_VERSION = 2.4.0;;\n", "a.xcconfig:1=2.4.0;"},
		{"MARKETING_VERSION = https://example.com/x\n", "a.xcconfig:1=https:"},
		{"// c\n\n  MARKETING_VERSION\t=\t2.4.0 // shown\n", "a.xcconfig:3=2.4.0"},
		{"MARKETING_VERSION=2\n", "a.xcconfig:1=2"},
		{"MARKETING_VERSION = 1\nMARKETING_VERSION =\n", "a.xcconfig:2="},
		{"MARKETING_VERSION = 1\nMARKETING_VERSION = // none\n", "a.xcconfig:2="},
		{"MARKETING_VERSION = -f \"A B\" 'c'\n", "a.xcconfig:1=-f \"A B\" 'c'"},
		{"MARKETING_VERSION = one \\\n  two \\ // c\nthree\nX = 1\n", "a.xcconfig:1=one two three"},
		{"MARKETING_VERSION = one \\;\n two\n", "a.xcconfig:1=one two"},
		{"MARKETING_VERSION = \\\n two\n", "a.xcconfig:1=two"},
		{"MARKETING_VERSION = one \\\n\nX = 1\n", "a.xcconfig:1=one"},
		{"A = 1\r\nMARKETING_VERSION = 2\r\n", "a.xcconfig:2=2"},
		{"A = 1\rMARKETING_VERSION = 2\r", "a.xcconfig:2=2"},
		{"MARKETING_VERSION = a\vb\v\f\n", "a.xcconfig:1=a\vb"},
	} {
		expect(t, setting("MARKETING_VERSION"), files("a.xcconfig", c.data), c.want)
	}
}

// A setting no assignment sets, or sets under a condition that does not
// hold, has no value: Xcode takes it from elsewhere. Names are case
// sensitive. Planted break: a case-folded lookup.
func TestNoAssignmentIsNoValue(t *testing.T) {
	expect(t, setting("version"), files("a.xcconfig", "VERSION = 1\n"), "no value: no assignment in a.xcconfig")
	expect(t, map[string]any{"setting": "A", "config": "Release"}, files("a.xcconfig", "A[config=Debug] = 1\n"), "no value: ")
}

// Each line Xcode's parser reports an error at is an error here, naming
// the file and the line. Planted break: any directive taken as an include.
func TestRefusesWhatXcodeReportsAnErrorAt(t *testing.T) {
	for _, c := range []struct{ data, want string }{
		{"A = 1\n-B = 2\n", "a.xcconfig:2: unexpected character '-'"},
		{"1A = 1\n", "a.xcconfig:1: unexpected character '1'"},
		{"A.B = 1\n", "a.xcconfig:1: expected a = after A"},
		{"A 1\n", "a.xcconfig:1: expected a = after A"},
		{"A // c\n", "a.xcconfig:1: expected a = after A"},
		{"A[sdk=x = 1\n", "a.xcconfig:1: unterminated condition"},
		{"A[sdk\n", "a.xcconfig:1: unterminated condition"},
		{"A[sdk] = 1\n", "a.xcconfig:1: expected a = in the condition"},
		{"#\n", "a.xcconfig:1: unexpected end of line after #"},
		{"# // c\n", "a.xcconfig:1: unexpected end of line after #"},
		{"#import \"b\"\n", `a.xcconfig:1: unsupported preprocessor directive "import"`},
		{"#include\"b\"\n", `a.xcconfig:1: unsupported preprocessor directive "include\"b\""`},
		{"#include b\n", "a.xcconfig:1: expected the quoted name"},
		{"#include \"b\n", "a.xcconfig:1: unterminated file name"},
		{"#include \"b\" x\n", "a.xcconfig:1: unexpected character at end of line: 'x'"},
		{"\ufeffA = 1\n", "a.xcconfig:1: unexpected character '\\ufeff'"},
		{"A = 1\nB = \u2028\n", "a.xcconfig:2: it holds a line or paragraph separator"},
		{"A = \xff\n", "a.xcconfig: it is not UTF-8"},
		{"A = x\u00a0\\\n  y\n", "a.xcconfig:1: a value continued with a backslash"},
	} {
		expect(t, setting("A"), files("a.xcconfig", c.data), "error: "+c.want)
	}
}

// An include reads its file in place, from the includer's directory, then
// each includer's further out, then srcroot, the name as written before
// the name with .xcconfig added when it has no extension. A file the
// entry's includes names and the request lacks is not there: #include?
// passes it over and #include fails, as Xcode does. Planted breaks: the
// includer's directories searched outermost first, .xcconfig tried
// before the name as written, .xcconfig added to a name with an
// extension, a missing #include? refused.
func TestIncludesAreReadWhereXcodeFindsThem(t *testing.T) {
	inc := func(pattern ...string) map[string]any { return map[string]any{"setting": "A", "includes": pattern} }
	expect(t, inc("*.xcconfig"), files("Debug.xcconfig", "A = 1\n#include \"Base.xcconfig\"\n", "Base.xcconfig", "A = base\n"), "Base.xcconfig:1=base")
	expect(t, inc("*.xcconfig"), files("Debug.xcconfig", "#include \"Base.xcconfig\"\nA = $(inherited) debug\n", "Base.xcconfig", "A = base\n"), "Debug.xcconfig:2=base debug")
	expect(t, inc("Shared/*.xcconfig", "App/*.xcconfig"), files("App/Debug.xcconfig", "#include \"../Shared/Base.xcconfig\"\n",
		"Shared/Base.xcconfig", "#include \"Local.xcconfig\"\n", "App/Local.xcconfig", "A = app\n"), "App/Local.xcconfig:1=app")
	expect(t, inc("Shared/*.xcconfig", "App/*.xcconfig"), files("App/Debug.xcconfig", "#include \"../Shared/Base.xcconfig\"\n",
		"Shared/Base.xcconfig", "#include \"Local.xcconfig\"\n", "Shared/Local.xcconfig", "A = shared\n", "App/Local.xcconfig", "A = app\n"), "Shared/Local.xcconfig:1=shared")
	expect(t, inc("Base", "Base.xcconfig"), files("Debug.xcconfig", "#include \"Base\"\n", "Base.xcconfig", "A = ext\n"), "Base.xcconfig:1=ext")
	expect(t, inc("Base", "Base.xcconfig"), files("Debug.xcconfig", "#include \"Base\"\n", "Base", "A = exact\n", "Base.xcconfig", "A = ext\n"), "Base:1=exact")
	expect(t, inc("*", "Sub/*"), files("Debug.xcconfig", "#include \"Sub/../Base.xcconfig\"\n", "Base.xcconfig", "A = base\n", "Sub/x.xcconfig", "B = 1\n"), "Base.xcconfig:1=base")
	expect(t, inc("*", "Sub/*"), files("Sub/Debug.xcconfig", "#include \"../Sub/../Base.xcconfig\"\n", "Base.xcconfig", "A = base\n"), "Base.xcconfig:1=base")
	srcroot := map[string]any{"setting": "A", "includes": []string{"*", "Config/*"}, "srcroot": "."}
	expect(t, srcroot, files("Debug.xcconfig", "#include \"Base.conf\"\n", "Base.conf.xcconfig", "A = no\n"), `error: Debug.xcconfig:1: the file "Base.conf" it includes is not there`)
	expect(t, srcroot, files("Config/Debug.xcconfig", "A = kept\n#include? \"Local.xcconfig\"\n"), "Config/Debug.xcconfig:1=kept")
	expect(t, srcroot, files("Config/Debug.xcconfig", "A = kept\n#include? \"Local.xcconfig\"\n", "Local.xcconfig", "A = root\n"), "Local.xcconfig:1=root")
	expect(t, srcroot, files("Config/Debug.xcconfig", "#include \"Missing.xcconfig\"\n"), `error: Config/Debug.xcconfig:1: the file "Missing.xcconfig" it includes is not there`)
}

// An include whose file errata cannot show there or not there makes the
// rule unknown: a file includes does not name, a name that differs in
// case alone from a file sent, one beyond ASCII, one outside the
// repository, one whose extension Xcode reads two ways, an include found
// nowhere but the unknown source root, a cycle, and a name a sent file
// lies below, in any case: Xcode takes the directory and fails to read
// it, even for #include?, and never tries .xcconfig. Planted breaks: a
// file includes does not name read as not there, the case check removed,
// the ASCII check removed, the cycle check removed, the directory check
// removed. A name before a .. that is no directory the request shows, as
// spelt, is refused too: Xcode resolves the path as written, so
// nope/../Inc.xcconfig fails where nope is not there or is a file, and
// sent.Name would clean it to Inc.xcconfig. Planted breaks: the .. check
// removed, a directory matched in any case.
func TestRefusesAnIncludeErrataCannotResolve(t *testing.T) {
	inc := func(data string, rest ...string) []wire.File {
		return files(append([]string{"Debug.xcconfig", data}, rest...)...)
	}
	for _, c := range []struct {
		includes []string
		srcroot  string
		fs       []wire.File
		want     string
	}{
		{nil, ".", inc("#include? \"Local.xcconfig\"\n"), "includes does not name"},
		{[]string{"*.xcconfig"}, ".", inc("#include? \"Local.xcconfig\"\n", "local.xcconfig", "A = 1\n"), "local.xcconfig differs from it in case alone"},
		{[]string{"*.xcconfig"}, ".", inc("#include? \"Lécal.xcconfig\"\n"), "a name beyond ASCII"},
		{[]string{"*.xcconfig"}, ".", inc("#include? \"Local.xcconfig\"\n", "é.xcconfig", "A = 1\n"), "a name beyond ASCII"},
		{[]string{"*.xcconfig"}, "", inc("#include? \"Local.xcconfig\"\n"), "looks for it last in the project's source root"},
		{nil, "", inc("#include \"/etc/x.xcconfig\"\n"), "outside the repository"},
		{nil, "", inc("#include \"<DEVELOPER_DIR>/x.xcconfig\"\n"), "outside the repository"},
		{nil, "", inc("#include \"../../x.xcconfig\"\n"), "outside the repository"},
		{nil, "", inc("#include \"\"\n"), "names no file"},
		{nil, "", inc("#include \"a\\\\b\"\n"), "holds a \\"},
		{nil, "", inc("#include \".hidden\"\n"), "starts or ends with a dot"},
		{nil, "", inc("#include \"Base.\"\n"), "starts or ends with a dot"},
		{[]string{"*.xcconfig"}, "", inc("#include \"Base.xcconfig\"\n", "Base.xcconfig", "#include \"Debug.xcconfig\"\n"), "Debug.xcconfig includes itself"},
		{[]string{"*.xcconfig"}, "", inc("#include \"Base.xcconfig\"\n", "Base.xcconfig", "A = \n#include \"Base.xcconfig\"\n"), "Base.xcconfig includes itself"},
		{[]string{"*.xcconfig"}, "", inc("#include \"Base.xcconfig\"\n", "Base.xcconfig", "A"), "Base.xcconfig:1: expected a = after A"},
		{[]string{"*", "Shared/*"}, ".", inc("#include \"Shared\"\n", "Shared.xcconfig", "A = 1\n", "Shared/Other.xcconfig", "B = 1\n"), "below Shared, a directory Xcode takes"},
		{[]string{"*", "Shared/*"}, ".", inc("#include? \"Shared\"\n", "Shared.xcconfig", "A = 1\n", "Shared/Other.xcconfig", "B = 1\n"), "below Shared, a directory Xcode takes"},
		{[]string{"*", "Shared.d/*"}, ".", inc("#include? \"Shared.d\"\n", "Shared.d/Other.xcconfig", "B = 1\n"), "below Shared.d, a directory Xcode takes"},
		{[]string{"*", "Shared/*"}, ".", inc("#include? \"shared\"\n", "Shared/Deep/Other.xcconfig", "B = 1\n"), "below Shared, a directory Xcode takes"},
		{[]string{"*"}, ".", inc("#include? \"nope/../Inc.xcconfig\"\n", "Inc.xcconfig", "A = 1\n"), "goes through nope before a .."},
		{[]string{"*"}, ".", inc("#include? \"Inc.xcconfig/../Inc.xcconfig\"\n", "Inc.xcconfig", "A = 1\n"), "goes through Inc.xcconfig before a .."},
		{[]string{"*", "Sub/*"}, ".", inc("#include? \"sub/../Inc.xcconfig\"\n", "Inc.xcconfig", "A = 1\n", "Sub/x.xcconfig", "B = 1\n"), "goes through sub before a .."},
		{[]string{"*", "Sub/*"}, ".", inc("#include? \"Sub/nope/../../Inc.xcconfig\"\n", "Inc.xcconfig", "A = 1\n", "Sub/x.xcconfig", "B = 1\n"), "goes through Sub/nope before a .."},
	} {
		spec := map[string]any{"setting": "A", "includes": c.includes}
		if c.includes == nil {
			spec = setting("A")
		}
		if c.srcroot != "" {
			spec["srcroot"] = c.srcroot
		}
		if got := read(t, spec, c.fs); !strings.HasPrefix(got, "error: ") || !strings.Contains(got, c.want) {
			t.Errorf("%v over %v:\ngot  %s\nwant an error saying %s", spec, c.fs, got, c.want)
		}
	}
}

// A file reached through two includes is read twice, in place each time,
// and nests and repeats within bounds. Planted break: a file read once.
func TestAFileIncludedTwiceIsReadTwice(t *testing.T) {
	spec := map[string]any{"setting": "A", "includes": []string{"*.xcconfig"}}
	expect(t, spec, files("Debug.xcconfig", "#include \"Base.xcconfig\"\nA = $(inherited) mid\n#include \"Base.xcconfig\"\n", "Base.xcconfig", "A = $(inherited) base\n"),
		"Base.xcconfig:1=~$(inherited) base")
	expect(t, spec, files("Debug.xcconfig", "A = start\n#include \"Base.xcconfig\"\nA = $(inherited) mid\n#include \"Base.xcconfig\"\n", "Base.xcconfig", "A = $(inherited) base\n"),
		"Base.xcconfig:1=start base mid base")
	var fs []string
	for i := range 12 {
		next := "L" + strconv.Itoa(i+1) + ".xcconfig"
		fs = append(fs, "L"+strconv.Itoa(i)+".xcconfig", "#include \""+next+"\"\n#include \""+next+"\"\n")
	}
	fs = append(fs, "L12.xcconfig", "A = 1\n")
	if got := read(t, spec, files(fs...)); !strings.Contains(got, "the includes read files 1000 times in all") {
		t.Errorf("4096 reads: %s", got)
	}
}

// $(inherited) is the assignment below the one being evaluated, through
// includes; a reference is the setting's newest assignment that holds,
// wherever in the files it is; a reference to a setting being evaluated
// further out is its next assignment. $(value) is not literal even where
// a file assigns value: Swift Build reads it as the setting being
// evaluated, as $(inherited). Planted breaks: $(inherited) read from the
// top, a reference resolved from the assignments above the referring one
// alone, $(value) read as the setting value.
func TestReferencesAreEvaluatedAsXcodeDoes(t *testing.T) {
	for _, c := range []struct{ data, want string }{
		{"A = one\nA = $(inherited) two\nA = ${inherited} three\n", "a.xcconfig:3=one two three"},
		{"A = one\nA = $(A) two\n", "a.xcconfig:2=one two"},
		{"MAJOR = 2\nMINOR = 7\nA = $(MAJOR).$(MINOR).0\n", "a.xcconfig:3=2.7.0"},
		{"A = $(MAJOR).0\nMAJOR = 5\n", "a.xcconfig:1=5.0"},
		{"X = x\nB = $(X)b\nA = $(B)c\n", "a.xcconfig:3=xbc"},
		{"A = x\nA = $(B) y\nB = $(A)\n", "a.xcconfig:2=x y"},
		{"A = $$HOME\n", "a.xcconfig:1=~$$HOME"},
		{"B = b\nA = $B\n", "a.xcconfig:2=~$B"},
		{"B = b\nA = $(B:lower)\n", "a.xcconfig:2=~$(B:lower)"},
		{"K = X\nN_X = n\nA = $(N_$(K))\n", "a.xcconfig:3=~$(N_$(K))"},
		{"A = x$\n", "a.xcconfig:1=~x$"},
		{"A = $(inherited) -DONE\n", "a.xcconfig:1=~$(inherited) -DONE"},
		{"A = $(PRODUCT_NAME).app\n", "a.xcconfig:1=~$(PRODUCT_NAME).app"},
		{"A = 1\nA = $(value) 2\n", "a.xcconfig:2=~$(value) 2"},
		{"value = x\nA = base\nA = $(value) y\n", "a.xcconfig:3=~$(value) y"},
		{"B = b\nA = \\$(B)\n", "a.xcconfig:2=~\\$(B)"},
		{"B = b\nA = \"$(B) c\"\n", "a.xcconfig:2=\"b c\""},
	} {
		expect(t, setting("A"), files("a.xcconfig", c.data), c.want)
	}
}

// A value not literal says why, in the reply's condition. Planted break:
// the reason dropped.
func TestANotLiteralValueSaysWhy(t *testing.T) {
	raw, _ := json.Marshal(setting("A"))
	r := ext.Extract(t, string(raw), files("a.xcconfig", "A = $(PRODUCT_NAME).app\n")...)
	if len(r.Values) != 1 || r.Values[0].Condition == nil || !strings.Contains(*r.Values[0].Condition, "PRODUCT_NAME, which the files set no value of here") {
		t.Fatalf("got %s", accepttest.JSON(r))
	}
}

// A condition is matched against the entry's sdk, config and arch, * in
// its pattern matching any run; one the entry does not give, an unknown
// parameter, a pattern errata does not match as Xcode does, and an SDK no
// assignment names itself are unknown. A condition that fails rules the
// assignment out whatever the others. Planted breaks: a missing parameter
// read as a match, the sdk binding check removed, the glob anchored at
// one end only.
func TestConditionsAreMatchedAgainstTheEntry(t *testing.T) {
	const three = "A = default\nA[sdk=iphoneos*] = device\nA[sdk=iphonesimulator*] = simulator\n"
	for _, c := range []struct {
		params map[string]string
		data   string
		want   string
	}{
		{map[string]string{"sdk": "iphoneos18.2"}, three, "a.xcconfig:2=device"},
		{map[string]string{"sdk": "iphonesimulator18.2"}, three, "a.xcconfig:3=simulator"},
		{map[string]string{"sdk": "iphoneos18.2"}, "A[sdk=iphoneos*] = device\nA = default\n", "a.xcconfig:2=default"},
		{map[string]string{"config": "Debug"}, "A = release\nA[config=Debug] = debug\n", "a.xcconfig:2=debug"},
		{map[string]string{"config": "Release"}, "A = release\nA[config=Debug] = debug\n", "a.xcconfig:1=release"},
		{map[string]string{"sdk": "iphoneos18.2", "arch": "arm64"}, "A = d\nA [sdk=iphoneos*] [arch=arm64] = arm\nA[sdk=iphoneos*][arch=x86_64] = intel\n", "a.xcconfig:2=arm"},
		{map[string]string{"sdk": "iphoneos18.2", "arch": "x86_64"}, "A = d\nA[sdk=iphoneos*][arch=arm64] = arm\n", "a.xcconfig:1=d"},
		{map[string]string{}, "A = d\nA[sdk=*] = any\n", "a.xcconfig:2=any"},
		{map[string]string{}, "A = d\nA[variant=*] = any\n", "a.xcconfig:2=any"},
		{map[string]string{"sdk": "iphoneos18.2"}, "A = base\nA[sdk=macosx*] = mac\nA[sdk=iphoneos*] = $(inherited) device\n", "a.xcconfig:3=base device"},
		{map[string]string{"config": "Release"}, "S = -dev\nS[config=Release] =\nA = app$(S)\n", "a.xcconfig:3=app"},
		{map[string]string{"config": "Debug"}, "S = -dev\nS[config=Release] =\nA = app$(S)\n", "a.xcconfig:3=app-dev"},
		{map[string]string{"config": "Debug"}, "A = d\nA[config=De*g] = g\n", "a.xcconfig:2=g"},
		{map[string]string{"config": "Debug"}, "A = d\nA[config=*ebu] = g\n", "a.xcconfig:1=d"},
		{map[string]string{"config": "Debug"}, "A = d\nA[config=ebug] = g\n", "a.xcconfig:1=d"},
		{map[string]string{"config": "Debug"}, "A = d\nA[config=Release][sdk=x] = g\n", "a.xcconfig:1=d"},
		{map[string]string{}, "A = d\nA[sdk=iphoneos*] = device\n", "a.xcconfig:2=~device"},
		{map[string]string{"sdk": "macosx15.2"}, "A = d\nA[sdk=iphoneos*] = device\n", "a.xcconfig:2=~device"},
		{map[string]string{"sdk": "iphoneos18.2"}, "A = d\nA[sdk=] = e\n", "a.xcconfig:2=~e"},
		{map[string]string{"config": "Debug"}, "A = d\nA[config=Deb?g] = g\n", "a.xcconfig:2=~g"},
		{map[string]string{"config": "Debug"}, "A = d\nA[variant=normal] = g\n", "a.xcconfig:2=~g"},
		{map[string]string{"config": "Debug"}, "A = d\nA[config=Debug][config=D*] = g\n", "a.xcconfig:2=~g"},
		{map[string]string{"sdk": "iphoneos18.2"}, "B = d\nB[sdk=macosx*] = m\nA = $(B)\n", "a.xcconfig:3=~$(B)"},
	} {
		spec := setting("A")
		for k, v := range c.params {
			spec[k] = v
		}
		expect(t, spec, files("a.xcconfig", c.data), c.want)
	}
}

// glob is fnmatch over plain ASCII with * alone. Planted break: the
// backtrack to the last * removed.
func TestGlob(t *testing.T) {
	for _, c := range []struct {
		pattern, value string
		want           bool
	}{
		{"*", "", true}, {"", "", true}, {"", "a", false}, {"a*", "a", true}, {"*a", "ba", true},
		{"a*b*c", "axbyc", true}, {"a*b*c", "axbycd", false}, {"*ab", "aab", true}, {"a**", "a", true},
		{"iphoneos*", "iphonesimulator18.2", false},
	} {
		if got := glob(c.pattern, c.value); got != c.want {
			t.Errorf("glob(%q, %q) = %v, want %v", c.pattern, c.value, got, c.want)
		}
	}
}

// A value whose references double at each step stops at errata's bound,
// as an error. Planted break: the step bound removed (the test runs past
// its budget).
func TestExpansionIsBounded(t *testing.T) {
	var b strings.Builder
	b.WriteString("V0 = x\n")
	for i := 1; i <= 40; i++ {
		b.WriteString("V" + strconv.Itoa(i) + " = $(V" + strconv.Itoa(i-1) + ")$(V" + strconv.Itoa(i-1) + ")\n")
	}
	expect(t, setting("V40"), files("a.xcconfig", b.String()), "error: expanding the setting's references passes errata's bound")
}

// A load stops at its bounds, as an error: the bytes it reads, includes
// counted again each time, past four times max_bytes; includes nested
// past maxDepth; and an expansion longer than max_bytes, in far fewer
// steps than maxSteps. Planted breaks: each bound removed.
func TestLoadAndExpansionAreBounded(t *testing.T) {
	small := ext.Within(1000)
	var doubling []string
	for i := range 7 {
		next := "L" + strconv.Itoa(i+1) + ".xcconfig"
		doubling = append(doubling, "L"+strconv.Itoa(i)+".xcconfig", "#include \""+next+"\"\n#include \""+next+"\"\n")
	}
	doubling = append(doubling, "L7.xcconfig", "A = "+strings.Repeat("x", 40)+"\n")
	raw, _ := json.Marshal(map[string]any{"setting": "A", "includes": []string{"*.xcconfig"}})
	if got := shown(small.Extract(t, string(raw), files(doubling...)...)); !strings.Contains(got, "more than four times the max_bytes") {
		t.Errorf("reads past 4 x max_bytes: %s", got)
	}
	var chain []string
	for i := range maxDepth + 1 {
		chain = append(chain, "N"+strconv.Itoa(i)+".xcconfig", "#include \"N"+strconv.Itoa(i+1)+".xcconfig\"\n")
	}
	chain = append(chain, "N"+strconv.Itoa(maxDepth+1)+".xcconfig", "A = 1\n")
	if got := read(t, map[string]any{"setting": "A", "includes": []string{"*.xcconfig"}}, files(chain...)); !strings.Contains(got, "nest deeper than 64") {
		t.Errorf("includes nested %d deep: %s", maxDepth+1, got)
	}
	long := "V = " + strings.Repeat("x", 40) + "\nA = $(V)$(V)$(V)\n"
	raw, _ = json.Marshal(setting("A"))
	if got := shown(ext.Within(100).Extract(t, string(raw), files("a.xcconfig", long)...)); got != "error: expanding the setting's references passes errata's bound" {
		t.Errorf("an expansion past max_bytes: %s", got)
	}
}

// The spec takes a setting name, sdk, config, arch, srcroot and includes,
// and refuses what Xcode could not match: an sdk that is no canonical
// name, such as the alias iphoneos, matches in Xcode through fallback
// names errata cannot see. Planted breaks: the check of the setting's
// name removed, the canonical sdk check removed.
func TestRefusesASpecItCannotRead(t *testing.T) {
	for spec, want := range map[string]string{
		`{}`:                                       "setting is required",
		`{"setting": "A.B"}`:                       "is no build setting name",
		`{"setting": "1A"}`:                        "is no build setting name",
		`{"setting": ""}`:                          "is no build setting name",
		`{"setting": "A", "sdk": ""}`:              "sdk is 0 bytes",
		`{"setting": "A", "sdk": "iphoneos"}`:      "no SDK's canonical name",
		`{"setting": "A", "sdk": "macosx15.x"}`:    "no SDK's canonical name",
		`{"setting": "A", "config": "Dé"}`:         "outside printable ASCII",
		`{"setting": "A", "arch": "a\tb"}`:         "outside printable ASCII",
		`{"setting": "A", "srcroot": "../x"}`:      "srcroot",
		`{"setting": "A", "srcroot": "a/"}`:        "srcroot",
		`{"setting": "A", "includes": ["*/x"]}`:    "a * before its last name",
		`{"setting": "A", "includes": ["a?"]}`:     "holds",
		`{"setting": "A", "includes": ["../a"]}`:   "not names joined by /",
		`{"setting": "A", "includes": ["a", "a"]}`: "twice",
	} {
		if got := ext.Refusal(t, spec); !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want %q", spec, got, want)
		}
	}
	long := `{"setting": "` + strings.Repeat("A", maxName+1) + `"}`
	if got := ext.Refusal(t, long); !strings.Contains(got, "at most 256 bytes") {
		t.Errorf("a long name: %q", got)
	}
	many := make([]string, maxIncludes+1)
	for i := range many {
		many[i] = "f" + strconv.Itoa(i)
	}
	raw, _ := json.Marshal(map[string]any{"setting": "A", "includes": many})
	if got := ext.Refusal(t, string(raw)); !strings.Contains(got, "more than 64") {
		t.Errorf("many includes: %q", got)
	}
}

// The build reply writes every field given back and searches the
// includes from the top in any case; an entry without includes searches
// nothing. Planted breaks: fold dropped, a field not written back.
func TestBuildWritesTheSpecAndItsSearch(t *testing.T) {
	b := ext.Build(t, `{"setting": "A", "sdk": "iphoneos18.2", "config": "Debug", "arch": "arm64", "srcroot": ".", "includes": ["Config/*.xcconfig"]}`)
	if b.Error != nil {
		t.Fatal(*b.Error)
	}
	if got := string(b.Spec); got != `{"setting":"A","sdk":"iphoneos18.2","config":"Debug","arch":"arm64","srcroot":".","includes":["Config/*.xcconfig"]}` {
		t.Errorf("spec %s", got)
	}
	if got := accepttest.JSON(b.Description.Searches); got != `[{"dir":".","names":[],"patterns":["Config/*.xcconfig"],"fold":true}]` {
		t.Errorf("searches %s", got)
	}
	if b = ext.Build(t, `{"setting": "A"}`); len(b.Description.Searches) != 0 {
		t.Errorf("searches without includes: %s", accepttest.JSON(b.Description.Searches))
	}
}
