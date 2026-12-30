package toolversion

import (
	"bytes"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
)

// treePaths are the paths each JSON or TOML file is read at for tool, by the
// file's name. They are the json and toml extractors' paths, so a rule that
// needs another member of the file reads it with one of those.
func treePaths(tool string) (map[string][]core.Path, error) {
	text := map[string][]string{
		"rust-toolchain":      {"toolchain.channel"},
		"rust-toolchain.toml": {"toolchain.channel"},
		"package.json":        {"engines['" + tool + "']", "packageManager"},
		"pyproject.toml":      {"project.requires-python", "tool.poetry.dependencies.python"},
		"Cargo.toml":          {"package.rust-version", "workspace.package.rust-version"},
		"global.json":         {"sdk.version"},
	}
	out := map[string][]core.Path{}
	for name, paths := range text {
		for _, p := range paths {
			parsed, err := core.CheckPath("tool_version", p)
			if err != nil {
				return nil, err
			}
			out[name] = append(out[name], parsed)
		}
	}
	return out, nil
}

// readTOML reads a TOML file at its paths: rust-toolchain.toml's channel,
// pyproject.toml's requires-python and Poetry's python dependency, and
// Cargo.toml's rust-version, a package's or a workspace's.
func readTOML(x *extractor, f file, data []byte, add adder) error {
	return readTree(x, f, data, core.TOMLFormat, x.parsers.TOML, add, nil)
}

// readGlobalJSON reads global.json's sdk.version, the .NET SDK the file asks
// the dotnet host for. Its sdk.rollForward says which installed SDK the host
// runs for it (rollWithin). The host skips a byte order mark, matches its
// keys in their case, reads // and /* */ comments, and passes over a file
// whose version is no SDK version, whose policy it does not know, whose
// allowPrerelease is no boolean or null, or that has a trailing comma, to run
// the newest SDK installed: errata refuses such a file. Measured with the hosts of SDK 8.0.428 and 9.0.321.
func readGlobalJSON(x *extractor, f file, data []byte, add adder) error {
	data, err := blankComments(data)
	if err != nil {
		return err
	}
	tree, err := parseTree(f, data, core.JSONFormat, x.parsers.JSON)
	if err != nil {
		return err
	}
	within, err := sdkPolicy(tree)
	if err != nil {
		return err
	}
	all, err := selected(x.paths["global.json"], tree, nil)
	if err != nil {
		return err
	}
	for _, v := range all {
		if !sdkVersion.MatchString(v.text) {
			return core.LineError(v.line, "sdk.version is %s, not an SDK version such as 8.0.100, and the dotnet host passes over the file", core.Quote(v.text))
		}
		if err := add(v.text, v.line, !within); err != nil {
			return err
		}
	}
	return nil
}

// blankComments is data with each // and /* */ comment outside a string
// made blanks, its line ends kept, so a strict JSON reader reads what the
// dotnet host reads and every line stays where it was. A // comment runs
// to the next LF, as the host's RapidJSON reader skips it: a CR alone
// does not end it, and the CRs inside it stay, as blanks to the strict
// reader. A /* that never closes is refused, as the host passes over that
// file.
func blankComments(data []byte) ([]byte, error) {
	out := slices.Clone(data)
	for i := 0; i < len(out); i++ {
		switch {
		case out[i] == '"':
			i = jsonStringEnd(out, i)
		case bytes.HasPrefix(out[i:], []byte("//")):
			end := bytes.IndexByte(out[i:], '\n')
			if end < 0 {
				end = len(out) - i
			}
			blank(out[i : i+end])
			i += end - 1
		case bytes.HasPrefix(out[i:], []byte("/*")):
			end := bytes.Index(out[i+2:], []byte("*/"))
			if end < 0 {
				return nil, core.LineError(core.LineOf(data, i), "a /* comment that never closes, and the dotnet host passes over the file")
			}
			blank(out[i : i+end+4])
			i += end + 3
		}
	}
	return out, nil
}

// blank makes every byte of b but a line end a blank.
func blank(b []byte) {
	for i, c := range b {
		if c != '\n' && c != '\r' {
			b[i] = ' '
		}
	}
}

// jsonStringEnd is the index of the quote that closes the JSON string
// opening at b[i], or the end of b.
func jsonStringEnd(b []byte, i int) int {
	for i++; i < len(b); i++ {
		switch b[i] {
		case '\\':
			i++
		case '"':
			return i
		}
	}
	return len(b)
}

// sdkPolicy reads the members of global.json's sdk that decide which SDK
// the host runs: rollForward (rollWithin), and allowPrerelease, which must
// be true, false or null: the host passed over a file with "yes", "true"
// or 1, and ran the SDK the file names for null as for no member.
func sdkPolicy(tree *core.Node) (bool, error) {
	if pre := tree.Member("sdk", "allowPrerelease"); pre != nil && (pre.Shape != core.Scalar || pre.Type != core.TypeBool && pre.Type != core.TypeNull) {
		return false, core.LineError(pre.Line, "sdk.allowPrerelease is not true, false or null, and the dotnet host passes over the file")
	}
	return rollWithin(tree.Member("sdk", "rollForward"))
}

// sdkVersion is an SDK version the dotnet host reads: three numbers and an
// optional pre-release, such as 8.0.100 or 9.0.100-rc.2.24474.11.
var sdkVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$`)

// rollWithin reports whether the SDK the host runs for a global.json under
// the rollForward policy roll is the version the file names or a later patch
// of its feature band, 8.0.1xx for 8.0.100: so under patch and latestPatch,
// under disable, and with no policy or a null one, where the host takes
// patch. Under feature, minor, major and their latest forms the host may run
// a later feature band, minor or major, so the version names no SDK it runs
// and is not literal. The host reads a policy in any case.
func rollWithin(roll *core.Node) (bool, error) {
	if roll == nil || roll.Shape == core.Scalar && roll.Type == core.TypeNull {
		return true, nil
	}
	if roll.Shape != core.Scalar || roll.Type != core.TypeString {
		return false, core.LineError(roll.Line, "sdk.rollForward is not a string, and the dotnet host passes over the file")
	}
	switch strings.ToLower(roll.Text) {
	case "patch", "latestpatch", "disable":
		return true, nil
	case "feature", "latestfeature", "minor", "latestminor", "major", "latestmajor":
		return false, nil
	}
	return false, core.LineError(roll.Line, "sdk.rollForward is %s, a policy the dotnet host does not know, and it passes over the file", core.Quote(roll.Text))
}

// readPackageJSON reads package.json: engines.<tool>, the range of the tool
// the package runs on, and packageManager, Corepack's name@version, when its
// name is the tool. The version leaves out a +hash after it, which is the
// download's checksum, not its version.
func readPackageJSON(x *extractor, f file, data []byte, add adder) error {
	return readTree(x, f, data, core.JSONFormat, x.parsers.JSON, add, func(n *core.Node) (string, bool) {
		name, version, ok := strings.Cut(n.Text, "@")
		// A scoped name, such as @yarnpkg/cli, is no tool a file pins.
		if !ok || name != x.tool {
			return "", false
		}
		version, _, _ = strings.Cut(version, "+")
		return version, true
	})
}

// readTree reads data with parse, after the node limit of its format, and
// adds every scalar its paths select, in file order. A byte order mark at the
// start of data is dropped first when the file's kind skips it; the mark
// holds no line end, so no line moves. A path that selects a
// mapping, such as Cargo's rust-version.workspace = true, adds nothing: the
// version is the workspace's. A TOML date or time, such as
// channel = 2024-01-01, is refused: rustup, Cargo and the Python tools each
// read the key as a string and refuse a date. last, when set, turns the
// scalar of the last path into a version, or drops it.
func readTree(x *extractor, f file, data []byte, format *core.Format, parse func([]byte) (*core.Node, error), add adder, last func(*core.Node) (string, bool)) error {
	tree, err := parseTree(f, data, format, parse)
	if err != nil {
		return err
	}
	_, base := core.FileParts(f.File)
	all, err := selected(x.paths[base], tree, last)
	if err != nil {
		return err
	}
	slices.SortStableFunc(all, func(a, b treeValue) int { return a.line - b.line })
	for _, v := range all {
		if err := add(v.text, v.line, false); err != nil {
			return err
		}
	}
	return nil
}

// parseTree reads data with parse, after the byte order mark when the
// file's kind skips it and the node limit of its format.
func parseTree(f file, data []byte, format *core.Format, parse func([]byte) (*core.Node, error)) (*core.Node, error) {
	if parse == nil {
		return nil, fmt.Errorf("errata was built without the reader for %s", f.kind.name)
	}
	if f.kind.skipsBOM {
		data = core.DropBOM(data)
	}
	if err := f.CheckNodes(data, format); err != nil {
		return nil, named{err}
	}
	return parse(data)
}

// treeValue is a version a path selected, and its line.
type treeValue struct {
	text string
	line int
}

// selected is the scalars paths select in tree, path by path, the last
// path's turned into a version by last when it is set.
func selected(paths []core.Path, tree *core.Node, last func(*core.Node) (string, bool)) ([]treeValue, error) {
	var all []treeValue
	for i, p := range paths {
		nodes, err := p.Eval(tree)
		if err != nil {
			return nil, err
		}
		convert := last
		if i != len(paths)-1 {
			convert = nil
		}
		for _, n := range nodes {
			text, ok, err := scalarText(n, convert)
			if err != nil {
				return nil, err
			}
			if ok {
				all = append(all, treeValue{text, n.Line})
			}
		}
	}
	return all, nil
}

// scalarText is the version node n holds: none for a mapping or a list, an
// error for a date or a time, and when last is set, what last turns it into.
func scalarText(n *core.Node, last func(*core.Node) (string, bool)) (string, bool, error) {
	if n.Shape != core.Scalar {
		return "", false, nil
	}
	if n.Form == core.FormDateTime {
		return "", false, core.LineError(n.Line, "the version is a date or a time, not a string; the tool that reads the file refuses it")
	}
	if last == nil {
		return n.Text, true, nil
	}
	text, ok := last(n)
	return text, ok, nil
}
