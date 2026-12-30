package toolconfig

import (
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/pelletier/go-toml/v2/unstable"

	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// tool is a row of the table: a tool, the names it tries in a directory,
// whether it walks up, and how it reads the setting from what it finds.
// Adding a tool is one row of tools.
type tool struct {
	name string
	// names are the files the tool tries in a directory, in its order,
	// each relative to the directory. The first that is there counts.
	names []string
	// walk is a search that goes on in the parent directory, up to the
	// root, when a directory holds none of names.
	walk    bool
	keyHelp string
	// resolve is the node the tool reads for the spec's key, or why there
	// is none, or an error.
	resolve func(l *lookup) (*node, string, error)
}

// tools is the table. Each row cites the documentation of the tool's lookup
// and the release its order was measured with, in a pod, by the tool's own
// report of the file it read: golangci-lint config path, rustfmt
// --print-config current, Clippy's warning, cargo config get, rubocop
// --show-cops, phpstan dump-parameters and PHPUnit's bootstrap.
var tools = []*tool{
	// https://golangci-lint.run/docs/configuration/file/: the working
	// directory, then each directory above it. golangci-lint 2.15.0 took
	// .json before .toml before .yaml before .yml, viper's order.
	{name: "golangci-lint", names: []string{".golangci.json", ".golangci.toml", ".golangci.yaml", ".golangci.yml"}, walk: true,
		keyHelp: "such as linters.settings.lll.line-length or run.timeout", resolve: resolveGolangci},
	// https://rust-lang.github.io/rustfmt/: the file's directory and each
	// above it. rustfmt 1.11.0 took .rustfmt.toml before rustfmt.toml and
	// read the nearest file alone.
	{name: "rustfmt", names: []string{".rustfmt.toml", "rustfmt.toml"}, walk: true,
		keyHelp: "such as max_width", resolve: resolveNearest},
	// https://doc.rust-lang.org/clippy/configuration.html: the package's
	// directory and each above it. Clippy 1.100.1 took .clippy.toml before
	// clippy.toml and warned that it ignored the other.
	{name: "clippy", names: []string{".clippy.toml", "clippy.toml"}, walk: true,
		keyHelp: "such as too-many-arguments-threshold", resolve: resolveNearest},
	// https://doc.rust-lang.org/cargo/reference/config.html: every
	// .cargo/config.toml from the working directory up, merged. Cargo
	// 1.100.1 took .cargo/config before .cargo/config.toml in a directory.
	{name: "cargo", names: []string{".cargo/config", ".cargo/config.toml"}, walk: true,
		keyHelp: "such as build.jobs or target.'cfg(unix)'.rustflags", resolve: resolveCargo},
	// https://docs.rubocop.org/rubocop/configuration.html and ConfigFinder:
	// .rubocop.yml from the working directory up to the project's root,
	// the directory of the topmost Gemfile or gems.rb, then that root's
	// .config/.rubocop.yml and .config/rubocop/config.yml. RuboCop 1.93.0.
	{name: "rubocop", names: []string{".rubocop.yml", "Gemfile", "gems.rb", ".config/.rubocop.yml", ".config/rubocop/config.yml"}, walk: true,
		keyHelp: "a cop and its parameter, such as Layout/LineLength.Max, or AllCops.TargetRubyVersion", resolve: resolveRubocop},
	// https://phpstan.org/config-reference: the working directory alone.
	// PHPStan 2.4.1 took phpstan.neon, then phpstan.neon.dist, then
	// phpstan.dist.neon.
	{name: "phpstan", names: []string{"phpstan.neon", "phpstan.neon.dist", "phpstan.dist.neon"},
		keyHelp: "a parameter, such as level or paths", resolve: resolvePHPStan},
	// https://docs.phpunit.de/en/13.5/configuration.html: the working
	// directory alone. PHPUnit 13.5.5 took phpunit.xml, then
	// phpunit.dist.xml, then phpunit.xml.dist.
	{name: "phpunit", names: []string{"phpunit.xml", "phpunit.dist.xml", "phpunit.xml.dist"},
		keyHelp: "an attribute of <phpunit>, such as bootstrap, or php.<element>.<name>, such as php.ini.memory_limit", resolve: resolvePHPUnit},
}

// toolNamed is the row for name, nil when the table has none.
func toolNamed(name string) *tool {
	i := slices.IndexFunc(tools, func(t *tool) bool { return t.name == name })
	if i < 0 {
		return nil
	}
	return tools[i]
}

// toolNames lists the tools, for a message.
func toolNames() []string {
	var out []string
	for _, t := range tools {
		out = append(out, t.name)
	}
	return out
}

// lookup is one search for a spec's setting among a request's files.
type lookup struct {
	s     spec
	files *sent.Files
	left  int // the tokens the files may still count (charge)
	limit int
}

// find is the setting s names among a request's files, as the tool would
// find it: its values, why there is none, or an error.
func (s spec) find(req wire.ExtractRequest, maxBytes int64) ([]wire.Value, string, error) {
	x, err := sent.Request(req)
	if err != nil {
		return nil, "", err
	}
	limit := tokenLimit(maxBytes)
	l := &lookup{s: s, files: x, left: limit, limit: limit}
	n, none, err := s.tool.resolve(l)
	if err != nil || none != "" {
		return nil, none, err
	}
	out, err := values(s, n)
	return out, "", err
}

// dirs are the directories the tool looks in, nearest first: dir, and for
// a tool that walks, each directory above it up to the root, ".".
func (s spec) dirs() []string {
	if !s.tool.walk {
		return []string{s.start()}
	}
	return sent.Up(s.start())
}

// in is the first of names the request holds in dir, and whether there is
// one.
func (l *lookup) in(dir string, names ...string) (wire.File, bool) {
	for _, name := range names {
		if f, ok := l.files.File(path.Join(dir, name)); ok {
			return f, true
		}
	}
	return wire.File{}, false
}

// nearest is the first file of the tool's names in the nearest directory
// that holds one, and whether there is one.
func (l *lookup) nearest() (wire.File, bool) {
	for _, d := range l.s.dirs() {
		if f, ok := l.in(d, l.s.tool.names...); ok {
			return f, true
		}
	}
	return wire.File{}, false
}

// nowhere is why there is no value when the search found no file.
func (l *lookup) nowhere(then string) string {
	t := l.s.tool
	where := "in " + l.s.where()
	if t.walk {
		where += " or a directory above it up to the root"
	}
	return fmt.Sprintf("no %s %s; %s then reads %s", strings.Join(t.names, " or "), where, t.name, then)
}

// unset is why there is no value when the file the tool reads leaves the
// key out.
func (l *lookup) unset(file, then string) string {
	return fmt.Sprintf("%s, which %s reads, does not set %s; %s then takes %s", file, l.s.tool.name, l.s.key, l.s.tool.name, then)
}

// read parses f with parse, after charging its tokens, and stamps every
// node with its path; an error names the file.
func (l *lookup) read(f wire.File, parse func(data []byte, budget int) (*node, error)) (*node, error) {
	if err := l.charge(f); err != nil {
		return nil, err
	}
	n, err := parse(f.Data, l.left)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path.Clean(f.Path), err)
	}
	n.stamp(path.Clean(f.Path))
	return n, nil
}

// resolveNearest reads the key from the nearest TOML file of the tool's
// names, as rustfmt and Clippy read their configuration: that file alone.
func resolveNearest(l *lookup) (*node, string, error) {
	f, ok := l.nearest()
	if !ok {
		return nil, l.nowhere("the user's configuration directory, or its defaults"), nil
	}
	root, err := l.read(f, parseTOMLBudget)
	if err != nil {
		return nil, "", err
	}
	if n := root.at(l.s.path...); n != nil {
		return n, "", nil
	}
	return nil, l.unset(path.Clean(f.Path), "its default"), nil
}

// parseTOMLBudget is parseTOML for read, which charges TOML's tokens before.
func parseTOMLBudget(data []byte, _ int) (*node, error) { return parseTOML(data) }

// resolveCargo merges every .cargo/config of the directories from the root
// down to dir, as Cargo does: a nearer file's number, string or boolean
// wins, tables merge, and arrays join, the farther file's items first. In
// each directory .cargo/config comes before .cargo/config.toml, which Cargo
// then passes over with a warning. A file with include, which loads
// another file, is refused, and so is a key two files give an array or a
// table and a value of another shape, which Cargo fails to merge, a file
// that holds a float, a date or a time anywhere (cargoUnloadable), and a
// list for the key with an item that is not a string (cargoStrings).
func resolveCargo(l *lookup) (*node, string, error) {
	var merged *node
	var found []string
	dirs := l.s.dirs()
	for i := len(dirs) - 1; i >= 0; i-- {
		f, ok := l.in(dirs[i], l.s.tool.names...)
		if !ok {
			continue
		}
		root, err := l.read(f, parseTOMLBudget)
		if err != nil {
			return nil, "", err
		}
		if inc := root.field["include"]; inc != nil {
			return nil, "", fmt.Errorf("%s: line %d: include loads another file, which errata does not follow", root.file, inc.line)
		}
		if bad, key := cargoUnloadable(root, ""); bad != nil {
			return nil, "", fmt.Errorf("%s: line %d: %s is a %s, a TOML type Cargo does not load, so it reads no configuration at all", root.file, bad.line, key, cargoKindName(bad.kind))
		}
		found = append(found, root.file)
		if merged, err = cargoMerge(merged, root, ""); err != nil {
			return nil, "", err
		}
	}
	if merged == nil {
		return nil, l.nowhere("$CARGO_HOME/config.toml, the environment, or its defaults"), nil
	}
	if n := merged.at(l.s.path...); n != nil {
		return n, "", cargoStrings(n, l.s.key)
	}
	return nil, fmt.Sprintf("none of %s sets %s; Cargo then reads $CARGO_HOME/config.toml, the environment, or its default", strings.Join(found, ", "), l.s.key), nil
}

// cargoUnloadable is the first value below n, in the file's order, of a
// type Cargo's configuration does not hold, a float, a date or a time, and
// its key; nil when there is none. Cargo 1.101.0 failed "unsupported TOML
// configuration type `datetime`" for d = 1979-05-27 under a table no
// command reads, and loaded no configuration.
func cargoUnloadable(n *node, key string) (*node, string) {
	if slices.Contains(cargoUnloadableKinds, n.kind) {
		return n, key
	}
	for i, item := range n.items {
		if bad, k := cargoUnloadable(item, fmt.Sprintf("%s[%d]", key, i)); bad != nil {
			return bad, k
		}
	}
	for _, k := range n.keys {
		sub := k
		if key != "" {
			sub = key + "." + k
		}
		if bad, at := cargoUnloadable(n.field[k], sub); bad != nil {
			return bad, at
		}
	}
	return nil, ""
}

// cargoUnloadableKinds are the TOML types Cargo's configuration does not
// hold.
var cargoUnloadableKinds = []unstable.Kind{unstable.Float, unstable.LocalDate, unstable.LocalTime, unstable.LocalDateTime, unstable.DateTime}

// cargoKindName names a kind cargoUnloadable finds, as Cargo does.
func cargoKindName(k unstable.Kind) string {
	if k == unstable.Float {
		return "float"
	}
	return "date or time"
}

// cargoStrings refuses a list of the key's that holds an item other than a
// string. Cargo loads such a list, but a command that reads the key fails:
// cargo build stopped on rustflags = ["-Ca", 1] with "expected string, but
// found a integer".
func cargoStrings(n *node, key string) error {
	for _, item := range n.items {
		if item.kind != unstable.String {
			return fmt.Errorf("%s: line %d: %s holds an item that is not a string, which Cargo refuses when it reads the key", item.file, item.line, key)
		}
	}
	return nil
}

// cargoMerge is over merged onto base as Cargo's ConfigValue::merge
// merges two files: arrays join, the farther items first, tables merge key
// by key, and a nearer string, number or boolean replaces any of these. An
// array or a table against a value of another shape is refused, naming the
// key and both files: Cargo 1.100.1 failed with "failed to merge key
// 'build' between m/.cargo/config.toml and .cargo/config.toml" for
// rustflags = ["-Ctop"] above and rustflags = "-Cmid" below, and loaded no
// configuration at all.
func cargoMerge(base, over *node, key string) (*node, error) {
	switch {
	case base == nil:
		return over, nil
	case base.shape != over.shape && (base.shape != scalar || over.shape != scalar):
		return nil, fmt.Errorf("%s: line %d: %s is %s here and %s in %s, which Cargo fails to merge", over.file, over.line, key, shapeName(over), shapeName(base), base.file)
	case base.shape == list:
		return merge(base, over, listsJoin), nil
	case base.shape == table:
		return cargoTables(base, over, key)
	}
	return over, nil
}

// cargoTables is cargoMerge of two tables, key by key.
func cargoTables(base, over *node, key string) (*node, error) {
	out := newTable(over.line)
	out.file = over.file
	for _, k := range base.keys {
		out.set(k, base.field[k])
	}
	for _, k := range over.keys {
		sub := k
		if key != "" {
			sub = key + "." + k
		}
		v, err := cargoMerge(out.field[k], over.field[k], sub)
		if err != nil {
			return nil, err
		}
		out.set(k, v)
	}
	return out, nil
}

// shapeName names n's shape in a message.
func shapeName(n *node) string {
	switch n.shape {
	case list:
		return "an array"
	case table:
		return "a table"
	case scalar:
	}
	return "a value"
}

// values are the values of n for the key of s: a scalar's text, or each
// item of a list. A table, and a list that holds one, are refused, since a
// rule compares settings, not tables.
func values(s spec, n *node) ([]wire.Value, error) {
	switch n.shape {
	case scalar:
		return []wire.Value{value(n)}, nil
	case list:
		out := make([]wire.Value, 0, len(n.items))
		for _, item := range n.items {
			if item.shape != scalar {
				return nil, fmt.Errorf("%s: line %d: %s holds a list or a table, not a setting; name a key inside it", item.file, item.line, s.key)
			}
			out = append(out, value(item))
		}
		return out, nil
	default:
		return nil, fmt.Errorf("%s: line %d: %s is a table, not a setting; name a key inside it", n.file, n.line, s.key)
	}
}

// value is the wire value of scalar n.
func value(n *node) wire.Value {
	text := n.text
	return wire.Value{Text: &text, File: n.file, Line: n.line, NotLiteral: n.computed}
}

// quoted is s quoted for a message.
func quoted(s string) string { return strconv.Quote(s) }
