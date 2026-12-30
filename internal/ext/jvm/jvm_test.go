package jvm

import (
	"fmt"
	"maps"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// jvmPlugin is the plugin under test, answering in its process through the
// acceptance errata holds every reply to.
var jvmPlugin = accepttest.Plugin{Respond: Respond, Protocol: wire.Protocol3}

// shown is a reply as one line a test compares: each value as
// file:line=text, with " (not literal)" after one that is not; "no value:
// " and why; or "error: " and the error.
func shown(r wire.ExtractReply) string {
	switch {
	case r.Error != nil:
		return "error: " + *r.Error
	case r.NoValue != nil:
		return "no value: " + *r.NoValue
	}
	out := make([]string, len(r.Values))
	for i, v := range r.Values {
		out[i] = v.File + ":" + strconv.Itoa(v.Line) + "=" + *v.Text
		if v.NotLiteral {
			out[i] += " (not literal)"
		}
	}
	return strings.Join(out, " | ")
}

// read is what the entry spec reads from files, shown.
func read(t accepttest.T, spec string, files map[string]string) string {
	t.Helper()
	return shown(jvmPlugin.Extract(t, spec, filesOf(oracleInput{Files: files})...))
}

func spring(key string, profiles ...string) string {
	spec := map[string]any{"tool": "spring", "key": key, "dir": "."}
	if profiles != nil {
		spec["profiles"] = profiles
	}
	return accepttest.JSON(spec)
}

type readCase struct {
	files    map[string]string
	key      string
	profiles []string
	want     string
}

func checkReads(t *testing.T, cases map[string]readCase) {
	t.Helper()
	for name, c := range cases {
		if got := read(t, spring(c.key, c.profiles...), c.files); got != c.want {
			t.Errorf("%s: got %s\nwant %s", name, got, c.want)
		}
	}
}

// Each tool's description searches its class path directory for every
// name the tool tries there, and spring's for each profile's files by
// pattern; the spec is written out with its defaults. Planted break: the
// config/ names left out of spring's search.
func TestBuildSearchesTheClassPathDirectory(t *testing.T) {
	for spec, want := range map[string]string{
		`{"tool": "spring", "key": "server.port"}`:                                 `{"dir":"src/main/resources","names":["application.properties","application.xml","application.yml","application.yaml","config/application.properties","config/application.xml","config/application.yml","config/application.yaml"],"patterns":["application-*.properties","application-*.xml","application-*.yml","application-*.yaml","config/application-*.properties","config/application-*.xml","config/application-*.yml","config/application-*.yaml"]}`,
		`{"tool": "logback", "key": "ROOT", "select": "level", "dir": "app/res/"}`: `{"dir":"app/res","names":["logback-test.xml","logback.xml"]}`,
	} {
		b := jvmPlugin.Build(t, spec)
		if b.Error != nil {
			t.Fatalf("%s: %s", spec, *b.Error)
		}
		if got := accepttest.JSON(b.Description.Searches[0]); got != want {
			t.Errorf("%s searches\n%s, want\n%s", spec, got, want)
		}
	}
}

// A spec the kind cannot read is refused. Planted break: checkSpringKey
// taking any key.
func TestBuildRefusesWhatTheKindCannotRead(t *testing.T) {
	for _, spec := range []string{
		`{"tool": "gradle", "key": "a"}`,
		`{"tool": "spring", "key": "Server.Port"}`,
		`{"tool": "spring", "key": "a.0"}`,
		`{"tool": "spring", "key": "a[01]"}`,
		`{"tool": "spring", "key": "a", "select": "level"}`,
		`{"tool": "spring", "key": "a", "profiles": ["a b"]}`,
		`{"tool": "logback", "key": "ROOT"}`,
		`{"tool": "logback", "key": "ROOT", "select": "lvl"}`,
		`{"tool": "log4j2", "key": "ROOT", "select": "level", "profiles": []}`,
		`{"tool": "spring", "key": "a", "dir": "../x"}`,
		`{"tool": "spring", "key": ""}`,
	} {
		if got := jvmPlugin.Refusal(t, spec); got == "" {
			t.Errorf("%s: built", spec)
		}
	}
}

// Spring Boot's order, as its probes showed it. Planted break: springExts
// in another order.
func TestSpringReadsFilesInSpringsOrder(t *testing.T) {
	checkReads(t, map[string]readCase{
		"properties over yml":   {map[string]string{"application.properties": "k=p\n", "application.yml": "k: y\n"}, "k", nil, "application.properties:1=p"},
		"yml over yaml":         {map[string]string{"application.yml": "k: yml\n", "application.yaml": "k: yaml\n"}, "k", nil, "application.yml:1=yml"},
		"config over the top":   {map[string]string{"application.properties": "k=root\n", "config/application.yml": "\nk: config\n"}, "k", nil, "config/application.yml:2=config"},
		"a profile over config": {map[string]string{"application-a.properties": "k=a\n", "config/application.properties": "k=c\n"}, "k", []string{"a"}, "application-a.properties:1=a"},
		"the later profile":     {map[string]string{"application-a.properties": "k=a\n", "application-b.properties": "k=b\n"}, "k", []string{"a", "b"}, "application-b.properties:1=b"},
		"the default profile":   {map[string]string{"application-default.properties": "k=def\n"}, "k", nil, "application-default.properties:1=def"},
	})
}

// A later document overrides an earlier one, and a document a profile
// expression does not activate is passed over. Planted break: matches
// always true.
func TestSpringDocumentsAndActivation(t *testing.T) {
	yml := "k: base\n---\nspring.config.activate.on-profile: prod\nk: prod\nj: prod\n---\nk: late\n"
	checkReads(t, map[string]readCase{
		"a later document":         {map[string]string{"application.yml": yml}, "k", []string{"prod"}, "application.yml:7=late"},
		"an activated document":    {map[string]string{"application.yml": yml}, "j", []string{"prod"}, "application.yml:5=prod"},
		"a properties separator":   {map[string]string{"application.properties": "k=base\n#---\nspring.config.activate.on-profile=a & b\nk=ab\n"}, "k", []string{"b", "a"}, "application.properties:4=ab"},
		"an expression that fails": {map[string]string{"application.properties": "k=base\n!---\nspring.config.activate.on-profile=!a\nk=x\n"}, "k", []string{"a"}, "application.properties:1=base"},
		"the files' active profile": {map[string]string{"application.properties": "spring.profiles.active=a\n", "application-a.properties": "k=a\n"},
			"k", nil, "application-a.properties:1=a"},
		"includes before the active": {map[string]string{"application.properties": "spring.profiles.include=b\n", "application-a.properties": "k=a\n", "application-b.properties": "k=b\n"},
			"k", []string{"a"}, "application-a.properties:1=a"},
		"a group after its profile": {map[string]string{"application.properties": "spring.profiles.group.a=b,c\n", "application-a.properties": "k=a\n", "application-c.properties": "k=c\n"},
			"k", []string{"a"}, "application-c.properties:1=c"},
	})
}

// A placeholder takes the value of the property it names from the files;
// one the files do not set is not literal, default or not, since an
// environment variable or a system property decides it. Planted break: a
// default taken as the value.
func TestSpringPlaceholders(t *testing.T) {
	files := map[string]string{
		"application.properties":   "k1=${o:def}\nk2=${missing:def}\nk3=${o}${p}\nk4=#{o}\n",
		"application-a.properties": "o=1\np=2\n",
	}
	checkReads(t, map[string]readCase{
		"found":        {files, "k1", []string{"a"}, "application.properties:1=1"},
		"a default":    {files, "k2", []string{"a"}, "application.properties:2=${missing:def} (not literal)"},
		"two":          {files, "k3", []string{"a"}, "application.properties:3=12"},
		"not Spring's": {files, "k4", []string{"a"}, "application.properties:4=#{o}"},
	})
}

// SnakeYAML types a plain scalar by YAML 1.1, so one whose Java text is
// not what the file writes is not literal. Planted break: yaml11 taking
// every text as written.
func TestSpringYAMLTypes(t *testing.T) {
	files := map[string]string{"application.yml": "a: on\nb: 010\nc: 8080\nd: '010'\ne: 1.5\n"}
	checkReads(t, map[string]readCase{
		"a bool":   {files, "a", nil, "application.yml:1=on (not literal)"},
		"an octal": {files, "b", nil, "application.yml:2=010 (not literal)"},
		"an int":   {files, "c", nil, "application.yml:3=8080"},
		"quoted":   {files, "d", nil, "application.yml:4=010"},
		"a double": {files, "e", nil, "application.yml:5=1.5"},
	})
}

// javaDouble writes a double as Java's Double.toString, as the probes
// showed. Planted break: the scientific form for 10^7 and up left out.
func TestJavaDouble(t *testing.T) {
	for f, want := range map[float64]string{1.5: "1.5", 1000: "1000.0", 12345678: "1.2345678E7", 0.0001: "1.0E-4", 0.001: "0.001", 1e7: "1.0E7", 9999999: "9999999.0"} {
		if got := javaDouble(f); got != want {
			t.Errorf("%v: got %s, want %s", f, got, want)
		}
	}
}

// What errata does not see makes a value not literal: an import, which
// can set any property, as one value or as a list, where Spring reads x
// as the imported 3 (the first verify's cases w0 to w3, w6 and w7); a
// name no file sets is refused, where Spring read the import's "imp"
// (the second fix's corpus cases 77, 138 and 277). An empty import, []
// or an empty item, imports nothing: Spring read x 1 and z unset (the
// second verify's Spring cases 22 and 23); an empty item after a real one
// still leaves the real one. Planted breaks: imported left out of values
// and of unsetElsewhere, lastWhere matching the name alone, not its items,
// and importOf taking an empty location.
func TestSpringImportIsNotLiteral(t *testing.T) {
	o := map[string]string{"o.yml": "x: 3\n", "o.properties": "x=3\n"}
	with := func(files map[string]string) map[string]string {
		maps.Copy(files, o)
		return files
	}
	checkReads(t, map[string]readCase{
		"an import": {map[string]string{"application.properties": "spring.config.import=optional:file:./x.properties\nk=main\n"}, "k", nil, "application.properties:2=main (not literal)"},
		"an item in properties": {with(map[string]string{"application.properties": "spring.config.import[0]=optional:classpath:o.properties\nx=1\n"}), "x", nil,
			"application.properties:2=1 (not literal)"},
		"a YAML block list": {with(map[string]string{"application.yml": "spring:\n  config:\n    import:\n      - optional:classpath:o.yml\nx: 1\n"}), "x", nil,
			"application.yml:5=1 (not literal)"},
		"a YAML flow list": {with(map[string]string{"application.yml": "spring:\n  config:\n    import: [optional:classpath:o.yml]\nx: 1\n"}), "x", nil,
			"application.yml:4=1 (not literal)"},
		"a dotted key with a list": {with(map[string]string{"application.yml": "spring.config.import:\n  - optional:classpath:o.yml\nx: 1\n"}), "x", nil,
			"application.yml:3=1 (not literal)"},
		"an item under a profile": {with(map[string]string{"application.properties": "spring.config.import[0]=optional:classpath:o.properties\nx=1\n", "application-p.properties": "y=2\n"}), "x", []string{"p"},
			"application.properties:2=1 (not literal)"},
		"a name only the import sets": {with(map[string]string{"application.properties": "spring.config.import[0]=optional:classpath:o.yml\nl=r\n"}), "k", nil,
			`error: no file errata reads sets k, and application.properties:1 imports "optional:classpath:o.yml", which can set any property and which errata does not read`},
		"a list in a profile's file": {with(map[string]string{"application-p.yml": "spring:\n  config:\n    import:\n      - optional:classpath:o.yml\n", "application.yml": "x: 1\n"}), "x", []string{"p"},
			"application.yml:1=1 (not literal)"},
		"an empty YAML list": {with(map[string]string{"application.yml": "spring:\n  config:\n    import: []\nx: 1\n"}), "x", nil,
			"application.yml:4=1"},
		"an empty item": {with(map[string]string{"application.properties": "spring.config.import[0]=\nx=1\n"}), "x", nil,
			"application.properties:2=1"},
		"a name no file sets beside an empty item": {with(map[string]string{"application.properties": "spring.config.import[0]=\nx=1\n"}), "z", nil,
			"no value: Spring Boot reads application.properties under the profiles default, and none of them sets z"},
		"an empty item after an import": {with(map[string]string{"application.properties": "spring.config.import[0]=optional:classpath:o.properties\nspring.config.import[1]=\nx=1\n"}), "x", nil,
			"application.properties:3=1 (not literal)"},
	})
}

func logRead(t *testing.T, tool, key, sel string, files map[string]string) string {
	t.Helper()
	return read(t, logSpec(tool, key, sel), files)
}

// Logback's levels, appenders and files, its variables filled in from the
// file's own properties wherever they are defined; logback-test.xml comes
// first. Planted break: logbackNames in the other order.
func TestLogback(t *testing.T) {
	files := map[string]string{"logback.xml": `<configuration>
<logger name="a" level="${LVL:-DEBUG}"/>
<property name="LVL" value="warn"/>
<property name="DIR" value="/var/log"/>
<appender name="F" class="ch.qos.logback.core.FileAppender">
  <file> ${DIR}/app.log </file>
</appender>
<root><level value="info"/><appender-ref ref="F"/><appender-ref ref="NOPE"/></root>
<logger name="b" level="${NOPE}"/>
</configuration>
`}
	for c, want := range map[[2]string]string{
		{"a", selLevel}:        "logback.xml:2=WARN",
		{"ROOT", selLevel}:     "logback.xml:8=INFO",
		{"ROOT", selAppenders}: "logback.xml:8=F",
		{"F", selFile}:         "logback.xml:6=/var/log/app.log",
		{"b", selLevel}:        "logback.xml:9=${NOPE} (not literal)",
	} {
		if got := logRead(t, "logback", c[0], c[1], files); got != want {
			t.Errorf("%v: got %s, want %s", c, got, want)
		}
	}
	files["logback-test.xml"] = "<configuration><root level='error'/></configuration>"
	if got := logRead(t, "logback", "ROOT", selLevel, files); got != "logback-test.xml:1=ERROR" {
		t.Fatalf("logback-test.xml: %s", got)
	}
}

// Log4j's configuration in each format, the first by Log4j's order.
// Planted break: log4j2Names with XML first.
func TestLog4j2(t *testing.T) {
	files := map[string]string{"log4j2.xml": `<Configuration>
<Properties><Property name="dir">/var/log</Property></Properties>
<Appenders>
<File name="F" fileName="${dir}/app.log"/>
<File name="S" fileName="${sys:x:-/tmp}/s.log"/>
</Appenders>
<Loggers><Logger name="a" level="debug"/><Root level="Info"><AppenderRef ref="F"/></Root></Loggers>
</Configuration>
`}
	for c, want := range map[[2]string]string{
		{"F", selFile}:         "log4j2.xml:4=/var/log/app.log",
		{"S", selFile}:         "log4j2.xml:5=${sys:x:-/tmp}/s.log (not literal)",
		{"a", selLevel}:        "log4j2.xml:7=DEBUG",
		{"ROOT", selAppenders}: "log4j2.xml:7=F",
	} {
		if got := logRead(t, "log4j2", c[0], c[1], files); got != want {
			t.Errorf("%v: got %s, want %s", c, got, want)
		}
	}
	files["log4j2.properties"] = "rootLogger = WARN, STDOUT\nappender.c.type = Console\nappender.c.name = STDOUT\n"
	if got := logRead(t, "log4j2", "ROOT", selLevel, files); got != "log4j2.properties:1=WARN" {
		t.Fatalf("properties over XML: %s", got)
	}
}

// A document that sets only keys under the name is passed over, as
// getProperty passes over a source without the name; a name only a map
// sets is refused. Planted break: find refusing the first map it meets.
func TestSpringMapUnderTheName(t *testing.T) {
	checkReads(t, map[string]readCase{
		"a lower value": {map[string]string{"application.properties": "k=1\n", "application-a.yml": "k:\n  x: 2\n"}, "k", []string{"a"}, "application.properties:1=1"},
		"only a map":    {map[string]string{"application.yml": "k:\n  x: 2\n"}, "k", nil, "error: application.yml:2: k is a map, which has no value to compare; name a key inside it"},
	})
}

// Two appenders on one file are refused for Logback, attached or not, and
// for Log4j when their types differ; Log4j refuses two roots, replaces a
// logger's earlier definition, and gives a root the file does not define
// its default console. Planted break: clash left out of readLog.
func TestLoggingRulesOfEachTool(t *testing.T) {
	lb := func(body string) map[string]string {
		return map[string]string{"logback.xml": "<configuration>\n" + body + "\n</configuration>\n"}
	}
	l4 := func(appenders, loggers string) map[string]string {
		return map[string]string{"log4j2.xml": "<Configuration>\n<Appenders>" + appenders + "</Appenders>\n<Loggers>" + loggers + "</Loggers>\n</Configuration>\n"}
	}
	fa := `<appender name="%s" class="ch.qos.logback.core.FileAppender"><file>/x.log</file></appender>`
	for name, c := range map[string]struct {
		tool, key, sel string
		files          map[string]string
		want           string
	}{
		"logback one file": {"logback", "A", selFile, lb(strings.ReplaceAll(fa, "%s", "A") + strings.ReplaceAll(fa, "%s", "B")),
			`error: logback.xml:2: the appenders A and B both write to "/x.log", which Logback refuses`},
		"logback a level two ways": {"logback", "a", selLevel, lb(`<logger name="a"><level value="info"/></logger><logger name="a" level="warn"/>`),
			"error: logback.xml:2: the logger a takes its level from two elements, which Logback does not always apply in the file's order, and the plugin does not say which it takes"},
		"log4j one file of one type": {"log4j2", "A", selFile, l4(`<File name="A" fileName="/x"/><File name="B" fileName="/x"/>`, `<Root/>`), "log4j2.xml:2=/x"},
		"log4j one file of two types": {"log4j2", "A", selFile, l4(`<File name="A" fileName="/x"/><RollingFile name="B" fileName="/x"/>`, `<Root/>`),
			`error: log4j2.xml:2: the appenders A and B both write to "/x", which Log4j refuses`},
		"log4j two roots":      {"log4j2", "a", selLevel, l4(``, `<Root/><Root/>`), "error: log4j2.xml: 2 root loggers, which Log4j refuses"},
		"log4j a later logger": {"log4j2", "a", selLevel, l4(``, `<Root/><Logger name="a" level="info"/><Logger name="a"/>`), "no value: log4j2.xml sets no level for the logger a, which then takes the level of the logger above it"},
		"log4j no root": {"log4j2", "ROOT", selAppenders, l4(``, ``),
			"error: log4j2.xml: no Root logger, and Log4j gives the root its default console appender, which the file does not define"},
	} {
		if got := logRead(t, c.tool, c.key, c.sel, c.files); got != c.want {
			t.Errorf("%s: got %s\nwant %s", name, got, c.want)
		}
	}
}

// Variables that name each other twice over grow as two to the depth; the
// plugin refuses them past its bounds, in time. Planted break: spend never
// refusing.
func TestVariablesThatDoubleAreBounded(t *testing.T) {
	var props, logback strings.Builder
	// Logback fills a property in from those before it, so its chain is
	// written from the end.
	logback.WriteString(`<property name="V30" value="x"/>`)
	for i := range 30 {
		fmt.Fprintf(&props, "v%d=${v%d}${v%d}\n", i, i+1, i+1)
		fmt.Fprintf(&logback, `<property name="V%d" value="${V%d}${V%d}"/>`, 29-i, 30-i, 30-i)
	}
	props.WriteString("v30=x\n")
	logback.WriteString(`<root level="${V0}"/>`)
	extracttest.WithinTime(t, time.Second, func() {
		if got := read(t, spring("v0"), map[string]string{"application.properties": props.String()}); !strings.Contains(got, "expand past") {
			t.Fatalf("spring: %s", got)
		}
		if got := logRead(t, "logback", "ROOT", selLevel, map[string]string{"logback.xml": "<configuration>" + logback.String() + "</configuration>"}); !strings.Contains(got, "expand past") {
			t.Fatalf("logback: %s", got)
		}
	}, nil)
}

// A property matches its canonical name as Spring's binder compares
// names, case, - and _ aside, as the probes showed for propName,
// prop_name and Server.Port. Planted break: element keeping _.
func TestSpringRelaxedNames(t *testing.T) {
	files := map[string]string{"application.properties": "my.propName=1\nx.prop_name=2\nServer.Port=3\n"}
	checkReads(t, map[string]readCase{
		"camel case": {files, "my.prop-name", nil, "application.properties:1=1"},
		"snake case": {files, "x.prop-name", nil, "application.properties:2=2"},
		"upper case": {files, "server.port", nil, "application.properties:3=3"},
	})
}

// yaml11 holds a plain scalar to SnakeYAML's types and Java's text of
// them, as the probes showed: written as Java writes it or not, and not
// known where the plugin does not claim Java's text. Planted break: no
// bound on the sexagesimal sum.
func TestYAML11(t *testing.T) {
	for text, want := range map[string][2]bool{
		"8080": {true, true}, "010": {false, true}, "0x1F": {false, true}, "0b101": {false, true}, "1_000": {false, true},
		"1:20": {false, true}, "-1:20": {false, true}, "99999999:0:0": {false, false}, "35791394:59": {false, false}, "1.5": {true, true}, "1.50": {false, true},
		".inf": {false, true}, "-.inf": {false, true}, ".nan": {false, true}, "1:20.5": {false, false}, "1e400": {false, false},
		"on": {false, true}, "true": {true, true}, "": {true, true}, "~": {false, true}, "abc": {true, true}, "0o17": {true, true},
		"99999999999999999999": {false, false},
	} {
		if w, k := yaml11(text); w != want[0] || k != want[1] {
			t.Errorf("%q: written %v, known %v; want %v", text, w, k, want)
		}
	}
}

// What the plugin does not read as the tool does is refused, naming the
// file and the line; each row is one branch of a reader's refusals.
// Planted break: log4jLoggerName taking a logger without a name.
func TestReadersRefuse(t *testing.T) {
	l4 := func(appenders, loggers string) map[string]string {
		return map[string]string{"log4j2.xml": "<Configuration>\n<Appenders>" + appenders + "</Appenders>\n<Loggers>" + loggers + "</Loggers>\n</Configuration>\n"}
	}
	for name, c := range map[string]struct {
		tool, key, sel string
		files          map[string]string
		want           string
	}{
		"on-profile naming none": {"spring", "k", "", map[string]string{"application.properties": "k=1\n#---\nspring.config.activate.on-profile=\nk=2\n"},
			"error: application.properties:3: spring.config.activate.on-profile names no profile"},
		"an empty profile name": {"spring", "k", "", map[string]string{"application.properties": "spring.profiles.active=a,,b\n"},
			"error: application.properties:1: spring.profiles.active holds an empty name"},
		"a placeholder profile": {"spring", "k", "", map[string]string{"application.properties": "spring.profiles.include=${p}\n"},
			"error: application.properties:1: spring.profiles.include is"},
		"two spellings": {"spring", "k.my-name", "", map[string]string{"application.properties": "k.myName=1\nk.my_name=2\n"},
			"error: application.properties:2: sets k.my-name as k.myName and as k.my_name"},
		"an irregular key": {"spring", "k.x", "", map[string]string{"application.properties": "k.x!=1\n"},
			`error: application.properties:1: "k.x!", which the plugin does not compare`},
		"a list with a gap": {"spring", "l", "", map[string]string{"application.properties": "l[0]=a\nl[2]=b\n"},
			"error: application.properties:"},
		"a value and a list": {"spring", "l", "", map[string]string{"application.properties": "l=a\nl[0]=b\n"},
			"error: application.properties:1: sets l both as one value and as a list"},
		"a list and a map": {"spring", "l", "", map[string]string{"application.yml": "l:\n  - a\n---\nl.x: 1\nl[0]: b\n"},
			"error: application.yml:4: l is a map"},
		"a YAML key YAML types": {"spring", "k", "", map[string]string{"application.yml": "k:\n  yes: 1\n"}, `error: application.yml:2: the key "yes"`},
		"a group written otherwise": {"spring", "k", "", map[string]string{"application.properties": "spring.profiles.group.A_b=x\n"},
			`error: application.properties:1: "spring.profiles.group.A_b"`},
		"a log4j logger without a name": {"log4j2", "a", selLevel, l4(``, `<Root/><Logger level="info"/>`), "error: log4j2.xml:3: a logger without a name, which Log4j refuses"},
		"a log4j logger named root":     {"log4j2", "a", selLevel, l4(``, `<Root/><Logger name="root"/>`), `error: log4j2.xml:3: a logger named "root"`},
		"a log4j appender without a name": {"log4j2", "A", selFile, l4(`<File fileName="/x"/>`, `<Root/>`),
			"error: log4j2.xml:2: an appender without a name, which Log4j refuses"},
		"a log4j console's file": {"log4j2", "C", selFile, l4(`<Console name="C"/>`, `<Root/>`), "error: log4j2.xml:2: the appender C is a console appender"},
		"a log4j rolling file without a name": {"log4j2", "R", selFile, l4(`<RollingFile name="R" filePattern="/r-%i"/>`, `<Root/>`),
			"error: log4j2.xml:2: the appender R has no fileName"},
		"a log4j property without a value": {"log4j2", "a", selLevel, map[string]string{"log4j2.xml": "<Configuration><Properties><Property name=\"p\"/></Properties></Configuration>"},
			"error: log4j2.xml:1: a Property without a name and a value"},
		"a log4j attribute twice": {"log4j2", "a", selLevel, l4(``, `<Root/><Logger name="a" level="info" LEVEL="warn"/>`),
			"error: log4j2.xml:3: the attribute level twice"},
		"two YAML documents": {"log4j2", "a", selLevel, map[string]string{"log4j2.yaml": "Configuration: {}\n---\nConfiguration: {}\n"}, "error: log4j2.yaml: 2 documents"},
		"a YAML list of scalars": {"log4j2", "a", selLevel, map[string]string{"log4j2.yaml": "Configuration:\n  Loggers:\n    Logger:\n      - a\n"},
			"error: log4j2.yaml:4: Logger holds an item that is not a mapping"},
		"a logback logger name twice": {"logback", "a", selLevel, map[string]string{"logback.xml": `<configuration><logger name="a" name="b"/></configuration>`}, "error: logback.xml:"},
		"a logback property from a file": {"logback", "a", selLevel, map[string]string{"logback.xml": `<configuration><property file="x"/></configuration>`},
			"error: logback.xml:1: a property read from a file"},
		"a logback property without a value": {"logback", "a", selLevel, map[string]string{"logback.xml": `<configuration><property name="x"/></configuration>`},
			"error: logback.xml:1: a property without a name and a value"},
		"a logback level beside its attribute": {"logback", "a", selLevel, map[string]string{"logback.xml": `<configuration><logger name="a" level="info"><level value="warn"/></logger></configuration>`},
			"error: logback.xml:1: a level element beside a level attribute"},
		"a logback appender of another class": {"logback", "C", selFile, map[string]string{"logback.xml": `<configuration><appender name="C" class="ch.qos.logback.core.ConsoleAppender"/></configuration>`},
			`error: logback.xml:1: the appender C is of class "ch.qos.logback.core.ConsoleAppender"`},
		"a logback appender with two files": {"logback", "F", selFile, map[string]string{"logback.xml": `<configuration><appender name="F" class="ch.qos.logback.core.FileAppender"><file>a</file><file>b</file></appender></configuration>`},
			"error: logback.xml:1: the appender F has two file elements"},
	} {
		spec := logSpec(c.tool, c.key, c.sel)
		if c.tool == "spring" {
			spec = spring(c.key)
		}
		if got := read(t, spec, c.files); !strings.HasPrefix(got, c.want) {
			t.Errorf("%s: got %s\nwant it to start %s", name, got, c.want)
		}
	}
}

// expect runs each case, a tool's entry over files, and holds its reply to
// start with want.
type expectCase struct {
	tool, key, sel string
	profiles       []string
	files          map[string]string
	want           string
}

func expect(t *testing.T, cases map[string]expectCase) {
	t.Helper()
	for name, c := range cases {
		spec := logSpec(c.tool, c.key, c.sel)
		if c.tool == "spring" {
			spec = spring(c.key, c.profiles...)
		}
		if got := read(t, spec, c.files); !strings.HasPrefix(got, c.want) {
			t.Errorf("%s: got %s\nwant it to start %s", name, got, c.want)
		}
	}
}

// Logback fills a property's value in where the property stands, from the
// properties before it: one that names a later property finds it undefined
// (M_IS_UNDEFINED, as Logback 1.6.10 read it), so the plugin says not
// literal; a logger or an appender sees every property wherever it stands.
// The cases are the review's hand case 36 and generated case 208. Planted
// break: logback's inOrder false.
func TestLogbackFillsAPropertyWhereItStands(t *testing.T) {
	lb := func(body string) map[string]string {
		return map[string]string{"logback.xml": "<configuration>\n" + body + "\n</configuration>\n"}
	}
	expect(t, map[string]expectCase{
		"a later property": {tool: "logback", key: "a", sel: selLevel, files: lb(`<property name="L" value="${M}"/><property name="M" value="warn"/>` + "\n" + `<logger name="a" level="${L}"/>`),
			want: "logback.xml:3=${L} (not literal)"},
		"an earlier property": {tool: "logback", key: "a", sel: selLevel, files: lb(`<property name="M" value="warn"/><property name="L" value="${M}"/>` + "\n" + `<logger name="a" level="${L}"/>`),
			want: "logback.xml:3=WARN"},
		"a file through a later property": {tool: "logback", key: "F", sel: selFile, files: lb(`<variable name="LOG_DIR" value="${P}"/>` + "\n" + `<property name="P" value="DEBUG"/>` + "\n" +
			`<appender name="F" class="ch.qos.logback.core.FileAppender"><file>${LOG_DIR:-/tmp/x}/c.log</file></appender>`),
			want: "logback.xml:4=${LOG_DIR:-/tmp/x}/c.log (not literal)"},
		"two steps, the second later": {tool: "logback", key: "a", sel: selLevel, files: lb(`<property name="M" value="${N}"/><property name="N" value="warn"/><property name="L" value="${M}"/>` + "\n" + `<logger name="a" level="${L}"/>`),
			want: "logback.xml:3=${L} (not literal)"},
	})
}

// Logback postpones a logger element whose appender reference names an
// appender defined after it, so its level comes after a later element's:
// the review's generated case 326, where Logback's level was WARN and a
// reading in file order TRACE. A level two elements set is refused.
// Planted break: level refusing only past two levels.
func TestLogbackRefusesALevelTwoElementsSet(t *testing.T) {
	expect(t, map[string]expectCase{
		"case 326": {tool: "logback", key: "a", sel: selLevel, files: map[string]string{"logback.xml": `<configuration>
<logger name="a" level=" warn "><appender-ref ref="CON"/></logger>
<logger name="a"><appender-ref ref="F2"/></logger>
<appender name="CON" class="ch.qos.logback.core.ConsoleAppender"/>
<logger name="a" level="TRACE"><appender-ref ref="F2"/></logger>
</configuration>`}, want: "error: logback.xml:5: the logger a takes its level from two elements"},
		"one level and refs elsewhere": {tool: "logback", key: "a", sel: selLevel, files: map[string]string{"logback.xml": `<configuration>
<logger name="a" level="warn"/>
<logger name="a"><appender-ref ref="CON"/></logger>
</configuration>`}, want: "logback.xml:2=WARN"},
	})
}

// Spring Boot 4 refuses a file that sets the legacy spring.profiles in any
// document (InvalidConfigDataPropertyException), a plain one too: the
// review's hand case 181, and as a list (the first verify's w8 and w9).
// Spring asks for the name and its item 0 alone: spring.profiles[1] by
// itself started, and x read 1 (the second verify's Spring case 6).
// Planted breaks: plainOf not checking it, every item refused, and item
// 0 passed over.
func TestSpringRefusesLegacyProfilesEverywhere(t *testing.T) {
	expect(t, map[string]expectCase{
		"a plain document": {tool: "spring", key: "x", files: map[string]string{"application.properties": "spring.profiles=p\nx=1\n"},
			want: "error: application.properties:1: spring.profiles, which Spring Boot refuses"},
		"in YAML": {tool: "spring", key: "x", files: map[string]string{"application.yml": "x: 1\nspring:\n  profiles: p\n"},
			want: "error: application.yml:3: spring.profiles, which Spring Boot refuses"},
		"a YAML list": {tool: "spring", key: "x", files: map[string]string{"application.yml": "spring:\n  profiles:\n    - p\nx: 1\n"},
			want: "error: application.yml:3: spring.profiles, which Spring Boot refuses"},
		"an item in properties": {tool: "spring", key: "x", files: map[string]string{"application.properties": "spring.profiles[0]=p\nx=1\n"},
			want: "error: application.properties:1: spring.profiles, which Spring Boot refuses"},
		"spring.profiles.active is not it": {tool: "spring", key: "x", files: map[string]string{"application.properties": "spring.profiles.active=p\nx=1\n"},
			want: "application.properties:2=1"},
		"item 1 alone": {tool: "spring", key: "x", files: map[string]string{"application.properties": "spring.profiles[1]=p\nx=1\n"},
			want: "application.properties:2=1"},
		"item 1 after item 0": {tool: "spring", key: "x", files: map[string]string{"application.properties": "spring.profiles[0]=p\nspring.profiles[1]=q\nx=1\n"},
			want: "error: application.properties:1: spring.profiles, which Spring Boot refuses"},
	})
}

// A name no document errata decides sets may still have a value: Spring
// reads spring.profiles.active from the command line the entry's profiles
// stand for (the review's hand case 184, where Spring read "a"; generated
// case 120 with no file at all), over any file that sets it (the first
// verify's round 1 case 6, where Spring read the entry's a over the file's
// b), and a document activated on a cloud platform may set any name. Each
// is refused. Planted breaks: either case of unsetElsewhere left out,
// readSpring not asking it when it reads no file, and values not asking
// checkNotGiven.
func TestSpringRefusesANameSetElsewhere(t *testing.T) {
	files := map[string]string{"application.properties": "x=1\n#---\nspring.config.activate.on-cloud-platform=kubernetes\nc=2\n"}
	expect(t, map[string]expectCase{
		"the profiles given": {tool: "spring", key: "spring.profiles.active", profiles: []string{"a"}, files: files,
			want: "error: the entry gives the profiles"},
		"an item of them": {tool: "spring", key: "spring.profiles.active[0]", profiles: []string{"a"}, files: files,
			want: "error: the entry gives the profiles"},
		"no file at all": {tool: "spring", key: "spring.profiles.active", profiles: []string{"c"}, files: map[string]string{},
			want: "error: the entry gives the profiles"},
		"a file sets them": {tool: "spring", key: "spring.profiles.active", profiles: []string{"a"}, files: map[string]string{"application.properties": "spring.profiles.active=b\n"},
			want: "error: the entry gives the profiles"},
		"none given": {tool: "spring", key: "spring.profiles.active", files: files,
			want: "no value: Spring Boot reads application.properties"},
		"included, given": {tool: "spring", key: "spring.profiles.include", profiles: []string{"a"}, files: files,
			want: "no value: Spring Boot reads application.properties"},
		"only a cloud document": {tool: "spring", key: "c", files: files,
			want: "error: only a document activated by spring.config.activate.on-cloud-platform sets c"},
		"a cloud document over another": {tool: "spring", key: "x", files: map[string]string{"application.properties": "x=1\n#---\nspring.config.activate.on-cloud-platform=kubernetes\nx=2\n"},
			want: "application.properties:1=1 (not literal)"},
		"set by no document": {tool: "spring", key: "nope", files: files,
			want: "no value: Spring Boot reads application.properties"},
	})
}

// A plain << that is not a merge key makes SnakeYAML fail on the merge
// tag, and Spring with it: the review's hand case 156. A quoted one is
// text. Planted break: scalar not checking yamlMerge.
func TestYAMLPlainMergeScalarIsRefused(t *testing.T) {
	expect(t, map[string]expectCase{
		"plain":         {tool: "spring", key: "v", files: map[string]string{"application.yml": "v: <<\n"}, want: "error: application.yml:1: v is a plain <<"},
		"in a list":     {tool: "spring", key: "l", files: map[string]string{"application.yml": "l:\n  - a\n  - <<\n"}, want: "error: application.yml:3: l[1] is a plain <<"},
		"quoted":        {tool: "spring", key: "v", files: map[string]string{"application.yml": "v: '<<'\n"}, want: "application.yml:1=<<"},
		"in properties": {tool: "spring", key: "v", files: map[string]string{"application.properties": "v=<<\n"}, want: "application.properties:1=<<"},
		"log4j YAML": {tool: "log4j2", key: "ROOT", sel: selLevel, files: map[string]string{"log4j2.yaml": "Configuration:\n  Loggers:\n    Root:\n      level: <<\n"},
			want: "error: log4j2.yaml:4: level is \"<<\""},
	})
}

// Log4j reads one Properties, Appenders and Loggers: a later Appenders or
// Loggers replaces the earlier whole (the review's hand cases 7 and 25),
// and a second Properties is passed over. A second is refused. Planted
// break: fromComps not counting them.
func TestLog4jRefusesASecondContainer(t *testing.T) {
	x := func(body string) map[string]string {
		return map[string]string{"log4j2.xml": "<Configuration>\n" + body + "\n</Configuration>\n"}
	}
	expect(t, map[string]expectCase{
		"two Loggers": {tool: "log4j2", key: "a", sel: selLevel, files: x(`<Loggers><Logger name="a" level="debug"/></Loggers>` + "\n" + `<Loggers><Logger name="b" level="warn"/></Loggers>`),
			want: "error: log4j2.xml:3: a second loggers"},
		"two Appenders": {tool: "log4j2", key: "ROOT", sel: selAppenders, files: x(`<Appenders><File name="F" fileName="/x/a.log"/></Appenders>` + "\n" + `<Appenders><File name="G" fileName="/x/b.log"/></Appenders>` + "\n" + `<Loggers><Root><AppenderRef ref="F"/><AppenderRef ref="G"/></Root></Loggers>`),
			want: "error: log4j2.xml:3: a second appenders"},
		"two Properties": {tool: "log4j2", key: "F", sel: selFile, files: x(`<Properties><Property name="a">1</Property></Properties><Properties><Property name="d">/x</Property></Properties>` + "\n" + `<Appenders><File name="F" fileName="${d}/a.log"/></Appenders>`),
			want: "error: log4j2.xml:2: a second properties"},
		"one of each": {tool: "log4j2", key: "ROOT", sel: selAppenders, files: x(`<Properties/><Appenders><File name="F" fileName="/x/a.log"/></Appenders><Loggers><Root><AppenderRef ref="F"/></Root></Loggers>`),
			want: "log4j2.xml:2=F"},
	})
}

// Log4j's XML reads a child element with no children whose name is no
// plugin's as an attribute: <level>debug</level> set DEBUG in the review's
// hand case 14. The plugin refuses such an element where it reads the
// attribute, and the Appender element outside strict mode, which Log4j
// refuses (hand case 54); it reads a list item's type in JSON and YAML as
// Log4j does, a properties file's key by its last value, as
// Properties.load keeps it (generated case 253), and refuses a YAML null,
// which Log4j reads as no component (case 262). Planted breaks: attr not
// checking elems; log4jAppender taking the type Appender; log4jKids not
// reading the type; every value of a key read; a YAML null read.
func TestLog4jReadsComponentsAsLog4jBuildsThem(t *testing.T) {
	x := func(body string) map[string]string {
		return map[string]string{"log4j2.xml": "<Configuration>\n" + body + "\n</Configuration>\n"}
	}
	expect(t, map[string]expectCase{
		"a level element": {tool: "log4j2", key: "a", sel: selLevel, files: x(`<Loggers><Logger name="a"><level>debug</level></Logger></Loggers>`),
			want: "error: log4j2.xml:2: a level element, which Log4j reads as the attribute level"},
		"a fileName element": {tool: "log4j2", key: "F", sel: selFile, files: x(`<Appenders><File name="F">` + "\n" + `<fileName>/x/a.log</fileName></File></Appenders>`),
			want: "error: log4j2.xml:3: a filename element"},
		"an element that is a plugin": {tool: "log4j2", key: "a", sel: selAppenders, files: x(`<Appenders><Console name="C"/></Appenders><Loggers><Logger name="a" level="info"><AppenderRef ref="C"/></Logger></Loggers>`),
			want: "log4j2.xml:2=C"},
		"an Appender outside strict mode": {tool: "log4j2", key: "ROOT", sel: selAppenders, files: x(`<Appenders><Appender type="File" name="F" fileName="/x/s.log"/></Appenders>` + "\n" + `<Loggers><Root><AppenderRef ref="F"/></Root></Loggers>`),
			want: "error: log4j2.xml:2: an appender of the type Appender"},
		"an Appender in strict mode": {tool: "log4j2", key: "F", sel: selFile, files: map[string]string{"log4j2.xml": `<Configuration strict="true"><Appenders><Appender type="File" name="F" fileName="/x/s.log"/></Appenders></Configuration>`},
			want: "log4j2.xml:1=/x/s.log"},
		"a JSON Appender object": {tool: "log4j2", key: "ROOT", sel: selAppenders, files: map[string]string{"log4j2.json": `{"Configuration": {"Appenders": {"Appender": {"type": "File", "name": "F", "fileName": "/x"}}, "Loggers": {"Root": {"AppenderRef": {"ref": "F"}}}}}`},
			want: "error: log4j2.json:1: an appender of the type Appender"},
		"a JSON list item's type": {tool: "log4j2", key: "F", sel: selFile, files: map[string]string{"log4j2.json": `{"Configuration": {"Appenders": {"Appender": [{"type": "File", "name": "F", "fileName": "/x"}]}}}`},
			want: "log4j2.json:1=/x"},
		"a YAML list item of another type": {tool: "log4j2", key: "F", sel: selFile, files: map[string]string{"log4j2.yaml": "Configuration:\n  Appenders:\n    File:\n      - type: Console\n        name: F\n        fileName: /x\n"},
			want: "error: log4j2.yaml:4: the appender F is a console appender"},
		"a Property with a value and a text": {tool: "log4j2", key: "F", sel: selFile, files: x(`<Properties><Property name="d" value="/a">/b</Property></Properties><Appenders><File name="F" fileName="${d}"/></Appenders>`),
			want: "error: log4j2.xml:2: a Property with a value attribute and a text"},
		"a Property with an element": {tool: "log4j2", key: "F", sel: selFile, files: x(`<Properties><Property name="d"><x>/b</x></Property></Properties><Appenders><File name="F" fileName="${d}"/></Appenders>`),
			want: "error: log4j2.xml:2: a Property with an element inside it"},
		"a properties key twice": {tool: "log4j2", key: "ROOT", sel: selAppenders, files: map[string]string{"log4j2.properties": "appender.a0.type = Console\nappender.a0.name = C\nrootLogger.level = WARN\nrootLogger.appenderRef.r0.ref = C\nrootLogger.appenderRef.r0.ref = NOPE\n"},
			want: "no value: log4j2.properties attaches no appender it defines to the logger ROOT"},
		"a YAML null": {tool: "log4j2", key: "ROOT", sel: selLevel, files: map[string]string{"log4j2.yaml": "Configuration:\n  Loggers:\n    Root:\n"},
			want: "error: log4j2.yaml:3: Root is null"},
		"a Property's text": {tool: "log4j2", key: "F", sel: selFile, files: x(`<Properties><Property name="d"> /b </Property></Properties><Appenders><File name="F" fileName="${d}"/></Appenders>`),
			want: "log4j2.xml:2=/b"},
	})
}

// Log4j keeps or drops what an arbiter holds by what it finds when it
// loads: a DefaultArbiter in a Select made a logger WARN, a ClassArbiter
// on java.lang.String DEBUG, a Loggers in an arbiter set the root INFO, an
// AppenderRef in one attached F, and an arbiter. key failed a properties
// file (the first verify's cases 25 and 27 and w0 to w7). Each is refused,
// in every format. Planted breaks: readLog4j2 not asking checkNoArbiter,
// and checkNoArbiter not looking below the top or missing either form; the
// properties key is TestLog4jRefusesKeysItDoesNotBuild's.
func TestLog4jRefusesArbiters(t *testing.T) {
	x := func(body string) map[string]string {
		return map[string]string{"log4j2.xml": "<Configuration>\n" + body + "\n</Configuration>\n"}
	}
	expect(t, map[string]expectCase{
		"a Select in Loggers": {tool: "log4j2", key: "a", sel: selLevel, files: x(`<Loggers>` + "\n" + `<Select><DefaultArbiter><Logger name="a" level="warn"/></DefaultArbiter></Select></Loggers>`),
			want: "error: log4j2.xml:3: a select, an arbiter"},
		"a Select alone": {tool: "log4j2", key: "a", sel: selLevel, files: x(`<Loggers><Select><Logger name="a" level="warn"/></Select></Loggers>`),
			want: "error: log4j2.xml:2: a select, an arbiter"},
		"a Loggers in an arbiter": {tool: "log4j2", key: "ROOT", sel: selLevel, files: x(`<Select><DefaultArbiter><Loggers><Root level="info"/></Loggers></DefaultArbiter></Select>`),
			want: "error: log4j2.xml:2: a select, an arbiter"},
		"a ClassArbiter at the top": {tool: "log4j2", key: "a", sel: selLevel, files: x(`<Loggers><Root level="info"/></Loggers>` + "\n" + `<ClassArbiter className="java.lang.String"><Loggers><Logger name="a" level="warn"/></Loggers></ClassArbiter>`),
			want: "error: log4j2.xml:3: a classarbiter, an arbiter"},
		"an AppenderRef in an arbiter": {tool: "log4j2", key: "a", sel: selAppenders, files: x(`<Appenders><File name="F" fileName="/x/f.log"/></Appenders><Loggers><Logger name="a" level="info">` + "\n" + `<ClassArbiter className="java.lang.String"><AppenderRef ref="F"/></ClassArbiter></Logger></Loggers>`),
			want: "error: log4j2.xml:3: a classarbiter, an arbiter"},
		"in JSON": {tool: "log4j2", key: "a", sel: selLevel, files: map[string]string{"log4j2.json": `{"Configuration": {"Loggers": {"ClassArbiter": {"className": "java.lang.String", "Logger": {"name": "a", "level": "debug"}}, "Root": {"level": "info"}}}}`},
			want: "error: log4j2.json:1: a classarbiter, an arbiter"},
		"in YAML": {tool: "log4j2", key: "a", sel: selLevel, files: map[string]string{"log4j2.yaml": "Configuration:\n  Loggers:\n    Select:\n      DefaultArbiter:\n        Logger:\n          name: a\n          level: warn\n    Root:\n      level: info\n"},
			want: "error: log4j2.yaml:4: a select, an arbiter"},
		"a YAML item typed as one": {tool: "log4j2", key: "a", sel: selLevel, files: map[string]string{"log4j2.yaml": "Configuration:\n  Loggers:\n    Logger:\n      - type: SystemPropertyArbiter\n        propertyName: p\n"},
			want: "error: log4j2.yaml:4: a systempropertyarbiter, an arbiter"},
		"a properties key": {tool: "log4j2", key: "ROOT", sel: selLevel, files: map[string]string{"log4j2.properties": "rootLogger.level = info\narbiter.a.type = ClassArbiter\narbiter.a.className = java.lang.String\n"},
			want: "error: log4j2.properties:2: arbiter.a.type, a key Log4j does not know"},
		"a logger named arbiter": {tool: "log4j2", key: "arbiter", sel: selLevel, files: x(`<Loggers><Logger name="arbiter" level="warn"/></Loggers>`),
			want: "log4j2.xml:2=WARN"},
	})
}

// PropertiesConfigurationBuilder (Log4j 2.25.3) takes property, script,
// customLevel, filter, appender, logger and rootLogger, case sensitive,
// and builds a component of any other dotted key's first part, failing
// when it has no type: Log4j then ran its default configuration, where the
// plugin had read a WARN. It fails too on a script or filter with no type,
// a component below an appender or a filter with none, an appender
// reference with no ref, a logger of a type it does not know, and a
// number Java does not parse. The cases are the second verify's probes C
// and D and this round's, each tree before the three lines below, run
// through Log4j in a pod (i70-fix3.md): each refused case failed Log4j or
// is marked as refused on the safe side, and each read case loaded with a
// at WARN. Planted breaks: the unknown prefix passed over, the prefixes
// compared in any case, need taking an empty value, a script's type, a
// layout, an appender's filters or a filter's components not asked,
// checkLog4jRest not going down, the appender reference's ref and the
// logger's type not asked, logger.root read, a custom level and
// monitorInterval not asked, javaInt taking any int64,
// shutdownTimeout trimmed, and filters= read.
func TestLog4jRefusesKeysItDoesNotBuild(t *testing.T) {
	const tail = "rootLogger.level=info\nlogger.a.name=a\nlogger.a.level=warn\n"
	for name, c := range map[string]struct{ head, want string }{
		"Arbiter.s.type":                    {"Arbiter.s.type=DefaultArbiter\n", "error: log4j2.properties:1: Arbiter.s.type, a key Log4j does not know"},
		"ARBITER.s.type":                    {"ARBITER.s.type=DefaultArbiter\n", "error: log4j2.properties:1: ARBITER.s.type, a key Log4j does not know"},
		"Foo.s.type":                        {"Foo.s.type=DefaultArbiter\n", "error: log4j2.properties:1: Foo.s.type, a key Log4j does not know"},
		"Logger.a":                          {"Logger.a.name=b\nLogger.a.level=error\n", "error: log4j2.properties:1: Logger.a.name, a key Log4j does not know"},
		"RootLogger.level":                  {"RootLogger.level=warn\n", "error: log4j2.properties:1: RootLogger.level, a key Log4j does not know"},
		"Appender.c":                        {"Appender.c.type=Console\nAppender.c.name=C\n", "error: log4j2.properties:1: Appender.c.type, a key Log4j does not know"},
		"Property.x":                        {"Property.x=warn\n", "error: log4j2.properties:1: Property.x, a key Log4j does not know"},
		"arbiterx.s.type":                   {"arbiterx.s.type=DefaultArbiter\n", "error: log4j2.properties:1: arbiterx.s.type, a key Log4j does not know"},
		"Foo.s":                             {"Foo.s=bar\n", "error: log4j2.properties:1: Foo.s, a key Log4j does not know"},
		"an Arbiter with its keys":          {"Arbiter.s.type=SystemPropertyArbiter\nArbiter.s.propertyName=arb\nArbiter.s.propertyValue=on\n", "error: log4j2.properties:1: Arbiter.s.type, a key Log4j does not know"},
		"Script.s.type":                     {"Script.s.type=x\n", "error: log4j2.properties:1: Script.s.type, a key Log4j does not know"},
		"Filter.f":                          {"Filter.f.type=ThresholdFilter\nFilter.f.level=error\n", "error: log4j2.properties:1: Filter.f.type, a key Log4j does not know"},
		"CustomLevel.x":                     {"CustomLevel.x=350\n", "error: log4j2.properties:1: CustomLevel.x, a key Log4j does not know"},
		"filter.f with no type":             {"filter.f.level=error\n", "error: log4j2.properties:1: filter.f has no type"},
		"script.s with no type":             {"script.s.name=x\n", "error: log4j2.properties:1: script.s has no type"},
		"customLevel.x not a number":        {"customLevel.x=abc\n", "error: log4j2.properties:1: customLevel.x is \"abc\", which Log4j does not read as a number"},
		"rootlogger.level":                  {"rootlogger.level=debug\n", "error: log4j2.properties:1: rootlogger.level, a key Log4j does not know"},
		"monitor.interval":                  {"monitor.interval=5\n", "error: log4j2.properties:1: monitor.interval, a key Log4j does not know"},
		"x.":                                {"x.=1\n", "error: log4j2.properties:1: x., a key Log4j does not know"},
		"filter.f.type empty":               {"filter.f.type=\n", "error: log4j2.properties:1: filter.f has no type"},
		"a filter's component with no type": {"filter.f.type=ThresholdFilter\nfilter.f.onMatch.x=1\n", "error: log4j2.properties:2: filter.f.onMatch has no type"},
		"customLevel.x past an int":         {"customLevel.x=99999999999\n", "error: log4j2.properties:1: customLevel.x is"},
		"customLevel.x of two numbers":      {"customLevel.x=3 5\n", "error: log4j2.properties:1: customLevel.x is"},
		"a layout with no type":             {"appender.c.type=File\nappender.c.name=F\nappender.c.fileName=/x/f.log\nappender.c.layout.pattern=%m\n", "error: log4j2.properties:4: appender.c.layout has no type"},
		"a policy with no type":             {"appender.c.type=RollingFile\nappender.c.name=F\nappender.c.fileName=/x/f.log\nappender.c.filePattern=/x/f-%i.log\nappender.c.policies.size.type=SizeBasedTriggeringPolicy\n", "error: log4j2.properties:5: appender.c.policies has no type"},
		"a component two down with no type": {"appender.c.type=Console\nappender.c.name=C\nappender.c.policies.type=Policies\nappender.c.policies.size.size=1MB\n", "error: log4j2.properties:4: appender.c.policies.size has no type"},
		"an appender's filter with no type": {"appender.c.type=Console\nappender.c.name=C\nappender.c.filter.t.level=error\n", "error: log4j2.properties:3: appender.c.filter.t has no type"},
		"a root's ref with no ref":          {"rootLogger.appenderRef.r.level=info\n", "error: log4j2.properties:1: rootLogger.appenderRef.r has no ref"},
		"a logger's filter with no type":    {"logger.a.filter.f.level=error\n", "error: log4j2.properties:1: logger.a.filter.f has no type"},
		"a logger of another type":          {"logger.a.type=Bogus\n", "error: log4j2.properties:1: logger.a.type is \"Bogus\", which Log4j refuses for a logger"},
		"a root of another type":            {"rootLogger.type=AsyncLogger\n", "error: log4j2.properties:1: rootLogger.type is \"AsyncLogger\", which Log4j refuses for a logger"},
		"monitorInterval not a number":      {"monitorInterval=x\n", "error: log4j2.properties:1: monitorInterval is \"x\", which Log4j does not read as a number"},
		"shutdownTimeout not a number":      {"shutdownTimeout=5 \n", "error: log4j2.properties:1: shutdownTimeout is \"5 \", which Log4j does not read as a number"},
		"logger.root":                       {"logger.root.name=b\nlogger.root.level=debug\n", "error: log4j2.properties:1: logger.root, which Log4j passes over"},
		".x":                                {".x=1\n", "error: log4j2.properties:1: .x, a key Log4j does not know"},
		"Java's other digits":               {"customLevel.x=\\u0663\n", "error: log4j2.properties:1: customLevel.x is"},
		"script.s.type empty":               {"script.s.type=\nscript.s.name=x\n", "error: log4j2.properties:1: script.s has no type"},
		"filters":                           {"filters=f\nfilter.f.type=ThresholdFilter\n", "error: log4j2.properties:1: filters, the older list of components"},
		"Arbiter undotted":                  {"Arbiter=foo\n", "log4j2.properties:4=WARN"},
		"foo undotted":                      {"foo=bar\nstatus=error\nname=x\nstrict=false\ncustomLevel=5\nfilter=x\nscript=x\nappender=x\n", "log4j2.properties:11=WARN"},
		"a typed filter":                    {"filter.f.type=ThresholdFilter\nfilter.f.level=error\n", "log4j2.properties:5=WARN"},
		"a typed script":                    {"script.s.type=ScriptFile\nscript.s.name=x\nscript.s.path=/nope.js\n", "log4j2.properties:6=WARN"},
		"filter.f undotted":                 {"filter.f=x\nscript.s=x\nappender.c=Console\n", "log4j2.properties:6=WARN"},
		"custom levels":                     {"customLevel.x=350 \ncustomLevel.y=+350\ncustomLevel.z=-1\ncustomLevel.e=\ncustomLevel.o=0350\ncustomLevel.p.q=0\ncustomLevel.INFO=350\n", "log4j2.properties:10=WARN"},
		"a typed layout and policy":         {"appender.c.type=RollingFile\nappender.c.name=F\nappender.c.fileName=/x/f.log\nappender.c.filePattern=/x/f-%i.log\nappender.c.layout.type=PatternLayout\nappender.c.layout.pattern=%m\nappender.c.policies.type=Policies\nappender.c.policies.size.type=SizeBasedTriggeringPolicy\nappender.c.policies.size.size=1MB\n", "log4j2.properties:12=WARN"},
		"a logger's other keys":             {"logger.a.foo.bar=1\nlogger.a.additivity=false\n", "log4j2.properties:5=WARN"},
		"numbers":                           {"monitorInterval= 5 \nshutdownTimeout=5\n", "log4j2.properties:5=WARN"},
		"property.x.type":                   {"property.x.type=1\n", "log4j2.properties:4=WARN"},
		"filter..type":                      {"filter..type=ThresholdFilter\n", "log4j2.properties:4=WARN"},
		// The third verify's probe, where Log4j 2.25.3 failed on an empty
		// name or type and loaded a name of a tab.
		"an appender's name empty": {"appender.c.type=Console\nappender.c.name=\n", "error: log4j2.properties:2: appender.c.name is empty, which Log4j refuses"},
		"an appender's type empty": {"appender.c.type=\nappender.c.name=C\n", "error: log4j2.properties:1: appender.c.type is empty, which Log4j refuses"},
		"a logger's name empty":    {"logger.b.name=\nlogger.b.level=error\n", "error: log4j2.properties:1: logger.b.name is empty, which Log4j refuses"},
		"an appender with no name": {"appender.c.type=Console\n", "error: log4j2.properties:1: an appender without a name"},
		"a logger with no name":    {"logger.b.level=error\n", "error: log4j2.properties:1: a logger without a name"},
		"a logger's name a tab":    {"logger.b.name= \\t\nlogger.b.level=error\n", "log4j2.properties:5=WARN"},
	} {
		got := logRead(t, "log4j2", "a", selLevel, map[string]string{"log4j2.properties": c.head + tail})
		if !strings.HasPrefix(got, c.want) {
			t.Errorf("%s: got %s\nwant it to start %s", name, got, c.want)
		}
	}
}
