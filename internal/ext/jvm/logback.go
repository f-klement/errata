package jvm

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/extract/core/xmlparse"
	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// logbackNames are the files Logback looks for on the class path, in its
// order.
var logbackNames = []string{"logback-test.xml", "logback.xml"}

// logback is how Logback reads levels and variables. Its Level.toLevel
// takes the names in any case; INHERITED and NULL unset a logger's level.
// A fresh LoggerContext's root is DEBUG, but once a file configures it the
// root of a file that sets no level is INFO, as the oracle measured.
var logback = &logTool{
	name:        "Logback",
	levels:      []string{"ALL", "TRACE", "DEBUG", "INFO", "WARN", "ERROR", "OFF"},
	unset:       []string{"INHERITED", "NULL"},
	rootDefault: "INFO",
	twoRoots:    "Logback reads in part, the first one's level winning, and the plugin does not read",
	subst:       logbackSubst,
	inOrder:     true,
}

// logbackRefused are the elements whose reading the plugin does not claim:
// each brings in a file, a condition or a value errata does not see, or
// is Spring Boot's, which plain Logback ignores and Spring reads.
var logbackRefused = []string{"include", "if", "then", "else", "springprofile", "springproperty", "define", "insertfromjndi", "import", "propertiesconfigurator"}

// logbackFiles are the appender classes whose file the plugin reads.
var logbackFiles = []string{"ch.qos.logback.core.FileAppender", "ch.qos.logback.core.rolling.RollingFileAppender"}

// readLogback answers s from the configuration file Logback takes.
func readLogback(s spec, files []wire.File) ([]wire.Value, string, error) {
	x, err := sent.Index(files)
	if err != nil {
		return nil, "", err
	}
	f, ok := s.first(x, logbackNames)
	if !ok {
		return nil, fmt.Sprintf("Logback finds neither logback-test.xml nor logback.xml in %s, the class path directory the entry names, and configures itself without a file", s.where()), nil
	}
	m, err := parseLogback(f)
	if err != nil {
		return nil, "", err
	}
	return m.readLog(s)
}

// xdoc is a parsed XML file with its names by id.
type xdoc struct {
	*xmlparse.Doc
	names []string
}

func parseXML(f wire.File) (*xdoc, error) {
	doc, err := xmlparse.Parse(f.Data, int64(len(f.Data))+1)
	if err != nil {
		return nil, fileError(f.Path, err)
	}
	x := &xdoc{Doc: doc, names: make([]string, len(doc.Names))}
	for n, id := range doc.Names {
		x.names[id] = n
	}
	return x, nil
}

// name is element i's local name, in lower case: Logback's and Log4j's
// rules both match an element's name in any case.
func (x *xdoc) name(i int32) string { return strings.ToLower(x.names[x.Elems[i].Name]) }

// attr is element i's attribute called name, in any case when fold, and
// whether it has one; two attributes that are one name are refused.
func (x *xdoc) attr(i int32, name string, fold bool) (ltext, bool, error) {
	var out ltext
	found := false
	a, b := x.AttrsOf(i)
	for _, at := range x.Attrs[a:b] {
		n := x.names[at.Name]
		if n == name || fold && strings.EqualFold(n, name) {
			if found {
				return out, false, fmt.Errorf("%d: the attribute %s twice", at.Line, name)
			}
			out, found = ltext{raw: at.Value, line: int(at.Line)}, true
		}
	}
	return out, found, nil
}

// kids are element i's child elements.
func (x *xdoc) kids(i int32) []int32 {
	var out []int32
	for k := x.Elems[i].Kid; k >= 0; k = x.Elems[k].Next {
		out = append(out, k)
	}
	return out
}

// parseLogback reads f as Logback's Joran reads a configuration.
func parseLogback(f wire.File) (*logModel, error) {
	x, err := parseXML(f)
	if err != nil {
		return nil, err
	}
	if len(x.Elems) == 0 || x.name(0) != "configuration" {
		return nil, fmt.Errorf("%s: the top element is not configuration, which Logback needs", f.Path)
	}
	for i := range x.Elems {
		if n := x.name(int32(i)); containsFold(logbackRefused, n) {
			return nil, fmt.Errorf("%s:%d: a %s element, whose reading the plugin does not claim", f.Path, x.Elems[i].Line, n)
		}
	}
	m := newLogModel(logback, f.Path)
	r := logbackReader{x: x, m: m}
	for _, k := range x.kids(0) {
		if err := r.top(k); err != nil {
			return nil, fmt.Errorf("%s:%w", f.Path, err)
		}
	}
	return m, nil
}

func containsFold(list []string, s string) bool {
	for _, l := range list {
		if strings.EqualFold(l, s) {
			return true
		}
	}
	return false
}

type logbackReader struct {
	x *xdoc
	m *logModel
}

// top reads one element below configuration.
func (r logbackReader) top(k int32) error {
	switch r.x.name(k) {
	case "property", "variable":
		return r.property(k)
	case "timestamp":
		key, _, err := r.x.attr(k, "key", false)
		r.m.computed[key.raw] = true
		r.m.vars[key.raw] = append(r.m.vars[key.raw], key)
		return err
	case "appender":
		return r.appender(k)
	case "logger", "root":
		return r.logger(k)
	}
	return nil
}

// property reads a variable's definition: a name and a value. One read
// from a file or a resource is refused.
func (r logbackReader) property(k int32) error {
	for _, from := range []string{"file", "resource"} {
		if _, ok, _ := r.x.attr(k, from, false); ok {
			return fmt.Errorf("%d: a property read from a %s, which the plugin does not read", r.x.Elems[k].Line, from)
		}
	}
	name, value, err := r.nameValue(k)
	if err == nil {
		value.ord = int(k) + 1
		r.m.vars[name.raw] = append(r.m.vars[name.raw], value)
	}
	return err
}

// nameValue are the name and value attributes of the property k, both
// required.
func (r logbackReader) nameValue(k int32) (name, value ltext, err error) {
	name, okName, err := r.x.attr(k, "name", false)
	if err != nil {
		return name, value, err
	}
	value, okValue, err := r.x.attr(k, "value", false)
	if err == nil && (!okName || !okValue) {
		err = fmt.Errorf("%d: a property without a name and a value, which the plugin does not read", r.x.Elems[k].Line)
	}
	return name, value, err
}

// appender reads an appender's name and, for a file appender, its file.
func (r logbackReader) appender(k int32) error {
	name, _, err := r.x.attr(k, "name", false)
	if err != nil {
		return err
	}
	resolved, ok, err := r.m.name(name)
	if err != nil || !ok {
		return err
	}
	a := &logAppender{name: resolved, line: int(r.x.Elems[k].Line), pattern: r.pattern(k)}
	r.m.addAppender(resolved, a)
	class, _, err := r.x.attr(k, "class", false)
	if err == nil {
		a.file, a.nofil = r.fileElem(k, class)
	}
	return err
}

// fileElem is the file element of the appender k of class, or why the
// plugin reads none.
func (r logbackReader) fileElem(k int32, class ltext) (*ltext, string) {
	var files []int32
	for _, c := range r.x.kids(k) {
		if r.x.name(c) == "file" {
			files = append(files, c)
		}
	}
	switch {
	case !containsExact(logbackFiles, strings.TrimSpace(class.raw)):
		return nil, fmt.Sprintf("is of class %s, whose file the plugin does not read", strconv.Quote(class.raw))
	case len(files) == 0:
		return nil, "has no file element, and its file is the one its rolling policy's pattern makes, which the plugin does not read"
	case len(files) > 1:
		return nil, "has two file elements, and the plugin does not say which Logback takes"
	}
	return &ltext{raw: r.x.Content(files[0]), line: int(r.x.Elems[files[0]].Line)}, ""
}

// pattern is the fileNamePattern of the rolling policy of the appender
// k, nil when it has none.
func (r logbackReader) pattern(k int32) *ltext {
	for _, c := range r.x.kids(k) {
		if r.x.name(c) != "rollingpolicy" {
			continue
		}
		for _, p := range r.x.kids(c) {
			if r.x.name(p) == "filenamepattern" {
				return &ltext{raw: r.x.Content(p), line: int(r.x.Elems[p].Line)}
			}
		}
	}
	return nil
}

func containsExact(list []string, s string) bool {
	for _, l := range list {
		if l == s {
			return true
		}
	}
	return false
}

// logger reads a logger or the root: its level, from the level attribute
// or a level element's value, and its appender references.
func (r logbackReader) logger(k int32) error {
	name, err := r.loggerName(k)
	if err != nil {
		return err
	}
	resolved, ok, err := r.m.name(name)
	if err != nil || !ok {
		return err
	}
	l := r.m.logger(resolved)
	level, hasLevel, err := r.x.attr(k, "level", false)
	if err != nil {
		return err
	}
	hasLevel = hasLevel && level.raw != ""
	if hasLevel {
		l.levels = append(l.levels, level)
	}
	for _, c := range r.x.kids(k) {
		if err := r.loggerChild(l, c, hasLevel); err != nil {
			return err
		}
	}
	return nil
}

// loggerName is the name of the logger k, rootName for the root, which it
// counts.
func (r logbackReader) loggerName(k int32) (ltext, error) {
	if r.x.name(k) == "root" {
		r.m.roots++
		return ltext{raw: rootName, line: int(r.x.Elems[k].Line)}, nil
	}
	name, _, err := r.x.attr(k, "name", false)
	return name, err
}

// loggerChild reads a level or an appender-ref element below a logger.
func (r logbackReader) loggerChild(l *logLogger, c int32, hasLevel bool) error {
	switch r.x.name(c) {
	case "level":
		return r.levelElem(l, c, hasLevel)
	case "appender-ref":
		ref, ok, err := r.x.attr(c, "ref", false)
		if err == nil && ok {
			l.refs = append(l.refs, ref)
		}
		return err
	}
	return nil
}

// levelElem reads the level element c of the logger l, refused beside a
// level attribute or without a value.
func (r logbackReader) levelElem(l *logLogger, c int32, hasLevel bool) error {
	v, ok, err := r.x.attr(c, "value", false)
	if err == nil && (!ok || hasLevel) {
		err = fmt.Errorf("%d: a level element beside a level attribute, or without a value", r.x.Elems[c].Line)
	}
	if err == nil {
		l.levels = append(l.levels, v)
	}
	return err
}
