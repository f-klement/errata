package audit

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
)

// extractor is a built audit extractor: the file it reads, or the files a
// files: key names, and what it returns.
type extractor struct {
	core.Source
	files  core.Files
	limit  int64
	rules  string
	option string
	record bool
	// valueLimit is the most values the extractor returns, 0 for
	// core.MaxValues: a test lowers it to witness the bound.
	valueLimit int
}

// ExtractWith is Extract: the extractor reads no other extractor's values.
func (x extractor) ExtractWith(ctx context.Context, root string, _ map[string][]check.Value) ([]check.Value, error) {
	return x.Extract(ctx, root)
}

// Extract reads the file, or the files merged in augenrules' order, under
// root, loads their lines as auditctl does, and returns what the spec
// selects.
func (x extractor) Extract(ctx context.Context, root string) ([]check.Value, error) {
	r, err := core.OpenReader(ctx, root)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	names, merged, err := x.names(core.NewTracked(ctx, root))
	if err != nil {
		return nil, err
	}
	l := &loader{x: &x, reader: r, left: x.limit, meter: core.NewMeter(len(x.rules + x.option))}
	lines, err := l.lines(names, merged)
	if err != nil {
		return nil, err
	}
	s := newState(l.meter)
	for _, ln := range lines {
		if err := s.load(ln); err != nil {
			return nil, l.fail(err)
		}
	}
	return x.values(s)
}

// names are the files the spec names, and whether augenrules merges them:
// the file of file:, merged when it is in a directory named rules.d; or
// the files of files:, of which augenrules reads the .rules files whose
// name does not start with a ., in its order.
func (x extractor) names(tracked *core.Tracked) ([]string, bool, error) {
	if x.File != "" {
		return []string{x.File}, path.Base(path.Dir(x.File)) == "rules.d", checkName(x.File)
	}
	named, err := tracked.List(x.files)
	if err != nil {
		return nil, true, err
	}
	var files []string
	for _, n := range named {
		base := path.Base(n.File)
		if strings.HasSuffix(base, ".rules") && !strings.HasPrefix(base, ".") {
			files = append(files, n.File)
		}
	}
	return files, true, checkSet(files)
}

// checkName refuses a template file, which errata does not read as audit
// rules.
func checkName(file string) error {
	if core.IsTemplate(path.Base(file)) {
		return fmt.Errorf("%s: errata does not read a template as audit rules; name the file it renders", file)
	}
	return nil
}

// checkSet refuses files of more than one directory, which augenrules
// never merges, and a name with white space or a glob's character, which
// augenrules up to 4.1 splits or expands where 4.2 reads it whole. It
// sorts files in augenrules' order.
func checkSet(files []string) error {
	for _, f := range files {
		if path.Dir(f) != path.Dir(files[0]) {
			return fmt.Errorf("%s and %s are in two directories, and augenrules merges the files of one; write an extractor for each", files[0], f)
		}
		if strings.ContainsAny(path.Base(f), " \t\n*?[") {
			return fmt.Errorf("%s: augenrules up to 4.1 splits a name at white space and expands a glob in it, where 4.2 reads it whole, so errata cannot tell what the host reads; rename the file", f)
		}
	}
	slices.SortStableFunc(files, func(a, b string) int { return versionOrder(path.Base(a), path.Base(b)) })
	return nil
}

// versionOrder is the order of the names a and b in augenrules' sort -V
// (ls -v up to 4.1): gnulib's filevercmp, then byte order for two names
// it finds equal, as ls -v orders them, and sort -V in the C locale.
func versionOrder(a, b string) int {
	if c := filevercmp(a, b); c != 0 {
		return c
	}
	return strings.Compare(a, b)
}

// loader reads the files of one extraction.
type loader struct {
	x      *extractor
	reader *core.Reader
	left   int64 // the bytes the files still to read may hold
	meter  *core.Meter
}

// lines are the lines auditctl reads from files: the lines of each, or
// with merged the lines augenrules writes for them. A file that does not
// end in a LF, which cat joins to the next file's first line, is refused
// when a file follows it.
func (l *loader) lines(files []string, merged bool) ([]line, error) {
	var all []line
	for i, f := range files {
		if err := checkName(f); err != nil {
			return nil, err
		}
		data, err := l.load(f)
		if err != nil {
			return nil, err
		}
		if merged && i+1 < len(files) && unended(data) {
			return nil, fmt.Errorf("%s does not end in a line end, so augenrules' cat joins its last line to the first line of %s; end the file with a line end", f, files[i+1])
		}
		ls, err := splitLines(f, data, merged, l.meter)
		if err != nil {
			return nil, l.fail(err)
		}
		all = append(all, ls...)
	}
	if !merged {
		return all, nil
	}
	return merge(all)
}

// unended reports data that holds a line and does not end in a LF.
func unended(data []byte) bool {
	return len(data) > 0 && !bytes.HasSuffix(data, []byte("\n"))
}

// load reads file to the bytes the files before it left, and adds its
// bytes' budget to the meter.
func (l *loader) load(file string) ([]byte, error) {
	data, err := l.reader.Read(core.Source{File: file, Limit: l.left})
	switch {
	case errors.Is(err, core.ErrTooLarge) && l.left < l.x.limit:
		return nil, fmt.Errorf("%w; the files the extractor reads hold at most max_bytes, %d, in all", err, l.x.limit)
	case err != nil:
		return nil, err
	}
	l.left -= int64(len(data))
	l.meter.Budget += core.WorkPerByte * int64(len(data))
	return data, nil
}

// fail is err, or for a read past its work budget the refusal that says
// so.
func (l *loader) fail(err error) error {
	if errors.Is(err, core.ErrWork) {
		return fmt.Errorf("reading the audit rules takes more than %d units of work for each byte of them, the limit; narrow the spec", core.WorkPerByte)
	}
	return err
}

// state is what the lines load so far: the rules of each list in the
// order the kernel holds them, the settings, and the line of a -e 2 that
// locks them.
type state struct {
	meter    *core.Meter
	order    []string           // the lists, in the order the lines first name each
	front    map[string][]*rule // the -A rules of each list, the last first once reversed
	back     map[string][]*rule // the -a rules and watches of each list, in order
	live     map[string]*rule   // each rule the kernel holds, by its identity
	settings map[string]setting
	locked   *check.Location
}

// newState is the state before any line.
func newState(m *core.Meter) *state {
	return &state{meter: m, front: map[string][]*rule{}, back: map[string][]*rule{}, live: map[string]*rule{}, settings: map[string]setting{}}
}

// load loads the line ln, as auditctl loads it and the kernel takes it.
func (s *state) load(ln line) error {
	words := tokens(ln.text)
	if words == nil {
		return nil
	}
	if s.locked != nil {
		return lineErr(ln.at, "the kernel refuses every change after the -e 2 at %s:%d, which locks the rules until a reboot, and auditctl stops there", s.locked.File, s.locked.Line)
	}
	c, err := parseLine(words, ln.at)
	if err != nil || c == nil {
		return err
	}
	for _, st := range c.settings {
		if s.locked != nil {
			return lineErr(ln.at, "the kernel refuses %s after the -e 2 before it on the line, and auditctl stops there", dashed(st.name))
		}
		s.settings[st.name] = st
		if st.name == "e" && st.value == "2" {
			s.locked = &ln.at
		}
	}
	return s.change(c, ln.at)
}

// change applies the rules c adds or deletes.
func (s *state) change(c *command, at check.Location) error {
	switch {
	case c.deleteAll:
		s.clear()
	case c.deleteKey != "":
		return s.deleteKey(c.deleteKey)
	case c.rule != nil && c.remove:
		return s.remove(c.rule, at)
	case c.rule != nil:
		return s.add(c.rule, at)
	}
	return nil
}

// clear deletes every rule.
func (s *state) clear() {
	for _, r := range s.live {
		r.dead = true
	}
	clear(s.live)
}

// deleteKey deletes each rule whose keys, joined, hold k, as -D -k does.
func (s *state) deleteKey(k string) error {
	for id, r := range s.live {
		if err := s.meter.Charge(len(id)); err != nil {
			return err
		}
		if strings.Contains(strings.Join(r.keys, keySep), k) {
			r.dead = true
			delete(s.live, id)
		}
	}
	return nil
}

// add adds r, which the kernel refuses when it holds the same rule.
func (s *state) add(r *rule, at check.Location) error {
	id := r.identity()
	if had, ok := s.live[id]; ok {
		return lineErr(at, "the kernel refuses the rule, which it holds already from %s:%d (Rule exists), and auditctl stops there", had.at.File, had.at.Line)
	}
	s.live[id] = r
	if _, seen := s.front[r.list]; !seen {
		s.order = append(s.order, r.list)
		s.front[r.list] = nil
	}
	if r.prepend {
		s.front[r.list] = append(s.front[r.list], r)
	} else {
		s.back[r.list] = append(s.back[r.list], r)
	}
	return nil
}

// remove deletes the rule r names, which the kernel refuses when it holds
// none.
func (s *state) remove(r *rule, at check.Location) error {
	id := r.identity()
	had, ok := s.live[id]
	if !ok {
		return lineErr(at, "the kernel holds no such rule to delete, so it refuses the line, and auditctl stops there")
	}
	had.dead = true
	delete(s.live, id)
	return nil
}

// identity is what tells r from another rule: its list and action, a
// watch's path and permissions, or a rule's fields and its syscalls as a
// set, and its keys. errata compares each as written, and the kernel by
// value, so it may tell apart two rules the kernel holds as one.
func (r *rule) identity() string {
	syscalls := slices.Clone(r.syscalls)
	slices.Sort(syscalls)
	parts := []string{r.list, r.action, strconv.FormatBool(r.watch), r.path, r.perms, strings.Join(r.fields, "\x00"), strings.Join(slices.Compact(syscalls), ","), strings.Join(r.keys, keySep)}
	return strings.Join(parts, "\x02")
}

// rules are the rules the kernel holds once every line is loaded: list by
// list, in the order the lines first name each, and in each list the -A
// rules, the last first, then the -a rules and the watches in order.
func (s *state) rules() []*rule {
	var out []*rule
	for _, l := range s.order {
		front := s.front[l]
		for i := len(front) - 1; i >= 0; i-- {
			out = appendLive(out, front[i])
		}
		for _, r := range s.back[l] {
			out = appendLive(out, r)
		}
	}
	return out
}

// appendLive is out with r, unless a line deleted it.
func appendLive(out []*rule, r *rule) []*rule {
	if r.dead {
		return out
	}
	return append(out, r)
}

// maxValues is the most values the extractor returns.
func (x extractor) maxValues() int {
	if x.valueLimit == 0 {
		return core.MaxValues
	}
	return x.valueLimit
}

// values are the values of what s holds that the spec selects: the value
// an option is left at, at its line, or each watch's path or record, or
// each syscall rule's record, at the rule's line.
func (x extractor) values(s *state) ([]check.Value, error) {
	if x.option != "" {
		st, ok := s.settings[x.option]
		if !ok {
			return nil, nil
		}
		return []check.Value{{Text: st.value, At: st.at, Key: dashed(st.name), HasKey: true}}, nil
	}
	var out []check.Value
	nodes := 0
	for _, r := range s.rules() {
		if r.watch != (x.rules == "watch") {
			continue
		}
		v := x.value(r)
		n, _ := v.Size()
		if nodes += n; nodes > x.maxValues() {
			return nil, core.TooManyValues(r.at.File)
		}
		out = append(out, v)
	}
	return out, nil
}

// value is the value of the rule r: a watch's path, or its record.
func (x extractor) value(r *rule) check.Value {
	if !x.record {
		return check.Value{Text: r.path, At: r.at}
	}
	rec := r.record()
	return check.Value{Text: rec.Show(check.ShownBytes), At: r.at, Data: rec}
}

// record is r as a record of WatchFields or of SyscallFields, every node
// at the rule's line.
func (r *rule) record() *check.Data {
	scalar := func(s string) *check.Data { return &check.Data{Text: s, At: r.at} }
	list := func(items []string) *check.Data {
		d := &check.Data{Kind: check.DataList, At: r.at}
		for _, it := range items {
			d.Items = append(d.Items, scalar(it))
		}
		return d
	}
	if r.watch {
		return &check.Data{Kind: check.DataMap, At: r.at, Keys: WatchFields, Items: []*check.Data{list(r.keys), scalar(r.path), scalar(r.perms)}}
	}
	return &check.Data{Kind: check.DataMap, At: r.at, Keys: SyscallFields, Items: []*check.Data{scalar(r.action), list(r.fields), list(r.keys), scalar(r.list), list(r.syscalls)}}
}
