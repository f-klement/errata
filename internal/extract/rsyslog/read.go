package rsyslog

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
)

// extractor is a built rsyslog extractor: the file it reads, or the files
// a files: key names, and what it returns.
type extractor struct {
	core.Source
	files  core.Files
	limit  int64
	kind   string // action, input or module
	module string
	param  string
	record bool
	// valueLimit is the most values the extractor returns, 0 for
	// core.MaxValues: a test lowers it to witness the bound.
	valueLimit int
}

// ExtractWith is Extract: the extractor reads no other extractor's values.
func (x extractor) ExtractWith(ctx context.Context, root string, _ map[string][]check.Value) ([]check.Value, error) {
	return x.Extract(ctx, root)
}

// Extract reads the config under root as rsyslogd reads it, its includes
// in place, and returns what the spec selects.
func (x extractor) Extract(ctx context.Context, root string) ([]check.Value, error) {
	r, err := core.OpenReader(ctx, root)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	l := &loader{x: &x, reader: r, tracked: core.NewTracked(ctx, root), left: x.limit, meter: core.NewMeter(len(x.module + x.param))}
	starts, err := l.starts()
	if err != nil {
		return nil, err
	}
	conf := newConfig()
	for _, f := range starts {
		if err := l.readConfig(conf, f); err != nil {
			return nil, err
		}
	}
	if err := conf.check(); err != nil {
		return nil, fmt.Errorf("%s: %w", starts[0], err)
	}
	return x.values(conf, l.meter)
}

// loader reads the files of one extraction.
type loader struct {
	x       *extractor
	reader  *core.Reader
	tracked *core.Tracked
	left    int64 // the bytes the files still to read may hold
	meter   *core.Meter
	files   int // the files read
	// etc is the directory of the repository that stands for /etc, for the
	// file being read and those it includes.
	etc    string
	listed []string // the files git tracks below etc, once listed
	lx     *lexer
}

// starts are the files errata reads as rsyslogd's config, in order: the
// file of file:, or of files: the one named rsyslog.conf, or else every
// file of the set in the order glob sorts them.
func (l *loader) starts() ([]string, error) {
	if l.x.File != "" {
		return []string{l.x.File}, nil
	}
	named, err := l.tracked.List(l.x.files)
	if err != nil {
		return nil, err
	}
	var files, main []string
	for _, n := range named {
		files = append(files, n.File)
		if path.Base(n.File) == "rsyslog.conf" {
			main = append(main, n.File)
		}
	}
	switch {
	case len(main) > 1:
		return nil, fmt.Errorf("%s and %s are both rsyslog.conf; write an extractor for each config", main[0], main[1])
	case len(main) == 1:
		return main, nil
	}
	slices.Sort(files)
	return files, nil
}

// etcOf is the directory that stands for /etc, for a config file the spec
// names: the directory above an rsyslog.d it is in, or its own directory,
// which holds the file standing for /etc/rsyslog.conf.
func etcOf(file string) string {
	dir := path.Dir(file)
	if path.Base(dir) == "rsyslog.d" {
		return path.Dir(dir)
	}
	return dir
}

// readConfig reads one start file and the files it includes as one run
// of rsyslogd's parser.
func (l *loader) readConfig(conf *config, file string) error {
	l.etc, l.listed = etcOf(file), nil
	l.lx = &lexer{meter: l.meter.Charge}
	p := &parser{lx: l.lx, conf: conf}
	l.lx.onDirective = func(text string, line int) error { return ownLine(l.directive(p, text, line)) }
	l.lx.onInclude = func(pattern string, line int) error { return ownLine(l.include(pattern, false, line)) }
	p.include = l.include
	if err := l.push(file); err != nil {
		return err
	}
	return l.fail(p.run())
}

// fail names the file the lexer was reading in err, unless err names one.
func (l *loader) fail(err error) error {
	var named namedError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &named):
		return err
	case errors.Is(err, core.ErrWork):
		return namedError{fmt.Errorf("reading the files takes more than %d units of work for each byte of them, the limit; narrow the spec", core.WorkPerByte)}
	}
	if len(l.lx.stack) > 0 {
		return namedError{fmt.Errorf("%s: %w", l.lx.file(), err)}
	}
	return namedError{err}
}

// namedError is an error that names its file already.
type namedError struct{ error }

func (e namedError) Unwrap() error { return e.error }

// push reads file and makes it the buffer the lexer reads next. A file
// already being read, which rsyslogd refuses to include again, a template
// and a file past the limits are refused.
func (l *loader) push(file string) error {
	for _, f := range l.lx.stack {
		if f.b.file == file {
			return fmt.Errorf("includes %s, which is already being read, and rsyslogd refuses that", file)
		}
	}
	if core.IsTemplate(path.Base(file)) {
		return namedError{fmt.Errorf("%s: errata does not read a template as an rsyslog config; name the file it renders", file)}
	}
	if l.files++; l.files > core.MaxFiles {
		return namedError{fmt.Errorf("%s: the config and the files it includes are more than %d, the limit", file, core.MaxFiles)}
	}
	data, err := l.reader.Read(core.Source{File: file, Limit: l.left})
	switch {
	case errors.Is(err, core.ErrTooLarge) && l.left < l.x.limit:
		return namedError{fmt.Errorf("%w; the files the extractor reads hold at most max_bytes, %d, in all", err, l.x.limit)}
	case err != nil:
		return namedError{err}
	}
	l.left -= int64(len(data))
	l.meter.Budget += core.WorkPerByte * int64(len(data))
	b, err := preprocess(file, data)
	if err != nil {
		return namedError{fmt.Errorf("%s: %w", file, err)}
	}
	l.lx.push(b)
	return nil
}

// directive handles a $ line other than $IncludeConfig and $RuleSet, as
// cfsysline (runtime/conf.c) does: its name, up to white space, must be
// one rsyslogd's core or a module loaded before it registers, and its
// argument is read as the directive's handler reads it.
func (l *loader) directive(p *parser, text string, line int) error {
	written, raw := upTo(strings.TrimLeft(text, " \t")[1:], spaces)
	name := strings.ToLower(written)
	if err := p.conf.knownDirective(name); err != nil {
		return fmt.Errorf("line %d: %w", line, err)
	}
	return l.directiveArgs(p, name, written, raw, line)
}

// directiveArgs reads the argument raw of the directive name: $ModLoad
// loads a module, $template defines a template, $ResetConfigVariables
// is refused, and the argument of any other
// directive whose handler errata knows is read as that handler reads it,
// its value kept for what it sets. The argument of a directive of a
// handler of its own is not judged.
func (l *loader) directiveArgs(p *parser, name, written, raw string, line int) error {
	args := strings.TrimLeftFunc(raw, spaceRune)
	switch name {
	case "modload":
		return l.modLoad(p, strings.Fields(args), line)
	case "template":
		return p.conf.legacyTemplate(args, line)
	case "ruleset":
		return fmt.Errorf("line %d: errata reads $RuleSet followed by a space, as rsyslogd's lexer takes it", line)
	case "resetconfigvariables":
		return fmt.Errorf("line %d: $%s drops every template defined before it, the built-in ones too, and rsyslogd's global settings, so that rsyslogd refuses each action after it that names no template defined after it; errata does not read it", line, written)
	}
	h := directiveTypes[name]
	if h == hCustom {
		return nil
	}
	v, err := readArg(h, raw)
	if c := setterChecks[name]; err == nil && c != nil {
		err = c(v)
	}
	if err != nil {
		return fmt.Errorf("line %d: $%s %w", line, written, err)
	}
	return p.conf.directiveValue(name, written, &nv{vals: []string{v}, line: line, file: l.lx.file()})
}

// modLoad loads the one module $ModLoad names, its fields f, a trailing
// .so dropped, as rsyslogd's module loader drops it.
func (l *loader) modLoad(p *parser, f []string, line int) error {
	if len(f) == 0 || len(f) > 1 && !strings.HasPrefix(f[1], "#") {
		return fmt.Errorf("line %d: $ModLoad names one module", line)
	}
	return p.load(strings.TrimSuffix(f[0], ".so"), nil, l.lx.file(), line)
}

// include reads, in place, the files pattern names, as cnfDoInclude does:
// a directory's files, a glob's matches in byte order, each directory among
// them read for its files in turn. A path errata cannot place in the
// repository is refused, and so is a file the repository does not hold,
// which the host may hold.
func (l *loader) include(pattern string, _ bool, line int) error {
	p, err := l.mapPath(pattern)
	if err != nil {
		return fmt.Errorf("line %d: %w", line, err)
	}
	if !hasGlob(p) {
		if l.isDir(p) {
			p += "*"
		} else if !slices.Contains(l.list(), p) {
			return fmt.Errorf("line %d: includes %s, which the repository does not hold; the host may hold it, and what it loads is not in the repository", line, core.Quote(pattern))
		}
	}
	matches := l.glob(p)
	// The lexer reads the buffer pushed last first, so the files go on the
	// stack last first, as cnfDoInclude submits them.
	for i := len(matches) - 1; i >= 0; i-- {
		if err := l.pushMatch(matches[i]); err != nil {
			return err
		}
	}
	return nil
}

// pushMatch pushes one match of an include: a file, or a directory's
// files, whose own order the stack keeps.
func (l *loader) pushMatch(m string) error {
	if !strings.HasSuffix(m, "/") {
		return l.push(m)
	}
	files := l.glob(m + "*")
	for i := len(files) - 1; i >= 0; i-- {
		if err := l.pushMatch(files[i]); err != nil {
			return err
		}
	}
	return nil
}

// mapPath is where in the repository an include's path is: one under
// /etc below the directory that stands for it. A relative path, which
// rsyslogd reads from its working directory, a path elsewhere, one that
// climbs out, and one with a bracket or a backslash, which glob reads in
// ways errata does not, are refused.
func (l *loader) mapPath(p string) (string, error) {
	rest, ok := strings.CutPrefix(p, "/etc/")
	switch {
	case !ok:
		return "", fmt.Errorf("includes %s, which errata cannot place in the repository; only a path under /etc is read, below %s", core.Quote(p), core.Quote(l.etc))
	case strings.ContainsAny(rest, `[\`):
		return "", fmt.Errorf("includes %s, whose bracket or backslash glob reads in ways errata does not", core.Quote(p))
	}
	for _, seg := range strings.Split(rest, "/") {
		if seg == ".." || seg == "." {
			return "", fmt.Errorf("includes %s, which climbs through a . or .. segment", core.Quote(p))
		}
	}
	return path.Join(l.etc, rest) + map[bool]string{true: "/", false: ""}[strings.HasSuffix(rest, "/") && rest != ""], nil
}

// hasGlob reports a path glob expands.
func hasGlob(p string) bool { return strings.ContainsAny(p, "*?") }

// list is the files git tracks below the directory that stands for /etc.
func (l *loader) list() []string {
	if l.listed != nil {
		return l.listed
	}
	l.listed = []string{}
	f, err := core.CheckFiles(Kind.Key, []string{path.Join(l.etc, "**")}, 0)
	if err != nil {
		return l.listed
	}
	named, err := l.tracked.List(f)
	if err != nil {
		return l.listed
	}
	for _, n := range named {
		l.listed = append(l.listed, n.File)
	}
	return l.listed
}

// isDir reports whether p, which may end in /, is a directory that holds a
// file git tracks.
func (l *loader) isDir(p string) bool {
	d := strings.TrimSuffix(p, "/") + "/"
	return slices.ContainsFunc(l.list(), func(f string) bool { return strings.HasPrefix(f, d) })
}

// glob is what glob(3) with GLOB_MARK returns for the pattern p over the
// tracked files: the files and directories whose every name matches its
// segment, a * or ? matching no leading dot, each directory ending in /,
// sorted in byte order as glob sorts in the C locale.
func (l *loader) glob(p string) []string {
	segs := strings.Split(p, "/")
	if segs[len(segs)-1] == "" {
		segs = segs[:len(segs)-1]
	}
	seen := map[string]bool{}
	var out []string
	for _, f := range l.list() {
		names := strings.Split(f, "/")
		if len(names) < len(segs) || !segsMatch(segs, names[:len(segs)]) {
			continue
		}
		m := strings.Join(names[:len(segs)], "/")
		if len(names) > len(segs) {
			m += "/"
		}
		if !seen[m] {
			seen[m] = true
			out = append(out, m)
		}
	}
	slices.Sort(out)
	return out
}

// segsMatch reports whether each name matches its segment as glob(3)
// matches it.
func segsMatch(segs, names []string) bool {
	for i, s := range segs {
		if ok, _ := path.Match(s, names[i]); !ok || strings.HasPrefix(names[i], ".") && !strings.HasPrefix(s, ".") {
			return false
		}
	}
	return true
}

// found is one action, input or module the config loads, with what it
// runs under.
type found struct {
	params    []*nv
	defaults  []*nv
	file      string
	line      int
	condition string
}

// values are what the spec selects in conf.
func (x extractor) values(conf *config, m *core.Meter) ([]check.Value, error) {
	list, err := x.found(conf, m)
	if err != nil {
		return nil, err
	}
	var out []check.Value
	for _, f := range list {
		vs := x.valuesOf(f)
		if len(out)+len(vs) > x.maxValues() {
			return nil, core.TooManyValues(f.file)
		}
		if err := m.Charge(len(vs)); err != nil {
			return nil, err
		}
		out = append(out, vs...)
	}
	return out, nil
}

// found are the actions, inputs or modules of the spec's module in conf.
func (x extractor) found(conf *config, m *core.Meter) ([]found, error) {
	switch x.kind {
	case "action":
		list, err := x.actions(conf, m.Charge)
		if err != nil {
			return nil, fmt.Errorf("reading the actions' conditions takes more than %d units of work for each byte of the files, the limit; narrow the spec: %w", core.WorkPerByte, err)
		}
		return list, nil
	case "input":
		return x.objects(conf.inputs), nil
	default:
		return x.objects(conf.modules), nil
	}
}

// objects are the objects of the spec's module among objs.
func (x extractor) objects(objs []*object) []found {
	var list []found
	for _, o := range objs {
		if o.typ == x.module {
			list = append(list, found{params: o.params, file: o.file, line: o.line})
		}
	}
	return list
}

// maxValues is the most values the extractor returns.
func (x extractor) maxValues() int {
	if x.valueLimit == 0 {
		return core.MaxValues
	}
	return x.valueLimit
}

// valuesOf are the values of one action, input or module: the values of
// the spec's parameter, or its record.
func (x extractor) valuesOf(f found) []check.Value {
	if x.record {
		return []check.Value{x.recordOf(f)}
	}
	var out []check.Value
	for _, v := range f.params {
		if strings.ToLower(v.name) != x.param {
			continue
		}
		for _, e := range v.vals {
			out = append(out, check.Value{Text: e, At: f.at(v), Condition: f.condition, NotLiteral: v.computed})
		}
		return out
	}
	for _, v := range f.defaults {
		if v.name == x.param {
			out = append(out, check.Value{Text: v.vals[0], At: f.at(v), Condition: f.condition, NotLiteral: v.computed})
		}
	}
	return out
}

// at is where v, a parameter of f, is written: its own file, a $
// directive's, or f's.
func (f found) at(v *nv) check.Location {
	return check.Location{File: cmp.Or(v.file, f.file), Line: v.line}
}

// recordOf is the record of one action, input or module: its parameters
// by name in lower case, an array's a list and the defaults a module sets
// added, and for an action its condition.
func (x extractor) recordOf(f found) check.Value {
	at := check.Location{File: f.file, Line: f.line}
	params := &check.Data{Kind: check.DataMap, At: at}
	computed := false
	add := func(v *nv) {
		n := strings.ToLower(v.name)
		vat := f.at(v)
		d := &check.Data{Text: v.vals[0], At: vat}
		if v.array || x.arrayParam(n) {
			d = &check.Data{Kind: check.DataList, At: vat}
			for _, e := range v.vals {
				d.Items = append(d.Items, &check.Data{Text: e, At: vat})
			}
		}
		params.Keys = append(params.Keys, n)
		params.Items = append(params.Items, d)
		computed = computed || v.computed
	}
	for _, v := range f.params {
		add(v)
	}
	for _, v := range f.defaults {
		if !slices.Contains(params.Keys, v.name) {
			add(v)
		}
	}
	d := &check.Data{Kind: check.DataMap, At: at, Keys: []string{"params"}, Items: []*check.Data{params}}
	if x.kind == "action" {
		d.Keys = []string{"condition", "params"}
		d.Items = []*check.Data{{Text: f.condition, At: at}, params}
	}
	return check.Value{Text: d.Show(check.ShownBytes), At: at, Data: d, Condition: f.condition, NotLiteral: computed}
}

// arrayParam reports a parameter the spec's objects take as an array,
// which a record gives as a list however it is written.
func (x extractor) arrayParam(n string) bool {
	m := modules[x.module]
	table := m.inst
	if x.kind == "module" {
		table = m.mod
	}
	for _, d := range table {
		if d.name == n {
			return d.t == pArray
		}
	}
	return false
}
