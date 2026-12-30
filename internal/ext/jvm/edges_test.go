package jvm

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// The edges of the readers' small helpers, each at the value where a
// comparison turns: what the helpers return there is what the readers
// above them read.

// fileError puts the file before a reader's error, and before its line
// when the error names one. Planted break: the match taken as no match.
func TestFileErrorPutsTheLineAfterTheFile(t *testing.T) {
	for in, want := range map[string]string{"line 3: bad": "f:3: bad", "yaml: line 4: bad": "f:4: bad", "bad": "f: bad"} {
		if got := fileError("f", errors.New(in)).Error(); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

// One read's substitutions are bounded at maxSteps and its text at
// maxText, each allowed up to the bound itself. Planted break: > for >=.
func TestBudgetAllowsUpToItsBounds(t *testing.T) {
	var b budget
	for i := range maxSteps {
		if err := b.spend(0); err != nil {
			t.Fatalf("step %d: %v", i+1, err)
		}
	}
	if b.spend(0) == nil {
		t.Errorf("step %d spent", maxSteps+1)
	}
	if err := (&budget{}).spend(maxText); err != nil {
		t.Errorf("%d bytes: %v", maxText, err)
	}
	if (&budget{}).spend(maxText+1) == nil {
		t.Errorf("%d bytes spent", maxText+1)
	}
}

// A chain of placeholders resolves to maxNesting deep and is not literal
// past it, for Spring and for Logback. Planted break: > for >= in resolve
// and in substitute.
func TestNestingBoundsEachChain(t *testing.T) {
	chain := func(n int) (string, string) {
		var props, lb strings.Builder
		lb.WriteString("<configuration>")
		fmt.Fprintf(&lb, `<property name="V%d" value="warn"/>`, n)
		for i := n - 1; i >= 0; i-- {
			fmt.Fprintf(&props, "p%d=${p%d}\n", i, i+1)
			fmt.Fprintf(&lb, `<property name="V%d" value="${V%d}"/>`, i, i+1)
		}
		fmt.Fprintf(&props, "p%d=x\n", n)
		lb.WriteString(`<root level="${V0}"/></configuration>`)
		return props.String(), lb.String()
	}
	// Spring fills in a value without a placeholder at any depth, and
	// Logback checks the depth before it looks, so its chain ends one
	// sooner.
	for n, want := range map[int][2]string{
		maxNesting - 2: {"=x", "=WARN"},
		maxNesting - 1: {"=x", "=${V0} (not literal)"},
		maxNesting:     {"=x", "=${V0} (not literal)"},
		maxNesting + 1: {"=${p1} (not literal)", "=${V0} (not literal)"},
	} {
		props, lb := chain(n)
		if got := read(t, spring("p0"), map[string]string{"application.properties": props}); !strings.HasSuffix(got, want[0]) {
			t.Errorf("spring, %d deep: got %s, want it to end %s", n, got, want[0])
		}
		if got := logRead(t, "logback", "ROOT", selLevel, map[string]string{"logback.xml": lb}); !strings.HasSuffix(got, want[1]) {
			t.Errorf("logback, %d deep: got %s, want it to end %s", n, got, want[1])
		}
	}
}

// yaml11 at the edges of SnakeYAML's integers: a lone 0 is decimal, and
// a sexagesimal sum is claimed up to an int's largest value. Planted
// breaks: >= for > at either bound of sexagesimal, len(s) >= 1 for the
// octal prefix.
func TestYAML11AtTheEdges(t *testing.T) {
	for text, want := range map[string][2]bool{
		"0": {true, true}, "-0": {false, true}, "35791394:07": {false, true}, "35791394:08": {false, false}, "<<": {false, false},
	} {
		if w, k := yaml11(text); w != want[0] || k != want[1] {
			t.Errorf("%q: written %v, known %v; want %v", text, w, k, want)
		}
	}
	for in, want := range map[string]string{"1:20": "-80", "35791394:07": "-2147483647"} {
		if got, ok := sexagesimal(in, true); got != want || !ok {
			t.Errorf("-%s: got %s %v, want %s", in, got, ok, want)
		}
	}
}

// allDigits and loose at the edges of each range of characters. Planted
// breaks: each bound of each range moved by one.
func TestNameCharactersAtTheEdges(t *testing.T) {
	for s, want := range map[string]bool{"0189": true, "9": true, "0": true, "": false, "/": false, ":": false, "1a": false} {
		if got := allDigits(s); got != want {
			t.Errorf("allDigits(%q) = %v", s, got)
		}
	}
	if got := loose("azAZ09`{@[/:-_.y"); got != "azaz09y" {
		t.Errorf("loose: %q", got)
	}
}

// Spring's profile expressions: one operator to a level, a negation of
// one element, and a parenthesis that ends its level. Planted breaks: the
// operator check, ctxNegate for (, closeLevel not ending a parenthesis.
func TestProfileExpressionsAtTheEdges(t *testing.T) {
	for _, c := range []struct {
		x        string
		profiles []string
		want     bool
		err      bool
	}{
		{"a & b & c", []string{"a", "b", "c"}, true, false},
		{"a | b | c", []string{"c"}, true, false},
		{"a & b | c", []string{"c"}, false, true},
		{"!a & b", []string{"a"}, false, false},
		{"!a & b", []string{"b"}, true, false},
		{"!(a | b) & c", []string{"a"}, false, false},
		{"!(a | b) & c", []string{"c"}, true, false},
		{"(a | b) & c", []string{"b", "c"}, true, false},
		{"(a | b) & c", []string{"b"}, false, false},
	} {
		got, err := profileExpr(c.x, c.profiles)
		if got != c.want || (err != nil) != c.err {
			t.Errorf("%q under %v: got %v, %v", c.x, c.profiles, got, err)
		}
	}
}

// Logback's and Log4j's readers at their edges: a name the file fills in
// from what errata does not see, two texts that fill in to one file, a
// $${ escape at a value's start, an unclosed variable, and the properties
// format's property, logger and name keys. Planted breaks: each condition
// the case names turned over.
func TestLoggingReadersAtTheEdges(t *testing.T) {
	lb := func(body string) map[string]string {
		return map[string]string{"logback.xml": "<configuration>" + body + "</configuration>"}
	}
	l4 := func(body string) map[string]string {
		return map[string]string{"log4j2.xml": "<Configuration>" + body + "</Configuration>"}
	}
	expect(t, map[string]expectCase{
		"a name from elsewhere": {tool: "logback", key: "a", sel: selLevel, files: lb(`<logger name="${X}" level="info"/><logger name="a" level="warn"/>`),
			want: `error: logback.xml:1: a name, "${X}", that the file fills in from what errata does not see, and which may be a`},
		"two texts, one file": {tool: "logback", key: "A", sel: selFile, files: lb(`<property name="D" value="/var"/><appender name="A" class="ch.qos.logback.core.FileAppender"><file>/var/x.log</file></appender><appender name="B" class="ch.qos.logback.core.FileAppender"><file>${D}/x.log</file></appender>`),
			want: `error: logback.xml:1: the appenders A and B both write to "/var/x.log"`},
		"an escape first": {tool: "log4j2", key: "F", sel: selFile, files: l4(`<Appenders><File name="F" fileName="$${x}/d.log"/></Appenders>`),
			want: "log4j2.xml:1=${x}/d.log"},
		"an unclosed variable": {tool: "log4j2", key: "F", sel: selFile, files: l4(`<Appenders><File name="F" fileName="${dir/d.log"/></Appenders>`),
			want: "log4j2.xml:1=${dir/d.log (not literal)"},
		"the first text": {tool: "log4j2", key: "F", sel: selFile, files: l4(`<Properties><Property name="d">/x</Property></Properties><Appenders><File name="F" fileName="${d}/a.log"/></Appenders>`),
			want: "log4j2.xml:1=/x/a.log"},
		"a properties file's property": {tool: "log4j2", key: "F", sel: selFile, files: map[string]string{"log4j2.properties": "property.dir = /x\nappender.f.type = File\nappender.f.name = F\nappender.f.fileName = ${dir}/a.log\n"},
			want: "log4j2.properties:4=/x/a.log"},
		"a properties file's logger": {tool: "log4j2", key: "a", sel: selLevel, files: map[string]string{"log4j2.properties": "logger.l0.name = a\nlogger.l0.level = debug\nrootLogger.level = warn\n"},
			want: "log4j2.properties:2=DEBUG"},
		"a properties file's root": {tool: "log4j2", key: "ROOT", sel: selLevel, files: map[string]string{"log4j2.properties": "logger.l0.name = a\nrootLogger.level = warn\n"},
			want: "log4j2.properties:2=WARN"},
		"a JSON level": {tool: "log4j2", key: "a", sel: selLevel, files: map[string]string{"log4j2.json": `{"Configuration": {"Loggers": {"Logger": [{"name": "a", "level": "debug"}]}}}`},
			want: "log4j2.json:1=DEBUG"},
		"a JSON null": {tool: "log4j2", key: "a", sel: selLevel, files: map[string]string{"log4j2.json": `{"Configuration": {"Loggers": {"Logger": [{"name": "a", "level": null}]}}}`},
			want: "error: log4j2.json:1: level is null"},
		"a YAML level": {tool: "log4j2", key: "a", sel: selLevel, files: map[string]string{"log4j2.yaml": "Configuration:\n  Loggers:\n    Logger:\n      - name: a\n        level: debug\n"},
			want: "log4j2.yaml:5=DEBUG"},
		"a YAML tag": {tool: "log4j2", key: "a", sel: selLevel, files: map[string]string{"log4j2.yaml": "Configuration:\n  Loggers:\n    Logger:\n      - name: a\n        level: !!str debug\n"},
			want: "error: log4j2.yaml:5: level is"},
	})
}

// Spring's readers at their edges: a separator beside a comment on either
// side, at the file's ends, after a continued line, after a line of
// backslashes alone, with CRLF ends; a list item written twice; empty
// YAML collections; a key's line; maps under the activation's keys; a
// profile group as a list; an import's note. Planted breaks: each
// condition the case names turned over.
func TestSpringReadersAtTheEdges(t *testing.T) {
	p := func(text string) map[string]string { return map[string]string{"application.properties": text} }
	y := func(text string) map[string]string { return map[string]string{"application.yml": text} }
	expect(t, map[string]expectCase{
		"a comment before a separator": {tool: "spring", key: "k", files: p("k=1\n# c\n#---\nk=2\n"), want: "error: application.properties:3: a document separator next to a comment"},
		"a comment after a separator":  {tool: "spring", key: "k", files: p("k=1\n#---\n# c\nk=2\n"), want: "error: application.properties:2: a document separator next to a comment"},
		"a separator first":            {tool: "spring", key: "k", files: p("#---\nk=2\n"), want: "application.properties:2=2"},
		"a separator last":             {tool: "spring", key: "k", files: p("k=1\n#---"), want: "application.properties:1=1"},
		"a tab after a separator":      {tool: "spring", key: "k", files: p("k=1\n#---\t\n"), want: "error: application.properties:2: a document separator with a tab"},
		"a continued line":             {tool: "spring", key: "k", files: p("spring.config.activate.on-profile=p\nx=1\\\n#---\nk=2\n"), want: "no value"},
		"a line of a backslash":        {tool: "spring", key: "k", files: p("spring.config.activate.on-profile=p\nx=1\\\n\\\n#---\nk=2\n"), want: "no value"},
		"two backslashes":              {tool: "spring", key: "k", files: p("spring.config.activate.on-profile=p\nx=1\\\\\n#---\nk=2\n"), want: "application.properties:4=2"},
		"CRLF":                         {tool: "spring", key: "k", files: p("spring.config.activate.on-profile=p\r\nk=1\r\n#---\r\nk=2\r\n"), want: "application.properties:4=2"},
		"an item twice":                {tool: "spring", key: "l", files: p("l[0]=a\nl[0]=b\n"), want: "application.properties:2=b"},
		"a gap":                        {tool: "spring", key: "l", files: p("l[0]=a\nl[2]=b\n"), want: "error: application.properties:2: the list l has no item 1"},
		"an empty list":                {tool: "spring", key: "l", files: y("l: []\n"), want: "application.yml:1="},
		"an empty map":                 {tool: "spring", key: "m", files: y("m: {}\n"), want: "application.yml:1="},
		"a list":                       {tool: "spring", key: "l", files: y("l: [a]\n"), want: "application.yml:1=a"},
		"a typed key's line":           {tool: "spring", key: "k", files: y("k:\n  yes:\n    x: 1\n"), want: `error: application.yml:2: the key "yes"`},
		"a cloud platform as a map":    {tool: "spring", key: "k", files: p("spring.config.activate.on-cloud-platform.x=kubernetes\nk=1\n"), want: "error: application.properties:1: spring.config.activate.on-cloud-platform is a map"},
		"a cloud platform two ways": {tool: "spring", key: "k", files: p("k=0\n#---\nspring.config.activate.on-cloud-platform=kubernetes\nspring.config.activate.onCloudPlatform=heroku\nk=1\n"),
			want: "error: application.properties:4: sets spring.config.activate.on-cloud-platform as"},
		"a group as a list": {tool: "spring", key: "k", profiles: []string{"a"}, files: map[string]string{"application.properties": "spring.profiles.group.a[0]=b\n", "application-b.properties": "k=b\n"},
			want: "application-b.properties:1=b"},
		"an import's note": {tool: "spring", key: "nope", files: p("spring.config.import=optional:file:./x.properties\nk=1\n"),
			want: `error: no file errata reads sets nope, and application.properties:1 imports "optional:file:./x.properties"`},
	})
}

// A key is held to maxKey bytes and to no control character; a space is
// a logger's name's to hold. Planted breaks: > for >= on either bound.
func TestKeyBounds(t *testing.T) {
	ok := func(key string) bool {
		b := jvmPlugin.Build(t, logSpec("logback", key, selLevel))
		return b.Error == nil
	}
	if !ok(strings.Repeat("a", maxKey)) || ok(strings.Repeat("a", maxKey+1)) {
		t.Errorf("a key of %d bytes is refused, or one of %d built", maxKey, maxKey+1)
	}
	if !ok("my logger") || ok("my\x1flogger") || ok("my\x7flogger") {
		t.Errorf("a space refused, or a control character built")
	}
}
