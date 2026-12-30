package jvm

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// rootName is the key that names the root logger, in any case.
const rootName = "ROOT"

// ltext is a text a logging configuration writes, before substitution,
// and its line.
type ltext struct {
	raw  string
	line int
	// ord is a Logback variable's definition's place in the file, from 1.
	ord int
}

// logModel is what a logging configuration says of its loggers and
// appenders, read from Logback's or Log4j's file.
type logModel struct {
	t    *logTool
	file string
	// key is the entry's logger or appender, each value's key.
	key string
	budget
	// vars are the variables the file defines, each by every definition.
	vars map[string][]ltext
	// computed are variables the file defines from what errata does not
	// see, such as Logback's timestamp.
	computed map[string]bool
	// loggers are by name, the root under rootName.
	loggers map[string]*logLogger
	// appenders are by name, each by every definition.
	appenders map[string][]*logAppender
	// unnamed is a logger or appender whose name errata cannot resolve,
	// which may be the one an entry names.
	unnamed *ltext
	// roots counts the root logger's definitions.
	roots int
	// order is every appender's definition, in the file's order.
	order []*logAppender
}

// logLogger is one logger's settings, from every element that names it.
type logLogger struct {
	levels []ltext
	refs   []ltext
}

// logAppender is one appender: its file, or why it has none the plugin
// reads.
type logAppender struct {
	name  string
	typ   string
	line  int
	file  *ltext
	nofil string
	// pattern is a Logback rolling policy's fileNamePattern.
	pattern *ltext
}

// logTool is what differs between Logback and Log4j in reading a model:
// the levels and the substitution.
type logTool struct {
	name string
	// levels are the level names, which the tool reads in any case.
	levels []string
	// unset are the level words that leave a logger's level unset.
	unset []string
	// rootDefault is the root's level when the file sets none.
	rootDefault string
	// subst is raw with the file's variables filled in, as the tool
	// fills them in, and whether it is literal.
	subst func(m *logModel, raw string, stack []string) (string, bool, error)
	// twoRoots is what the tool makes of a file with two root loggers.
	twoRoots string
	// inOrder says the tool fills in a variable's definition where it
	// stands, from the definitions before it, as Logback does.
	inOrder bool
	// log4j is Log4j's way with a configuration: a logger's later
	// definition replaces the earlier, one root at most, a default console
	// on a root the file does not define, and only appenders of two types
	// on one file refused; where Logback merges a logger's definitions and
	// skips any second appender on one file or one pattern.
	log4j bool
}

func newLogModel(t *logTool, file string) *logModel {
	return &logModel{t: t, file: file, vars: map[string][]ltext{}, computed: map[string]bool{}, loggers: map[string]*logLogger{}, appenders: map[string][]*logAppender{}}
}

// logger is the logger named name, made when it is new.
func (m *logModel) logger(name string) *logLogger {
	if strings.EqualFold(name, rootName) {
		name = rootName
	}
	l := m.loggers[name]
	if l == nil {
		l = &logLogger{}
		m.loggers[name] = l
	}
	return l
}

// name is raw, a logger's or an appender's name, filled in; ok is false
// when it is not literal, which the model notes.
func (m *logModel) name(raw ltext) (string, bool, error) {
	text, lit, err := m.t.subst(m, raw.raw, nil)
	if err != nil {
		return "", false, m.lineError(raw.line, err)
	}
	if !lit && m.unnamed == nil {
		m.unnamed = &raw
	}
	return text, lit, nil
}

func (m *logModel) lineError(line int, err error) error {
	return fmt.Errorf("%s:%d: %w", m.file, line, err)
}

// variable is the value of the variable name, filled in, and whether it is
// literal: not when the file does not define it, defines it from what
// errata does not see, or defines it twice; and for Logback not when the
// definition being filled in, the last of stack, stands before it, since
// Logback fills a definition in where it stands and the later one is then
// undefined.
func (m *logModel) variable(name string, stack []string) (string, bool, error) {
	defs := m.vars[name]
	switch {
	case len(defs) != 1 || m.computed[name]:
		return "", false, nil
	case slices.Contains(stack, name):
		return "", false, fmt.Errorf("the variable %s is defined through itself", strconv.Quote(name))
	case m.t.inOrder && len(stack) > 0 && defs[0].ord > m.vars[stack[len(stack)-1]][0].ord:
		return "", false, nil
	}
	return m.t.subst(m, defs[0].raw, append(stack, name))
}

// readLog answers s from the model.
func (m *logModel) readLog(s spec) ([]wire.Value, string, error) {
	if m.unnamed != nil {
		return nil, "", m.lineError(m.unnamed.line, fmt.Errorf("a name, %s, that the file fills in from what errata does not see, and which may be %s", strconv.Quote(m.unnamed.raw), s.key))
	}
	m.key = s.key
	if m.roots > 1 {
		return nil, "", fmt.Errorf("%s: %d root loggers, which %s", m.file, m.roots, m.t.twoRoots)
	}
	if s.sel == selLevel {
		return m.level(s.key)
	}
	if err := m.rootUnset(); err != nil {
		return nil, "", err
	}
	if err := m.clash(); err != nil {
		return nil, "", err
	}
	if s.sel == selAppenders {
		return m.attached(s.key)
	}
	return m.fileOf(s.key)
}

// rootUnset refuses a root whose level is a word that unsets it, which
// Logback reports, and after which it attaches none of the root's
// appenders.
func (m *logModel) rootUnset() error {
	r := m.loggers[rootName]
	if r == nil {
		return nil
	}
	for _, raw := range r.levels {
		text, lit, _ := m.t.subst(m, raw.raw, nil)
		for _, u := range m.t.unset {
			if lit && strings.EqualFold(strings.TrimSpace(text), u) {
				return m.lineError(raw.line, fmt.Errorf("the root's level is %s, which %s refuses for the root", strconv.Quote(raw.raw), m.t.name))
			}
		}
	}
	return nil
}

// addAppender adds a, a definition of the appender name.
func (m *logModel) addAppender(name string, a *logAppender) {
	m.appenders[name] = append(m.appenders[name], a)
	m.order = append(m.order, a)
}

// clash refuses two appenders on one file, of which Logback skips
// the second, attached or not, and Log4j fails on when their types
// differ; and for Logback two on one fileNamePattern.
func (m *logModel) clash() error {
	seen := map[string]*logAppender{}
	for _, a := range m.order {
		for _, t := range []*ltext{a.file, a.pattern} {
			if t == nil {
				continue
			}
			// Two texts the same file fills in the same way are one file
			// whatever errata cannot see fills in.
			text, lit, err := m.t.subst(m, t.raw, nil)
			if err != nil || !lit {
				text = "\x00" + t.raw
			}
			k := fmt.Sprintf("%t\x00%s", t == a.pattern, text)
			if b := seen[k]; b != nil && (!m.t.log4j || b.typ != a.typ) {
				return m.lineError(t.line, fmt.Errorf("the appenders %s and %s both write to %s, which %s refuses", b.name, a.name, strconv.Quote(strings.TrimPrefix(text, "\x00")), m.t.name))
			}
			seen[k] = a
		}
	}
	return nil
}

// loggerNamed is the logger key names, nil when the file sets nothing of
// it.
func (m *logModel) loggerNamed(key string) *logLogger {
	if strings.EqualFold(key, rootName) {
		key = rootName
	}
	return m.loggers[key]
}

// level is the level the file sets for the logger key. Log4j keeps a
// logger's last definition alone, so it has one level at most. Logback
// merges a logger's elements, but postpones one whose appender reference
// names an appender defined after it, so a level two elements set is
// refused.
func (m *logModel) level(key string) ([]wire.Value, string, error) {
	l := m.loggerNamed(key)
	if l == nil || len(l.levels) == 0 {
		return nil, m.noLevel(key), nil
	}
	raw := l.levels[len(l.levels)-1]
	if len(l.levels) > 1 {
		return nil, "", m.lineError(raw.line, fmt.Errorf("the logger %s takes its level from two elements, which Logback does not always apply in the file's order, and the plugin does not say which it takes", key))
	}
	text, lit, err := m.t.subst(m, raw.raw, nil)
	if err != nil {
		return nil, "", m.lineError(raw.line, err)
	}
	if !lit {
		return []wire.Value{m.value(raw.raw, raw.line, true)}, "", nil
	}
	level, err := m.levelOf(text, key)
	if err != nil || level == "" {
		return nil, m.noLevel(key), m.lineErrorOrNil(raw.line, err)
	}
	return []wire.Value{m.value(level, raw.line, false)}, "", nil
}

func (m *logModel) lineErrorOrNil(line int, err error) error {
	if err == nil {
		return nil
	}
	return m.lineError(line, err)
}

// levelOf is the level text names, in upper case; "" for a word that
// leaves a logger's level unset. A word the tool does not know is refused:
// Logback reads it as DEBUG and Log4j as ERROR, and either is a typing
// slip a rule should see.
func (m *logModel) levelOf(text, key string) (string, error) {
	t := strings.TrimSpace(text)
	for _, l := range m.t.levels {
		if strings.EqualFold(t, l) {
			return l, nil
		}
	}
	for _, u := range m.t.unset {
		if strings.EqualFold(t, u) {
			if strings.EqualFold(key, rootName) {
				return "", fmt.Errorf("the root's level is %s, which %s refuses for the root", strconv.Quote(text), m.t.name)
			}
			return "", nil
		}
	}
	return "", fmt.Errorf("the level %s is none of %s's, %s", strconv.Quote(text), m.t.name, strings.Join(m.t.levels, ", "))
}

// noLevel is why the logger key has no level of its own.
func (m *logModel) noLevel(key string) string {
	if strings.EqualFold(key, rootName) {
		return fmt.Sprintf("%s sets no level for the root logger, whose level is then %s's default, %s", m.file, m.t.name, m.t.rootDefault)
	}
	return fmt.Sprintf("%s sets no level for the logger %s, which then takes the level of the logger above it", m.file, key)
}

// attached are the appenders the file attaches to the logger key, each
// once, in order: those of its appender references that name an appender
// the file defines, as the tool attaches them.
func (m *logModel) attached(key string) ([]wire.Value, string, error) {
	out, err := m.refsOf(m.loggerNamed(key))
	switch {
	case err != nil:
		return nil, "", err
	case len(out) > 0:
		return out, "", nil
	case m.t.log4j && m.roots == 0 && strings.EqualFold(key, rootName):
		return nil, "", fmt.Errorf("%s: no Root logger, and Log4j gives the root its default console appender, which the file does not define", m.file)
	}
	return nil, fmt.Sprintf("%s attaches no appender it defines to the logger %s", m.file, key), nil
}

// refsOf are the appenders l's references name that the file defines,
// each once, in order; nil for a logger the file does not name.
func (m *logModel) refsOf(l *logLogger) ([]wire.Value, error) {
	if l == nil {
		return nil, nil
	}
	var out []wire.Value
	var seen []string
	for _, ref := range l.refs {
		name, lit, err := m.t.subst(m, ref.raw, nil)
		if err != nil || !lit {
			return nil, m.lineError(ref.line, refError(ref.raw, err))
		}
		if _, ok := m.appenders[name]; ok && !slices.Contains(seen, name) {
			seen = append(seen, name)
			out = append(out, m.value(name, ref.line, false))
		}
	}
	return out, nil
}

func refError(raw string, err error) error {
	if err != nil {
		return err
	}
	return fmt.Errorf("an appender reference, %s, that the file fills in from what errata does not see", strconv.Quote(raw))
}

// fileOf is the file the appender key writes to.
func (m *logModel) fileOf(key string) ([]wire.Value, string, error) {
	defs := m.appenders[key]
	switch {
	case len(defs) == 0:
		return nil, fmt.Sprintf("%s defines no appender named %s", m.file, key), nil
	case len(defs) > 1:
		return nil, "", m.lineError(defs[1].line, fmt.Errorf("a second appender named %s, and the plugin does not say which %s takes", key, m.t.name))
	case defs[0].file == nil:
		return nil, "", m.lineError(defs[0].line, fmt.Errorf("the appender %s %s", key, defs[0].nofil))
	}
	raw := *defs[0].file
	text, lit, err := m.t.subst(m, raw.raw, nil)
	if err != nil {
		return nil, "", m.lineError(raw.line, err)
	}
	if !lit {
		text = raw.raw
	}
	return []wire.Value{m.value(text, raw.line, !lit)}, "", nil
}

func (m *logModel) value(text string, line int, notLiteral bool) wire.Value {
	key := m.key
	return wire.Value{Text: &text, File: m.file, Line: line, Key: &key, NotLiteral: notLiteral}
}

// logbackSubst is raw with Logback's variables filled in, as
// ch.qos.logback.core.subst does: ${name} and ${name:-default}, nested in
// the name and in the default. A name the file defines once takes its
// value; any other comes from the logger context, a system property or an
// environment variable, so the text is not literal.
func logbackSubst(m *logModel, raw string, stack []string) (string, bool, error) {
	return substitute(m, raw, stack, braceEnd, false)
}

// log4jSubst is raw with Log4j's variables filled in, as its
// StrSubstitutor does: ${name} and ${name:-default}, $${ written for a
// literal ${, and ${prefix:name} for a lookup, which errata does not see.
// A name the configuration's Properties define once takes its value; any
// other is not literal.
func log4jSubst(m *logModel, raw string, stack []string) (string, bool, error) {
	return substitute(m, raw, stack, dollarEnd, true)
}

// substitute fills in raw's variables, ending each at the index end finds;
// escapes says $${ is a literal ${.
func substitute(m *logModel, raw string, stack []string, end func(string, int) int, escapes bool) (string, bool, error) {
	if len(stack) >= maxNesting {
		return raw, false, nil
	}
	var b strings.Builder
	for text := raw; ; {
		pre, inner, rest, found, ok := nextVar(text, end, escapes)
		if !ok {
			return raw, false, nil
		}
		b.WriteString(pre)
		if !found {
			return b.String(), true, nil
		}
		if err := m.spend(b.Len()); err != nil {
			return raw, false, err
		}
		v, lit, err := lookupVar(m, inner, stack)
		if err != nil || !lit {
			return raw, false, err
		}
		b.WriteString(v)
		text = rest
	}
}

// nextVar finds the next variable of text: the text before it as the tool
// writes it out, its escapes read, the variable's inner text, and what
// follows it. found is false when text holds no variable, and ok false
// when one is not closed.
func nextVar(text string, end func(string, int) int, escapes bool) (pre, inner, rest string, found, ok bool) {
	var b strings.Builder
	for {
		i := strings.Index(text, "${")
		if i < 0 {
			b.WriteString(text)
			return b.String(), "", "", false, true
		}
		if escapes && i > 0 && text[i-1] == '$' {
			b.WriteString(text[:i-1] + "${")
			text = text[i+2:]
			continue
		}
		e := end(text, i+2)
		if e < 0 {
			return "", "", "", true, false
		}
		b.WriteString(text[:i])
		return b.String(), text[i+2 : e], text[e+1:], true, true
	}
}

// lookupVar is the value of the variable inner names, before any :-
// default: its name filled in first, then the file's definition. A name
// with a : in it is a lookup the plugin does not see into.
func lookupVar(m *logModel, inner string, stack []string) (string, bool, error) {
	name, _, _ := strings.Cut(inner, ":-")
	name, lit, err := m.t.subst(m, name, stack)
	if err != nil || !lit || strings.Contains(name, ":") || name == "" {
		return "", false, err
	}
	return m.variable(name, stack)
}

// braceEnd is the } that closes a variable whose name starts at from,
// each { after it one more to close, as Logback's tokenizer counts them.
func braceEnd(text string, from int) int { return placeholderEnd(text, from) }

// dollarEnd is the } that closes a variable whose name starts at from,
// each ${ after it one more to close, as Log4j's StrSubstitutor counts
// them.
func dollarEnd(text string, from int) int {
	depth := 0
	for k := from; k < len(text); k++ {
		switch {
		case strings.HasPrefix(text[k:], "${"):
			depth++
			k++
		case text[k] == '}':
			if depth == 0 {
				return k
			}
			depth--
		}
	}
	return -1
}
