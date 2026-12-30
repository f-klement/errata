package jvm

import (
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/json"
	"github.com/f-klement/errata/internal/extract/properties"
	"github.com/f-klement/errata/internal/extract/yaml"
	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// log4j2Names are the files Log4j 2 looks for on the class path, in its
// order.
var log4j2Names = []string{
	"log4j2-test.properties", "log4j2-test.yml", "log4j2-test.yaml", "log4j2-test.json", "log4j2-test.jsn", "log4j2-test.xml",
	"log4j2.properties", "log4j2.yml", "log4j2.yaml", "log4j2.json", "log4j2.jsn", "log4j2.xml",
}

// log4j2 is how Log4j reads levels and variables: Level.toLevel takes the
// standard names in any case.
var log4j2 = &logTool{
	name:        "Log4j",
	levels:      []string{"OFF", "FATAL", "ERROR", "WARN", "INFO", "DEBUG", "TRACE", "ALL"},
	rootDefault: "ERROR",
	subst:       log4jSubst,
	twoRoots:    "Log4j refuses",
	log4j:       true,
}

// log4jFiles are the appender plugins whose fileName the plugin reads.
var log4jFiles = []string{"file", "rollingfile", "randomaccessfile", "rollingrandomaccessfile", "memorymappedfile"}

// comp is one component of a Log4j configuration, as each of its formats
// builds the same tree: its plugin's name, its attributes and the
// components below it. Log4j matches both names in any case, so both are
// kept in lower case.
type comp struct {
	typ   string
	line  int
	attrs map[string]ltext
	twice string // an attribute written twice, refused when read
	text  *ltext // an XML element's text
	// elems are an XML element's child elements without children of
	// their own, by lower case name: Log4j reads one whose name is no
	// plugin's as an attribute, which the plugin refuses where it reads
	// that attribute.
	elems map[string]int
	kids  []*comp
}

func newComp(typ string, line int) *comp {
	return &comp{typ: strings.ToLower(typ), line: line, attrs: map[string]ltext{}}
}

func (c *comp) set(name string, v ltext) {
	n := strings.ToLower(name)
	if _, ok := c.attrs[n]; ok {
		c.twice = n
	}
	c.attrs[n] = v
}

// attr is c's attribute name, refused when it is written twice or as a
// child element.
func (c *comp) attr(name string) (ltext, bool, error) {
	if c.twice == name {
		return ltext{}, false, fmt.Errorf("%d: the attribute %s twice, and the plugin does not say which Log4j takes", c.line, name)
	}
	if line, ok := c.elems[name]; ok {
		return ltext{}, false, fmt.Errorf("%d: a %s element, which Log4j reads as the attribute %s when no plugin has its name, and the plugin does not read", line, name, name)
	}
	v, ok := c.attrs[name]
	return v, ok, nil
}

// readLog4j2 answers s from the configuration file Log4j 2 takes.
func readLog4j2(s spec, files []wire.File) ([]wire.Value, string, error) {
	x, err := sent.Index(files)
	if err != nil {
		return nil, "", err
	}
	f, ok := s.first(x, log4j2Names)
	if !ok {
		return nil, fmt.Sprintf("Log4j finds no log4j2 or log4j2-test configuration in %s, the class path directory the entry names, and uses its default configuration", s.where()), nil
	}
	root, err := log4jTree(f)
	if err != nil {
		return nil, "", err
	}
	if err := checkNoArbiter(root); err != nil {
		return nil, "", fmt.Errorf("%s:%w", f.Path, err)
	}
	m := newLogModel(log4j2, f.Path)
	if err := m.fromComps(root); err != nil {
		return nil, "", fmt.Errorf("%s:%w", f.Path, err)
	}
	return m.readLog(s)
}

// log4jTree is f's components, by its format as its name says.
func log4jTree(f wire.File) (*comp, error) {
	switch path.Ext(f.Path) {
	case ".properties":
		return log4jProperties(f)
	case ".xml":
		return log4jXML(f)
	case ".json", ".jsn":
		n, err := json.Parse(f.Data)
		if err != nil {
			return nil, fileError(f.Path, err)
		}
		return log4jNode(f.Path, n, nil)
	}
	return log4jYAML(f)
}

// log4jYAML is the configuration of a YAML file, one document.
func log4jYAML(f wire.File) (*comp, error) {
	notes := map[*core.Node]yamlNote{}
	trees, _, err := yaml.ParseNoted(f.Data, 0, func(n *core.Node, tag string, plain bool) { notes[n] = yamlNote{tag: tag, plain: plain} })
	if err != nil {
		return nil, fileError(f.Path, err)
	}
	if len(trees) != 1 {
		return nil, fmt.Errorf("%s: %d documents, where Log4j reads one", f.Path, len(trees))
	}
	return log4jNode(f.Path, trees[0], notes)
}

// checkNoArbiter refuses a configuration that holds an arbiter at any
// depth: a Select, or a component whose type ends in Arbiter. Log4j keeps
// the components inside an arbiter or drops them by what it decides when
// the configuration loads (a system property, an environment variable, a
// class on the class path, a script), which errata does not see.
func checkNoArbiter(c *comp) error {
	if c.typ == "select" || strings.HasSuffix(c.typ, "arbiter") {
		return fmt.Errorf("%d: a %s, an arbiter, which keeps or drops what it holds by what Log4j finds when it loads, and the plugin does not read", c.line, c.typ)
	}
	for _, k := range c.kids {
		if err := checkNoArbiter(k); err != nil {
			return err
		}
	}
	return nil
}

// log4jNode is the configuration of a JSON or YAML file, as Log4j's
// JsonConfiguration builds it: one key, Configuration, at the top; below
// it, a mapping is a component of the key's type, a sequence a component
// of that type for each mapping in it, and a scalar an attribute.
func log4jNode(file string, n *core.Node, notes map[*core.Node]yamlNote) (*comp, error) {
	if n.Shape != core.Mapping || len(n.Keys) != 1 || !strings.EqualFold(n.Keys[0], "configuration") || n.Vals[0].Shape != core.Mapping {
		return nil, fmt.Errorf("%s: the top is not one mapping under Configuration, which Log4j needs", file)
	}
	root := newComp("configuration", n.Vals[0].Line)
	if err := log4jFill(root, n.Vals[0], notes); err != nil {
		return nil, fmt.Errorf("%s:%w", file, err)
	}
	return root, nil
}

// log4jFill adds the members of the mapping n to c.
func log4jFill(c *comp, n *core.Node, notes map[*core.Node]yamlNote) error {
	for i, k := range n.Keys {
		v := n.Vals[i]
		var err error
		switch v.Shape {
		case core.Mapping:
			err = log4jKid(c, k, v, notes)
		case core.Sequence:
			err = log4jKids(c, k, v, notes)
		default:
			var raw ltext
			if raw, err = log4jScalar(k, v, notes); err == nil {
				c.set(k, raw)
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// log4jKid adds the mapping v under the key k to c, as a component of k's
// type.
func log4jKid(c *comp, k string, v *core.Node, notes map[*core.Node]yamlNote) error {
	kid := newComp(k, v.Line)
	if err := log4jFill(kid, v, notes); err != nil {
		return err
	}
	c.kids = append(c.kids, kid)
	return nil
}

// log4jKids adds each mapping of the sequence v under the key k to c,
// each of the type its type member names, as JsonConfiguration types an
// item of a list, or else of k's.
func log4jKids(c *comp, k string, v *core.Node, notes map[*core.Node]yamlNote) error {
	for _, item := range v.Items {
		if item.Shape != core.Mapping {
			return fmt.Errorf("%d: %s holds an item that is not a mapping, which the plugin does not read", item.Line, k)
		}
		if err := log4jKid(c, k, item, notes); err != nil {
			return err
		}
		kid := c.kids[len(c.kids)-1]
		if t, ok, err := kid.attr("type"); err != nil || ok {
			kid.typ = strings.ToLower(strings.TrimSpace(t.raw))
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// log4jScalar is a scalar's text. A YAML scalar YAML 1.1 types as other
// text, or under a tag, is refused: the plugin does not say how Jackson's
// YAML reader gives Log4j its text.
func log4jScalar(k string, v *core.Node, notes map[*core.Node]yamlNote) (ltext, error) {
	if notes != nil {
		note := notes[v]
		if written, _ := yaml11(v.Text); note.tag != "" || v.NotLiteral || note.plain && !written {
			return ltext{}, fmt.Errorf("%d: %s is %s, which YAML reads as other text or under a tag, and the plugin does not say what Log4j reads", v.Line, k, core.Quote(v.Text))
		}
	}
	if v.Shape == core.Scalar && v.Type == core.TypeNull {
		return ltext{}, fmt.Errorf("%d: %s is null, which the plugin does not say how Log4j reads", v.Line, k)
	}
	return ltext{raw: v.Text, line: v.Line}, nil
}

// log4jXML is the configuration of an XML file, as XmlConfiguration
// builds it: each element a component of its name, with strict="true" of
// the name its type attribute gives, its attributes, and its text.
func log4jXML(f wire.File) (*comp, error) {
	x, err := parseXML(f)
	if err != nil {
		return nil, err
	}
	if len(x.Elems) == 0 || x.name(0) != "configuration" {
		return nil, fmt.Errorf("%s: the top element is not Configuration, which Log4j needs", f.Path)
	}
	strict := false
	if v, ok, _ := x.attr(0, "strict", true); ok && strings.EqualFold(strings.TrimSpace(v.raw), "true") {
		strict = true
	}
	return x.comp(0, strict)
}

// comp is element i and every element below it as components.
func (x *xdoc) comp(i int32, strict bool) (*comp, error) {
	c := newComp(x.name(i), int(x.Elems[i].Line))
	a, b := x.AttrsOf(i)
	for _, at := range x.Attrs[a:b] {
		n := x.names[at.Name]
		if strict && strings.EqualFold(n, "type") {
			c.typ = strings.ToLower(at.Value)
			continue
		}
		c.set(n, ltext{raw: at.Value, line: int(at.Line)})
	}
	if x.Elems[i].Text >= 0 {
		c.text = &ltext{raw: x.Content(i), line: int(x.Elems[i].Line)}
	}
	for _, k := range x.kids(i) {
		kid, err := x.comp(k, strict)
		if err != nil {
			return nil, err
		}
		c.addKid(x.name(k), kid)
	}
	return c, nil
}

// addKid adds kid, an XML element of the name name, below c, noting one
// without children of its own.
func (c *comp) addKid(name string, kid *comp) {
	if len(kid.kids) == 0 {
		if c.elems == nil {
			c.elems = map[string]int{}
		}
		c.elems[name] = kid.line
	}
	c.kids = append(c.kids, kid)
}

// fromComps reads the model from a configuration's components: its
// Properties, Appenders and Loggers. A second of one is refused: Log4j
// takes the first Properties and the last Appenders and Loggers, each
// whole.
func (m *logModel) fromComps(root *comp) error {
	seen := map[string]bool{}
	for _, c := range root.kids {
		read := m.container(c.typ)
		switch {
		case read == nil:
			continue
		case seen[c.typ]:
			return fmt.Errorf("%d: a second %s, of which Log4j reads one and passes over the other, and the plugin does not read", c.line, c.typ)
		}
		seen[c.typ] = true
		if err := read(c); err != nil {
			return err
		}
	}
	return nil
}

// container is how the model reads a configuration's component of type
// typ, nil for one it passes over.
func (m *logModel) container(typ string) func(*comp) error {
	switch typ {
	case "properties":
		return m.log4jProperties
	case "appenders":
		return m.log4jAppenders
	case "loggers":
		return m.log4jLoggers
	}
	return nil
}

// log4jProperties reads each Property: its name and its value, the value
// attribute or the element's text.
func (m *logModel) log4jProperties(c *comp) error {
	for _, p := range c.kids {
		if p.typ != "property" {
			continue
		}
		name, value, err := p.property()
		if err != nil {
			return err
		}
		m.vars[name.raw] = append(m.vars[name.raw], value)
	}
	return nil
}

// property is a Property's name and value, the value attribute or the
// element's text; both are required, and a value written both ways is
// refused, which Log4j reports, taking the text.
func (c *comp) property() (name, value ltext, err error) {
	name, okName, err := c.attr("name")
	if err != nil {
		return name, value, err
	}
	value, okValue, err := c.propertyValue()
	if err == nil && (!okName || !okValue) {
		err = fmt.Errorf("%d: a Property without a name and a value, which the plugin does not read", c.line)
	}
	return name, value, err
}

// propertyValue is a Property's value: its value attribute, or its text.
func (c *comp) propertyValue() (ltext, bool, error) {
	value, ok, err := c.attr("value")
	switch {
	case err != nil:
		return value, false, err
	case len(c.kids) > 0:
		return value, false, fmt.Errorf("%d: a Property with an element inside it, which the plugin does not read", c.line)
	case c.text == nil:
		return value, ok, nil
	case ok && c.text.raw != "":
		return value, false, fmt.Errorf("%d: a Property with a value attribute and a text, which Log4j reports, and the plugin does not read", c.line)
	case ok:
		return value, true, nil
	}
	return *c.text, true, nil
}

// log4jAppenders reads each appender's name and, for a file appender, its
// fileName.
func (m *logModel) log4jAppenders(c *comp) error {
	for _, a := range c.kids {
		if err := m.log4jAppender(a); err != nil {
			return err
		}
	}
	return nil
}

// log4jAppender reads one appender's name and, for a file appender, its
// fileName.
func (m *logModel) log4jAppender(a *comp) error {
	if a.typ == "appender" {
		return fmt.Errorf("%d: an appender of the type Appender, which Log4j has no plugin for: XML names the type in a type attribute under strict=\"true\" alone, and JSON and YAML in a list's item", a.line)
	}
	name, ok, err := a.attr("name")
	if err == nil && !ok {
		err = fmt.Errorf("%d: an appender without a name, which Log4j refuses", a.line)
	}
	if err != nil {
		return err
	}
	resolved, ok, err := m.name(name)
	if err != nil || !ok {
		return err
	}
	app := &logAppender{name: resolved, typ: a.typ, line: a.line}
	m.addAppender(resolved, app)
	app.file, app.nofil, err = a.fileName()
	return err
}

// fileName is the fileName of the appender c, or why the plugin reads
// none.
func (c *comp) fileName() (*ltext, string, error) {
	file, ok, err := c.attr("filename")
	switch {
	case err != nil:
		return nil, "", err
	case !slices.Contains(log4jFiles, c.typ):
		return nil, fmt.Sprintf("is a %s appender, whose file the plugin does not read", c.typ), nil
	case !ok:
		return nil, "has no fileName, and writes to the files its filePattern makes, which the plugin does not read", nil
	}
	return &file, "", nil
}

// log4jLoggers reads Root and each Logger, and their async forms: name,
// level and AppenderRefs.
func (m *logModel) log4jLoggers(c *comp) error {
	for _, l := range c.kids {
		name, ok, err := m.log4jLoggerName(l)
		if err == nil && ok {
			err = m.log4jLogger(l, name)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// log4jLoggerName is the name of the logger l, rootName for the root,
// which it counts; ok is false for a component that is no logger.
func (m *logModel) log4jLoggerName(l *comp) (ltext, bool, error) {
	switch l.typ {
	case "root", "asyncroot":
		m.roots++
		return ltext{raw: rootName, line: l.line}, true, nil
	case "logger", "asynclogger":
	default:
		return ltext{}, false, nil
	}
	n, ok, err := l.attr("name")
	switch {
	case err != nil:
		return n, false, err
	case !ok:
		return n, false, fmt.Errorf("%d: a logger without a name, which Log4j refuses", l.line)
	case strings.EqualFold(strings.TrimSpace(n.raw), rootName):
		return n, false, fmt.Errorf("%d: a logger named %s, which the plugin cannot tell from the root", n.line, strconv.Quote(n.raw))
	}
	return n, true, nil
}

func (m *logModel) log4jLogger(c *comp, name ltext) error {
	resolved, ok, err := m.name(name)
	if err != nil || !ok {
		return err
	}
	lg := m.logger(resolved)
	*lg = logLogger{} // a later definition replaces the earlier
	level, ok, err := c.attr("level")
	if err != nil {
		return err
	}
	if ok {
		lg.levels = append(lg.levels, level)
	}
	for _, k := range c.kids {
		if k.typ != "appenderref" {
			continue
		}
		ref, ok, err := k.attr("ref")
		if err != nil {
			return err
		}
		if ok {
			lg.refs = append(lg.refs, ref)
		}
	}
	return nil
}

// log4jProperties is the configuration of a properties file, as
// PropertiesConfigurationBuilder builds it: property.<name>, each
// appender.<id>.<attribute> with its type, rootLogger.level,
// rootLogger.appenderRef.<id>.ref and the rootLogger = level, refs
// shorthand, and logger.<id>.name, level and appenderRef.<id>.ref. The
// older appenders =, loggers = and filters = lists, a logger's shorthand,
// and what checkLog4jKeys refuses, are refused.
func log4jProperties(f wire.File) (*comp, error) {
	b := &propBuilder{root: newComp("configuration", 1), groups: map[string]*comp{}}
	// Properties.load keeps a key's last value, in the place of its first.
	var keys []string
	last := map[string]ltext{}
	err := properties.Read(f.Data, "iso-8859-1", func(key, value string, line int) error {
		if _, ok := last[key]; !ok {
			keys = append(keys, key)
		}
		last[key] = ltext{raw: value, line: line}
		return nil
	})
	if err == nil {
		err = checkLog4jKeys(keys, last)
	}
	for _, k := range keys {
		if err == nil {
			err = b.add(k, last[k])
		}
	}
	if err == nil {
		err = b.finish()
	}
	if err != nil {
		return nil, fileError(f.Path, err)
	}
	return b.root, nil
}

// propBuilder builds the components of a properties file key by key.
type propBuilder struct {
	root   *comp
	groups map[string]*comp // by appender.<id> or logger.<id>, and the root
	order  []string
}

func (b *propBuilder) group(id, typ string, line int) *comp {
	c := b.groups[id]
	if c == nil {
		c = newComp(typ, line)
		b.groups[id] = c
		b.order = append(b.order, id)
	}
	return c
}

// add reads one key of the file.
func (b *propBuilder) add(key string, v ltext) error {
	parts := strings.Split(key, ".")
	switch {
	case key == "appenders" || key == "loggers" || key == "filters":
		return fmt.Errorf("line %d: %s, the older list of components, which the plugin does not read", v.line, key)
	case parts[0] == "property" && len(parts) >= 2:
		b.property(key, v)
	case parts[0] == "appender" && len(parts) == 3:
		b.group(parts[0]+"."+parts[1], "", v.line).set(parts[2], v)
	case key == "rootLogger":
		return b.shorthand(v)
	}
	return b.loggerKey(parts, v)
}

// property reads property.<name> into the Properties.
func (b *propBuilder) property(key string, v ltext) {
	p := newComp("property", v.line)
	p.set("name", ltext{raw: strings.TrimPrefix(key, "property."), line: v.line})
	p.set("value", v)
	props := b.group("properties", "properties", v.line)
	props.kids = append(props.kids, p)
}

// loggerKey reads a key of rootLogger or of a logger, and refuses a
// logger's shorthand; it passes over any other key.
func (b *propBuilder) loggerKey(parts []string, v ltext) error {
	switch {
	case parts[0] == "rootLogger" && len(parts) > 1 || parts[0] == "logger" && len(parts) >= 3:
		return b.logger(parts, v)
	case parts[0] == "logger" && len(parts) == 2:
		return fmt.Errorf("line %d: %s, a logger's shorthand, which the plugin does not read", v.line, strings.Join(parts, "."))
	}
	return nil
}

// shorthand reads rootLogger = level, ref, ... into the root.
func (b *propBuilder) shorthand(v ltext) error {
	root := b.group("rootLogger", "root", v.line)
	parts := strings.Split(v.raw, ",")
	root.set("level", ltext{raw: strings.TrimSpace(parts[0]), line: v.line})
	for _, ref := range parts[1:] {
		r := newComp("appenderref", v.line)
		r.set("ref", ltext{raw: strings.TrimSpace(ref), line: v.line})
		root.kids = append(root.kids, r)
	}
	return nil
}

// logger reads rootLogger.<...> and logger.<id>.<...>: a level, a name,
// or an appender reference's ref.
func (b *propBuilder) logger(parts []string, v ltext) error {
	id, rest := parts[0], parts[1:]
	typ := "root"
	if id == "logger" {
		id, rest, typ = "logger."+parts[1], parts[2:], "logger"
	}
	c := b.group(id, typ, v.line)
	switch {
	case len(rest) == 1 && (rest[0] == "level" || rest[0] == "name" && typ == "logger"):
		c.set(rest[0], v)
	case len(rest) == 3 && rest[0] == "appenderRef" && rest[2] == "ref":
		r := newComp("appenderref", v.line)
		r.set("ref", v)
		c.kids = append(c.kids, r)
	}
	return nil
}

// finish puts the groups in place: each appender under Appenders with the
// type its type key names, each logger and the root under Loggers.
func (b *propBuilder) finish() error {
	apps, logs := newComp("appenders", 1), newComp("loggers", 1)
	for _, id := range b.order {
		c := b.groups[id]
		switch {
		case strings.HasPrefix(id, "appender."):
			t, ok := c.attrs["type"]
			if !ok {
				return fmt.Errorf("line %d: %s has no type, which Log4j refuses", c.line, id)
			}
			c.typ = strings.ToLower(strings.TrimSpace(t.raw))
			apps.kids = append(apps.kids, c)
		case id == "properties":
			b.root.kids = append(b.root.kids, c)
		default:
			logs.kids = append(logs.kids, c)
		}
	}
	b.root.kids = append(b.root.kids, apps, logs)
	if _, ok := b.groups["rootLogger"]; ok && b.groups["rootLogger"].twice != "" {
		return fmt.Errorf("line %d: rootLogger and rootLogger.level both set the root's level, and the plugin does not say which Log4j takes", b.groups["rootLogger"].line)
	}
	return nil
}
