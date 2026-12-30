package jvm

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
)

// The generators of the oracle's trees. Each draws from small pools, so
// that keys meet, files override each other and placeholders find what
// they name; every pool holds what the plugin refuses or marks not literal
// too, so the corpus holds the plugin to its refusals' edges.

func pick[T any](r *rand.Rand, pool []T) T { return pool[r.IntN(len(pool))] }

func chance(r *rand.Rand, percent int) bool { return r.IntN(100) < percent }

// subset is up to n distinct items of pool, in a random order.
func subset(r *rand.Rand, pool []string, n int) []string { return subsetFrom(r, pool, 0, n) }

// subsetFrom is from to n distinct items of pool, fewer when a draw
// repeats one.
func subsetFrom(r *rand.Rand, pool []string, from, n int) []string {
	var out []string
	for range from + r.IntN(n-from+1) {
		if p := pick(r, pool); !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

var (
	springFiles = []string{
		"application.properties", "application.yml", "application.yaml", "config/application.properties", "config/application.yml",
		"application-a.properties", "application-a.yml", "application-b.properties", "application-b.yaml", "config/application-a.yml",
		"application-c.properties", "application-default.properties", "config/application-b.properties", "application-x.yml",
	}
	springWritten = []string{"k", "k.x", "k.y", "K.X", "k.Y", "my.propName", "my.prop-name", "my.prop_name", "l[0]", "l[1]", "l", "m.x", "srv.port", "srv.Port", "k.x"}
	springKeys    = []string{"k", "k.x", "k.y", "my.prop-name", "l", "l[0]", "l[1]", "m.x", "srv.port", "k", "k.x", "srv.port", "nope"}
	springValues  = []string{
		"v1", "v2", "x y", "a,b", "${k}", "${k.x:dflt}", "${nope:d}", "${nope}", "$${k}", "#{k}", "${my.prop-name}",
		"${k.y}-${srv.port}", "8080", "", "on", "010", "1.50", "~", "true", "${l[0]}", "v3", "w", "1e3", "2.5",
		"v4", "v5", "v6", "9090", "x-${k}", "p", "q", "r",
	}
	springExprs    = []string{"a", "b", "!a", "a & b", "a | c", "default", "(a & b) | c", "b,c", "c", "x"}
	springProfiles = []string{"a", "b", "c", "x"}
	springImports  = []string{"optional:classpath:o.yml", "optional:classpath:o.properties", "optional:classpath:none.yml"}
	// springListKeys are the keys the writers write as one value or as a
	// list of it in every form: name[0] in properties, and in YAML a
	// flow list, a block list under the dotted name or under nested maps.
	springListKeys = []string{"spring.profiles", "spring.config.import"}
)

// genSpring draws a tree of Spring Boot's files and the keys to ask of
// it, under the profiles the arguments name or the files' own.
func genSpring(r *rand.Rand) oracleInput {
	in := oracleInput{Files: map[string]string{}}
	if chance(r, 70) {
		in.Files["application.properties"] = genSpringProperties(r, true)
	}
	for _, f := range subsetFrom(r, springFiles, 1, 4) {
		base := !strings.Contains(f, "-")
		if strings.HasSuffix(f, ".properties") {
			in.Files[f] = genSpringProperties(r, base)
		} else {
			in.Files[f] = genSpringYAML(r, base)
		}
	}
	for _, data := range in.Files {
		if strings.Contains(data, "spring.config.import") || strings.Contains(data, "import:") {
			// What an import names, beside the application's files.
			in.Files["o.yml"] = "k: imp\nsrv.port: 7070\n"
			in.Files["o.properties"] = "k.x=imp\n"
			break
		}
	}
	if chance(r, 50) {
		in.Args = []string{"--spring.profiles.active=" + strings.Join(subset(r, springProfiles, 3), ",")}
	}
	in.Keys = subsetFrom(r, springKeys, 2, 8)
	if in.Args != nil && chance(r, 20) {
		// The active profiles, which the command line sets.
		in.Keys = append(in.Keys, "spring.profiles.active")
	}
	return in
}

// springDoc is one document's properties, in order: each its written key
// and value.
type springDoc [][2]string

// genSpringDoc draws a document: in a base file's first document, maybe
// the profile keys; maybe an activation; then a few properties.
func genSpringDoc(r *rand.Rand, base, first bool) springDoc {
	var d springDoc
	if base && first {
		for _, k := range []string{"spring.profiles.active", "spring.profiles.include", "spring.profiles.default"} {
			if chance(r, 15) {
				d = append(d, [2]string{k, strings.Join(subset(r, springProfiles, 2), ",")})
			}
		}
		if chance(r, 10) {
			d = append(d, [2]string{"spring.profiles.group." + pick(r, springProfiles), strings.Join(subset(r, springProfiles, 2), ",")})
		}
		if chance(r, 2) {
			// The legacy key, which Spring Boot refuses in any document,
			// written as one value or a list as springListKeys say.
			d = append(d, [2]string{"spring.profiles", pick(r, springProfiles)})
		}
	}
	if chance(r, 1) {
		// An import, which overrides what the document sets.
		d = append(d, [2]string{"spring.config.import", pick(r, springImports)})
	}
	if !first && chance(r, 70) || first && chance(r, 10) {
		d = append(d, [2]string{"spring.config.activate.on-profile", pick(r, springExprs)})
	}
	for range 1 + r.IntN(4) {
		d = append(d, [2]string{pick(r, springWritten), pick(r, springValues)})
	}
	return d
}

func genSpringProperties(r *rand.Rand, base bool) string {
	var b strings.Builder
	for i := range 1 + r.IntN(3) {
		if i > 0 {
			b.WriteString(pick(r, []string{"#---\n", "!---\n", "#---\n"}))
		}
		for _, kv := range genSpringDoc(r, base, i == 0) {
			k := kv[0]
			if slices.Contains(springListKeys, k) && chance(r, 70) {
				k += "[0]"
			}
			fmt.Fprintf(&b, "%s%s%s\n", k, pick(r, []string{"=", " = ", ": ", " "}), kv[1])
		}
	}
	return b.String()
}

func genSpringYAML(r *rand.Rand, base bool) string {
	var b strings.Builder
	if chance(r, 2) {
		// A plain <<, which SnakeYAML fails on, and Spring with it.
		b.WriteString("z: <<\n")
	}
	for i := range 1 + r.IntN(3) {
		if i > 0 {
			b.WriteString("---\n")
		}
		seen := map[string]bool{}
		for _, kv := range genSpringDoc(r, base, i == 0) {
			if seen[kv[0]] {
				continue
			}
			seen[kv[0]] = true
			switch {
			case slices.Contains(springListKeys, kv[0]):
				writeSpringYAMLList(r, &b, kv[0], kv[1])
			case kv[0] == "l" && chance(r, 60):
				fmt.Fprintf(&b, "l: [%s, %s]\n", pick(r, []string{"p", "q", "8"}), pick(r, []string{"r", "s"}))
			case kv[0] == "m.x" && chance(r, 50):
				fmt.Fprintf(&b, "m:\n  x: %s\n", yamlScalar(kv[1]))
			default:
				fmt.Fprintf(&b, "%s: %s\n", kv[0], yamlScalar(kv[1]))
			}
		}
	}
	return b.String()
}

// writeSpringYAMLList writes the key k with the one value v: as a scalar,
// a flow list, a block list under the dotted key, or a block list under
// nested maps.
func writeSpringYAMLList(r *rand.Rand, b *strings.Builder, k, v string) {
	switch r.IntN(4) {
	case 0:
		fmt.Fprintf(b, "%s: %s\n", k, v)
	case 1:
		fmt.Fprintf(b, "%s: [%s]\n", k, v)
	case 2:
		fmt.Fprintf(b, "%s:\n  - %s\n", k, v)
	default:
		indent := ""
		for _, el := range strings.Split(k, ".") {
			fmt.Fprintf(b, "%s%s:\n", indent, el)
			indent += "  "
		}
		fmt.Fprintf(b, "%s- %s\n", indent, v)
	}
}

// yamlScalar is v as a YAML scalar: plain where YAML reads it as v's
// text or types it, quoted where a plain scalar would not hold it.
func yamlScalar(v string) string {
	if v == "" || strings.ContainsAny(v[:1], "#&*!|>'\"%@`{[,") || strings.Contains(v, ": ") || strings.Contains(v, " #") || strings.Contains(v, "&") {
		return "'" + strings.ReplaceAll(v, "'", "''") + "'"
	}
	return v
}

var (
	logLoggers   = []string{"a", "b", "a.b"}
	logAppenders = []string{"FILE", "F2", "CON"}
	logQueried   = []string{rootName, "a", "b", "a.b"}
)

// genLogback draws a logback.xml, and sometimes a logback-test.xml beside
// it, of properties, appenders, loggers and roots in any order.
func genLogback(r *rand.Rand) oracleInput {
	in := oracleInput{Files: map[string]string{}, Loggers: logQueried}
	if chance(r, 95) {
		in.Files["logback.xml"] = genLogbackFile(r)
	}
	if chance(r, 10) {
		in.Files["logback-test.xml"] = genLogbackFile(r)
	}
	return in
}

var (
	logbackVarValues = []string{"warn", "/tmp/log", "${P}", "${Q:-info}", "DEBUG", "${NOPE:-error}", "${LOG_DIR}"}
	logbackLevels    = []string{"debug", "WARN", "Info", "${P}", "${NOPE:-error}", "INHERITED", "bogus", " warn ", "${Q}", "OFF", "TRACE", "error"}
	logbackFileNames = []string{"/tmp/a.log", "${LOG_DIR}/b.log", "${LOG_DIR:-/tmp/x}/c.log", " /tmp/s.log ", "${P}.log", "/tmp/d.log"}
)

func genLogbackFile(r *rand.Rand) string {
	var parts []string
	for range r.IntN(4) {
		parts = append(parts, fmt.Sprintf(`<%s name="%s" value="%s"/>`, pick(r, []string{"property", "variable"}), pick(r, []string{"P", "Q", "LOG_DIR"}), pick(r, logbackVarValues)))
	}
	for range 1 + r.IntN(3) {
		parts = append(parts, genLogbackAppender(r))
	}
	for range r.IntN(4) {
		parts = append(parts, genLogbackLogger(r, fmt.Sprintf(`logger name="%s"`, pick(r, logLoggers)), "logger"))
	}
	for range r.IntN(3) {
		parts = append(parts, genLogbackLogger(r, "root", "root"))
	}
	r.Shuffle(len(parts), func(i, j int) { parts[i], parts[j] = parts[j], parts[i] })
	return "<?xml version=\"1.0\"?>\n<configuration>\n" + strings.Join(parts, "\n") + "\n</configuration>\n"
}

func genLogbackAppender(r *rand.Rand) string {
	name := pick(r, logAppenders)
	enc := "<encoder><pattern>%m%n</pattern></encoder>"
	switch r.IntN(3) {
	case 0:
		return fmt.Sprintf("<appender name=\"%s\" class=\"ch.qos.logback.core.FileAppender\">\n<file>%s</file>\n%s\n</appender>", name, pick(r, logbackFileNames), enc)
	case 1:
		return fmt.Sprintf("<appender name=\"%s\" class=\"ch.qos.logback.core.rolling.RollingFileAppender\">\n<file>%s</file>\n<rollingPolicy class=\"ch.qos.logback.core.rolling.TimeBasedRollingPolicy\"><fileNamePattern>/tmp/r-%s.%%d.log</fileNamePattern></rollingPolicy>\n%s\n</appender>", name, pick(r, logbackFileNames), name, enc)
	}
	return fmt.Sprintf("<appender name=\"%s\" class=\"ch.qos.logback.core.ConsoleAppender\">%s</appender>", name, enc)
}

func genLogbackLogger(r *rand.Rand, open, closeTag string) string {
	var b strings.Builder
	b.WriteString("<" + open)
	child := ""
	switch r.IntN(3) {
	case 0:
		fmt.Fprintf(&b, ` level="%s"`, pick(r, logbackLevels))
	case 1:
		child = fmt.Sprintf(`<level value="%s"/>`, pick(r, logbackLevels))
	}
	b.WriteString(">\n" + child)
	for range r.IntN(3) {
		fmt.Fprintf(&b, `<appender-ref ref="%s"/>`, pick(r, append([]string{"NOPE"}, logAppenders...)))
	}
	b.WriteString("\n</" + closeTag + ">")
	return b.String()
}

var (
	log4jLevels    = []string{"debug", "WARN", "Info", "${lvl}", "${nope:-error}", "bogus", " warn ", "OFF", "fatal", "trace"}
	log4jFileNames = []string{"/tmp/l4/a.log", "${dir}/b.log", "${sys:nope:-/tmp/l4}/c.log", "$${x}/d.log", "${dir:-/tmp/y}/e.log", "/tmp/l4/f.log"}
	log4jVarValues = []string{"/tmp/l4", "warn", "${lvl2:-info}", "debug", "/tmp/m"}
)

// log4jConf is a drawn Log4j configuration, written in each format. The
// forms only one format writes are drawn for every configuration and
// passed over by the others: a second Loggers or Appenders in XML, and
// appenders as a list of typed items in YAML.
type log4jConf struct {
	props   []log4jProp
	apps    []log4jApp
	loggers []log4jLogger
	// again is "loggers" or "appenders" for an XML file that writes a
	// second, empty one of them, "" for none.
	again string
	typed bool
	// arbiter is "select" for a Select with a DefaultArbiter in Loggers,
	// "class" for a ClassArbiter, which XML writes around a second
	// Loggers and YAML in Loggers, "" for none; properties writes either
	// as arbiter. keys.
	arbiter string
}

// log4jProp is a property; attr writes its value as a value attribute in
// XML, and both writes the text "both" too.
type log4jProp struct {
	name, value string
	attr, both  bool
}

// log4jApp is an appender; generic writes it in XML as an Appender
// element with a type attribute, which Log4j refuses outside strict mode.
type log4jApp struct {
	typ, name, file string
	generic         bool
}

// log4jLogger is a logger; elem writes its level in XML as a level
// element, which Log4j reads as the attribute.
type log4jLogger struct {
	name, level string // name "" for the root; level "" for none
	refs        []string
	elem        bool
}

// genLog4j2 draws a Log4j configuration in XML, properties or YAML, and
// sometimes a log4j2-test.xml beside it.
func genLog4j2(r *rand.Rand) oracleInput {
	in := oracleInput{Files: map[string]string{}, Loggers: logQueried}
	c := genLog4jConf(r)
	switch r.IntN(4) {
	case 0, 1:
		in.Files["log4j2.xml"] = c.xml()
	case 2:
		in.Files["log4j2.properties"] = c.properties()
	default:
		in.Files[pick(r, []string{"log4j2.yaml", "log4j2.yml"})] = c.yaml()
	}
	if chance(r, 10) {
		in.Files["log4j2-test.xml"] = genLog4jConf(r).xml()
	}
	return in
}

func genLog4jConf(r *rand.Rand) log4jConf {
	var c log4jConf
	for range r.IntN(3) {
		c.props = append(c.props, log4jProp{pick(r, []string{"dir", "lvl", "lvl2"}), pick(r, log4jVarValues), chance(r, 20), chance(r, 5)})
	}
	for range 1 + r.IntN(3) {
		var a log4jApp
		switch r.IntN(3) {
		case 0:
			a = log4jApp{typ: "File", name: pick(r, []string{"F", "G"}), file: pick(r, log4jFileNames)}
		case 1:
			a = log4jApp{typ: "RollingFile", name: "R", file: pick(r, log4jFileNames)}
		default:
			a = log4jApp{typ: "Console", name: "C"}
		}
		a.generic = chance(r, 5)
		c.apps = append(c.apps, a)
	}
	names := append([]string{""}, logLoggers...)
	for range 1 + r.IntN(3) {
		l := log4jLogger{name: pick(r, names)}
		if chance(r, 70) {
			l.level = pick(r, log4jLevels)
		}
		l.refs = subset(r, []string{"F", "G", "R", "C", "NOPE"}, 2)
		l.elem = l.level != "" && chance(r, 8)
		c.loggers = append(c.loggers, l)
	}
	if chance(r, 6) {
		c.again = pick(r, []string{"loggers", "appenders"})
	}
	c.typed = chance(r, 30)
	if chance(r, 6) {
		c.arbiter = pick(r, []string{"select", "class"})
	}
	return c
}

func (c log4jConf) xml() string {
	var b strings.Builder
	b.WriteString("<?xml version=\"1.0\"?>\n<Configuration>\n")
	if len(c.props) > 0 {
		b.WriteString("<Properties>\n")
		for _, p := range c.props {
			switch {
			case p.both:
				fmt.Fprintf(&b, "<Property name=\"%s\" value=\"%s\">both</Property>\n", p.name, p.value)
			case p.attr:
				fmt.Fprintf(&b, "<Property name=\"%s\" value=\"%s\"/>\n", p.name, p.value)
			default:
				fmt.Fprintf(&b, "<Property name=\"%s\">%s</Property>\n", p.name, p.value)
			}
		}
		b.WriteString("</Properties>\n")
	}
	b.WriteString("<Appenders>\n")
	for _, a := range c.apps {
		switch {
		case a.generic:
			fmt.Fprintf(&b, "<Appender type=\"%s\" name=\"%s\" fileName=\"%s\"/>\n", a.typ, a.name, a.file)
		case a.typ == "File":
			fmt.Fprintf(&b, "<File name=\"%s\" fileName=\"%s\"><PatternLayout pattern=\"%%m%%n\"/></File>\n", a.name, a.file)
		case a.typ == "RollingFile":
			fmt.Fprintf(&b, "<RollingFile name=\"%s\" fileName=\"%s\" filePattern=\"/tmp/l4/r-%%i.log\"><Policies><SizeBasedTriggeringPolicy size=\"1MB\"/></Policies></RollingFile>\n", a.name, a.file)
		default:
			fmt.Fprintf(&b, "<Console name=\"%s\"/>\n", a.name)
		}
	}
	b.WriteString("</Appenders>\n")
	if c.again == "appenders" {
		b.WriteString("<Appenders><Console name=\"C\"/></Appenders>\n")
	}
	b.WriteString("<Loggers>\n")
	for _, l := range c.loggers {
		tag, attrs := "Root", ""
		if l.name != "" {
			tag, attrs = "Logger", fmt.Sprintf(" name=\"%s\"", l.name)
		}
		if l.level != "" && !l.elem {
			attrs += fmt.Sprintf(" level=\"%s\"", l.level)
		}
		fmt.Fprintf(&b, "<%s%s>", tag, attrs)
		if l.elem {
			fmt.Fprintf(&b, "<level>%s</level>", l.level)
		}
		for _, ref := range l.refs {
			fmt.Fprintf(&b, "<AppenderRef ref=\"%s\"/>", ref)
		}
		fmt.Fprintf(&b, "</%s>\n", tag)
	}
	if c.arbiter == "select" {
		b.WriteString("<Select><DefaultArbiter><Logger name=\"b\" level=\"warn\"/></DefaultArbiter></Select>\n")
	}
	b.WriteString("</Loggers>\n")
	if c.arbiter == "class" {
		b.WriteString("<ClassArbiter className=\"java.lang.String\"><Loggers><Logger name=\"b\" level=\"debug\"/></Loggers></ClassArbiter>\n")
	}
	if c.again == "loggers" {
		b.WriteString("<Loggers><Logger name=\"b\" level=\"warn\"/></Loggers>\n")
	}
	b.WriteString("</Configuration>\n")
	return b.String()
}

func (c log4jConf) properties() string {
	var b strings.Builder
	for _, p := range c.props {
		fmt.Fprintf(&b, "property.%s = %s\n", p.name, p.value)
	}
	for i, a := range c.apps {
		fmt.Fprintf(&b, "appender.a%d.type = %s\nappender.a%d.name = %s\n", i, a.typ, i, a.name)
		if a.file != "" {
			fmt.Fprintf(&b, "appender.a%d.fileName = %s\n", i, a.file)
		}
		if a.typ == "RollingFile" {
			fmt.Fprintf(&b, "appender.a%d.filePattern = /tmp/l4/r-%%i.log\nappender.a%d.policies.type = Policies\nappender.a%d.policies.size.type = SizeBasedTriggeringPolicy\n", i, i, i)
		}
	}
	for i, l := range c.loggers {
		prefix := fmt.Sprintf("logger.l%d", i)
		if l.name == "" {
			prefix = "rootLogger"
		} else {
			fmt.Fprintf(&b, "%s.name = %s\n", prefix, l.name)
		}
		if l.level != "" {
			fmt.Fprintf(&b, "%s.level = %s\n", prefix, l.level)
		}
		for j, ref := range l.refs {
			fmt.Fprintf(&b, "%s.appenderRef.r%d.ref = %s\n", prefix, j, ref)
		}
	}
	if c.arbiter != "" {
		b.WriteString("arbiter.s.type = ClassArbiter\narbiter.s.className = java.lang.String\narbiter.s.logger.x.name = b\narbiter.s.logger.x.level = debug\n")
	}
	return b.String()
}

func (c log4jConf) yaml() string {
	var b strings.Builder
	b.WriteString("Configuration:\n")
	if len(c.props) > 0 {
		b.WriteString("  Properties:\n    Property:\n")
		for _, p := range c.props {
			fmt.Fprintf(&b, "      - name: %s\n        value: %s\n", p.name, yamlScalar(p.value))
		}
	}
	b.WriteString("  Appenders:\n")
	if c.typed {
		// One list of items, each typed by its type member.
		b.WriteString("    Appender:\n")
		for _, a := range c.apps {
			fmt.Fprintf(&b, "      - type: %s\n        name: %s\n", a.typ, a.name)
			writeLog4jYAMLApp(&b, a)
		}
	}
	byType := map[string][]log4jApp{}
	var types []string
	for _, a := range c.apps {
		if c.typed {
			break
		}
		if byType[a.typ] == nil {
			types = append(types, a.typ)
		}
		byType[a.typ] = append(byType[a.typ], a)
	}
	for _, typ := range types {
		fmt.Fprintf(&b, "    %s:\n", typ)
		for _, a := range byType[typ] {
			fmt.Fprintf(&b, "      - name: %s\n", a.name)
			writeLog4jYAMLApp(&b, a)
		}
	}
	b.WriteString("  Loggers:\n")
	var loggers []log4jLogger
	for _, l := range c.loggers {
		if l.name == "" {
			b.WriteString("    Root:\n")
			writeLog4jYAMLLogger(&b, "      ", l)
		} else {
			loggers = append(loggers, l)
		}
	}
	if len(loggers) > 0 {
		b.WriteString("    Logger:\n")
		for _, l := range loggers {
			fmt.Fprintf(&b, "      - name: %s\n", l.name)
			writeLog4jYAMLLogger(&b, "        ", l)
		}
	}
	switch c.arbiter {
	case "select":
		b.WriteString("    Select:\n      DefaultArbiter:\n        Logger:\n          name: b\n          level: warn\n")
	case "class":
		b.WriteString("    ClassArbiter:\n      className: java.lang.String\n      Logger:\n        name: b\n        level: debug\n")
	}
	return b.String()
}

// writeLog4jYAMLApp writes the members of the YAML item a after its name.
func writeLog4jYAMLApp(b *strings.Builder, a log4jApp) {
	if a.file != "" {
		fmt.Fprintf(b, "        fileName: %s\n", yamlScalar(a.file))
	}
	if a.typ == "RollingFile" {
		b.WriteString("        filePattern: /tmp/l4/r-%i.log\n        Policies:\n          SizeBasedTriggeringPolicy:\n            size: 1MB\n")
	}
}

func writeLog4jYAMLLogger(b *strings.Builder, indent string, l log4jLogger) {
	if l.level != "" {
		fmt.Fprintf(b, "%slevel: %s\n", indent, yamlScalar(l.level))
	}
	if len(l.refs) > 0 {
		fmt.Fprintf(b, "%sAppenderRef:\n", indent)
		for _, ref := range l.refs {
			fmt.Fprintf(b, "%s  - ref: %s\n", indent, ref)
		}
	}
}
