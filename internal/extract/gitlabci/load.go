package gitlabci

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
)

// maxIncludes is how many files one configuration may include, nested
// includes counted: "The maximum number of nested included files for a
// pipeline is 150" (Use CI/CD configuration from other files). That is
// GitLab's default; an instance's ci_max_includes setting can raise it,
// and errata reads to the default. A file that includes itself reaches it
// too.
const maxIncludes = 150

// nodeInfo is what the tree leaves out of a node that the extractor needs:
// the file it came from, the tag the file wrote on it, and whether it is a
// plain scalar with no tag.
type nodeInfo struct {
	file  string
	tag   string
	plain bool
}

// referenceTag is the one tag GitLab gives a meaning beside YAML's own,
// which the yaml reader marks nothing under: the reader resolves it.
const referenceTag = "!reference"

// isReference reports whether n is a !reference tag.
func (l *loader) isReference(n *core.Node) bool { return l.info[n].tag == referenceTag }

// loader reads a GitLab CI file and the local files it includes, and merges
// them as GitLab does.
type loader struct {
	read        func(core.Source) ([]byte, error)
	list        func(core.Files) ([]core.Named, error) // the tracked files a wildcard include matches (core.Tracked)
	parse       Parser
	limit       int64 // max_bytes, which the files read hold at most in all
	left        int64 // the bytes the files read may still hold
	nodes       int64 // the nodes the files read so far can hold
	included    int
	info        map[*core.Node]nodeInfo
	unreachable []string // the includes errata cannot read, as a message names them
	work        int      // the nodes merging, extends and !reference have touched
	expanded    int      // the nodes YAML aliases and merge keys added, in every file read
}

// target is a mapping a merge builds, and the mappings below it that the
// merge made, which it may change. Any other node belongs to a file's tree,
// or to another merge's result, which an alias, a job's parents or a
// !reference may share, so a merge copies it before changing it.
//
// Each mapping the target owns has an index of its keys, so a merge that
// sets a key the mapping has replaces it in constant time: core.Node.Set
// searches the keys, and a merge sets keys twice by design, an include's
// and then the main file's, a parent's and then the job's.
type target struct {
	root  *core.Node
	owned map[*core.Node]map[string]int
}

func newTarget(line int) *target {
	n := core.NewMapping(line)
	return &target{root: n, owned: map[*core.Node]map[string]int{n: {}}}
}

// set sets key k of dst, a mapping t owns, to v.
func (t *target) set(dst *core.Node, k string, v *core.Node) {
	idx := t.owned[dst]
	if i, ok := idx[k]; ok {
		dst.Vals[i] = v
		dst.Field[k] = v
		return
	}
	idx[k] = len(dst.Keys)
	dst.Keys = append(dst.Keys, k)
	dst.Vals = append(dst.Vals, v)
	dst.Field[k] = v
}

// load reads file and returns its configuration with its includes merged
// in: "If an included file also uses include, that nested include
// configuration is merged first (recursively)", each included file in its
// order, then the file's own keys over them all. included is whether
// another file includes it.
func (l *loader) load(file string, included bool) (*core.Node, error) {
	data, err := l.readFile(file)
	if err != nil {
		return nil, err
	}
	own, err := l.parseFile(file, data, included)
	if err != nil {
		return nil, err
	}
	merged := newTarget(own.Line)
	if inc := own.Field["include"]; inc != nil {
		if err := l.mergeIncludes(file, merged, inc); err != nil {
			return nil, err
		}
	}
	if err := l.mergeOwn(merged, own); err != nil {
		return nil, err
	}
	return merged.root, nil
}

// readFile reads file within the bytes and the nodes max_bytes leaves.
func (l *loader) readFile(file string) ([]byte, error) {
	src := core.Source{File: file, Limit: l.left}
	data, err := l.read(src)
	if err != nil && l.left < l.limit && errors.Is(err, core.ErrTooLarge) {
		// Only a file over the bytes left is refused for them, and the
		// limit the message gives is what the files before left of
		// max_bytes, so the message says so.
		return nil, fmt.Errorf("%w; the file and the files it includes hold at most max_bytes, %d, in all", err, l.limit)
	}
	if err != nil {
		return nil, err
	}
	l.left -= int64(len(data))
	// The files hold at most max_bytes in all, and so at most the nodes
	// max_bytes allows in all, as one file of that size would.
	f := core.YAMLFormat
	if l.nodes += int64(f.CountNodes(data)); l.nodes > l.limit/f.BytesPerNode {
		return nil, fmt.Errorf("%s: the files read so far can hold up to %d nodes, over the limit of %d, one for every %d bytes of max_bytes; set max_bytes: higher to read files this dense",
			file, l.nodes, l.limit/f.BytesPerNode, f.BytesPerNode)
	}
	return data, nil
}

// parseFile parses data, the text of file, noting each node's file and
// tag, and is the document that holds its configuration. An included file
// that is empty is refused.
func (l *loader) parseFile(file string, data []byte, included bool) (*core.Node, error) {
	var tagErr error
	docs, expanded, err := l.parse(data, l.expanded, func(n *core.Node, tag string, plain bool) {
		l.info[n] = nodeInfo{file: file, tag: tag, plain: plain}
		if tagErr == nil {
			tagErr = checkTag(n, tag)
		}
	}, referenceTag)
	l.expanded = expanded
	if err == nil {
		err = tagErr
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	if included && len(docs) == 0 {
		// GitLab refuses an empty include: "Local file ... is empty!"
		return nil, fmt.Errorf("%s: the included file is empty, which GitLab refuses", file)
	}
	return configDoc(file, docs)
}

// mergeIncludes loads each local file the include: inc of file names, in
// its order, and merges it into merged.
func (l *loader) mergeIncludes(file string, merged *target, inc *core.Node) error {
	files, err := l.includes(file, inc)
	if err != nil {
		return err
	}
	for _, f := range files {
		if l.included++; l.included > maxIncludes {
			return fmt.Errorf("%s: includes more than %d files, GitLab's limit, nested includes counted", file, maxIncludes)
		}
		sub, err := l.load(f, true)
		if err != nil {
			return err
		}
		if err := l.merge(merged, merged.root, sub); err != nil {
			return err
		}
	}
	return nil
}

// mergeOwn merges the keys of own, a file's own configuration, but its
// include:, into merged, over what the includes set.
func (l *loader) mergeOwn(merged *target, own *core.Node) error {
	for i, k := range own.Keys {
		if k == "include" {
			continue
		}
		if err := l.mergeKey(merged, merged.root, k, own.Vals[i], own.Line); err != nil {
			return err
		}
	}
	return nil
}

// configDoc is the document of a file that holds its configuration: its
// one document, or the second when the first is a spec: header, as a file
// that declares inputs writes it. An empty file is an empty configuration.
func configDoc(file string, docs []*core.Node) (*core.Node, error) {
	if len(docs) == 2 && docs[0].Shape == core.Mapping && len(docs[0].Keys) == 1 && docs[0].Keys[0] == "spec" {
		docs = docs[1:]
	}
	switch {
	case len(docs) == 0:
		return core.NewMapping(1), nil
	case len(docs) > 1:
		return nil, fmt.Errorf("%s: holds %d YAML documents; a GitLab CI file holds one, after a spec: header if it has one", file, len(docs))
	case docs[0].Shape != core.Mapping:
		return nil, fmt.Errorf("%s: line %d: the configuration is %s, not a mapping of jobs and keywords", file, docs[0].Line, shapeName(docs[0]))
	}
	return docs[0], nil
}

// includes lists the local files an include: names, in its order, and adds
// each one errata cannot read to l.unreachable. The forms are GitLab's: a
// string, a list of strings and mappings, or one mapping, and a string is a
// remote file when it is a URL and a local one otherwise.
func (l *loader) includes(file string, inc *core.Node) ([]string, error) {
	items := []*core.Node{inc}
	if inc.Shape == core.Sequence {
		items = inc.Items
	}
	var files []string
	for _, it := range items {
		names, err := l.include(file, it)
		if err != nil {
			return nil, err
		}
		files = append(files, names...)
	}
	return files, nil
}

// include is the local files the include it of file names, none when
// errata cannot read it, which it adds to l.unreachable.
func (l *loader) include(file string, it *core.Node) ([]string, error) {
	at := fmt.Sprintf("include at %s:%d", file, it.Line)
	local, ok, err := l.localOf(file, it, at)
	if err != nil || !ok {
		return nil, err
	}
	if strings.Contains(local, "$") {
		l.unreachable = append(l.unreachable, fmt.Sprintf("the %s, whose file %s a variable names", at, core.Quote(local)))
		return nil, nil
	}
	name, err := includeName(file, it, local)
	if err != nil {
		return nil, err
	}
	names, err := l.expand(file, it, local, name)
	if err != nil {
		return nil, err
	}
	return names, yamlOnly(file, it, names)
}

// localOf is the file the include it names, at, when it is a local one.
// One errata cannot read, a remote file, an include with rules: or one of
// another kind, is added to l.unreachable, and is not ok.
func (l *loader) localOf(file string, it *core.Node, at string) (string, bool, error) {
	switch it.Shape {
	case core.Scalar:
		if strings.HasPrefix(it.Text, "http://") || strings.HasPrefix(it.Text, "https://") {
			l.unreachable = append(l.unreachable, "the remote "+at)
			return "", false, nil
		}
		return it.Text, true, nil
	case core.Mapping:
		return l.mappingLocal(file, it, at)
	default:
		return "", false, fmt.Errorf("%s: line %d: an include is a file or a mapping, not a sequence", file, it.Line)
	}
}

// mappingLocal is localOf of an include written as a mapping: its
// include:local.
func (l *loader) mappingLocal(file string, it *core.Node, at string) (string, bool, error) {
	if it.Field["rules"] != nil {
		l.unreachable = append(l.unreachable, fmt.Sprintf("the %s, whose rules: a pipeline decides", at))
		return "", false, nil
	}
	loc := it.Field["local"]
	if loc == nil {
		l.unreachable = append(l.unreachable, fmt.Sprintf("the %s %s", includeKind(it), at))
		return "", false, nil
	}
	if loc.Shape != core.Scalar {
		return "", false, fmt.Errorf("%s: line %d: include:local is %s, not a file", file, loc.Line, shapeName(loc))
	}
	return loc.Text, true, nil
}

// includeName is the file of the repository that local, the include it's
// include:local, names. "include:local" names a file of the project's
// repository; a leading slash is its root. The name is held to core's
// bounds on a file name, so a message quotes a short part of it.
func includeName(file string, it *core.Node, local string) (string, error) {
	name := strings.TrimLeft(local, "/")
	if name == "" || !filepath.IsLocal(name) {
		return "", fmt.Errorf("%s: line %d: include %s is outside the repository", file, it.Line, core.Quote(local))
	}
	if _, err := core.CheckSource("include", name, 0); err != nil {
		return "", fmt.Errorf("%s: line %d: %w", file, it.Line, err)
	}
	return name, nil
}

// expand is the files the include's name matches: the name itself, or the
// files a wildcard in it matches.
func (l *loader) expand(file string, it *core.Node, local, name string) ([]string, error) {
	if !strings.Contains(name, "*") {
		return []string{name}, nil
	}
	names, err := l.wildcard(file, name)
	if err != nil {
		return nil, fmt.Errorf("%s: line %d: include %s %w", file, it.Line, core.Quote(local), err)
	}
	return names, nil
}

// yamlOnly refuses a file of names that is not YAML. GitLab reads only
// YAML: "does not have YAML extension!", of each file a wildcard matches
// too.
func yamlOnly(file string, it *core.Node, names []string) error {
	for _, n := range names {
		if ext := filepath.Ext(n); ext != ".yml" && ext != ".yaml" {
			return fmt.Errorf("%s: line %d: include %s is not a .yml or .yaml file, which GitLab refuses", file, it.Line, core.Quote(n))
		}
	}
	return nil
}

// wildcard is the files git tracks that the include:local name, which
// holds a *, matches as GitLab matches it, in git's order, but the file
// that includes it. GitLab writes the name as a regular expression over
// each path of the repository and matches the whole path
// (Repository#search_files_by_wildcard_path, wildcardGlobs), and leaves out
// the including file: "Prevent self-inclusion: skip paths matching the
// parent file that triggered this wildcard expansion"
// (Mapper::LocationExpander#expand_wildcard_paths), which errata applies to
// the main file too. GitLab strips the leading slashes only, so a name with
// a . or .. name or an empty one, such as ./ci/*.yml or ci//*.yml, matches
// no path, and includes none, rather than the paths core's cleaning would
// give it. The files come from core's listing (core.Files), through the
// globs wildcardGlobs gives, so its bounds, its witness filter, which no
// fixture of a witness passes, and its sparse checkout rule hold. A name
// that matches no file includes none, as GitLab's expansion gives none.
func (l *loader) wildcard(file, name string) ([]string, error) {
	if path.Clean(name) != name {
		return nil, nil
	}
	globs, err := wildcardGlobs(name)
	if err != nil {
		return nil, err
	}
	f, err := core.CheckFiles("include", globs, 0)
	if err != nil {
		return nil, fmt.Errorf("is no wildcard errata reads: %w", err)
	}
	named, err := l.list(f)
	if err != nil {
		return nil, fmt.Errorf("matches files errata cannot list: %w", err)
	}
	self := path.Clean(filepath.ToSlash(file))
	out := make([]string, 0, len(named))
	for _, n := range named {
		if n.File != self {
			out = append(out, n.File)
		}
	}
	// Each glob's files are in git's order, and the globs one after
	// another; GitLab lists the repository's files in git's order once.
	slices.Sort(out)
	return out, nil
}

// wildcardGlobs is globs of core's files: key that together match the paths
// GitLab's include:local wildcard name matches, and no other. GitLab
// (Repository#search_files_by_wildcard_path) escapes the name as a regular
// expression and replaces, in this order, **/ with (.*?/)?, any other **
// with .*? and * with ([^/])*?, and matches the whole path. This is the one
// place where GitLab's matching and core's differ:
//
//   - **/ matches zero or more whole directories, as GitLab's spec has it
//     for **/*.md, which matches README.md at the root. At the start of a
//     name it is core's ** segment: configs/**/*.yml is every .yml in
//     configs and below it. Inside a name, as in a**/b, it is two globs:
//     nothing (ab) or a * that ends the name, a ** segment and the rest
//     (a*/**/b). GitLab's documentation says configs/**/*.yml reads the
//     files "only in subfolders of configs"; its code reads configs/a.yml
//     too, and errata follows the code, since the set is the one GitLab
//     includes.
//   - Any other ** matches across slashes, within a name too, so it is two
//     globs: a * within one name, and a * that ends its name, a ** segment
//     and a * that starts a later name. configs/**.yml is configs/*.yml
//     and configs/*/**/*.yml, every .yml below configs.
//   - ?, [ and \ are literal to GitLab, and core's patterns, so each is
//     escaped with a \.
//
// A star after a star within one name adds nothing and is dropped, so a
// run of stars never makes a ** segment of its own. The globs are at most
// core.MaxEntries, so a name with more than 6 ** that each make two globs
// is refused.
func wildcardGlobs(name string) ([]string, error) {
	globs := []string{""}
	for i := 0; i < len(name); i++ {
		add, dirs, width := globToken(name, i)
		i += width - 1
		next := extendGlobs(globs, add, dirs)
		if len(next) > core.MaxEntries {
			return nil, fmt.Errorf("holds more than 6 **, each of which errata matches as two globs, over the limit of %d globs", core.MaxEntries)
		}
		globs = next
	}
	slices.Sort(globs)
	return slices.Compact(globs), nil
}

// globToken reads the token of name at i: what each glob gains from it,
// whether it is a **/, which matches whole directories, and its width.
func globToken(name string, i int) (add []string, dirs bool, width int) {
	switch c := name[i]; {
	case strings.HasPrefix(name[i:], "**/"):
		return nil, true, 3
	case c == '*' && strings.HasPrefix(name[i+1:], "**/"):
		// GitLab replaces the leftmost **/ first, so in ***/ the
		// first star is one on its own.
		return []string{"*"}, false, 1
	case strings.HasPrefix(name[i:], "**"):
		return []string{"*", "*/**/*"}, false, 2
	case c == '*':
		return []string{"*"}, false, 1
	case strings.IndexByte(`?[\`, c) >= 0:
		return []string{`\` + string(c)}, false, 1
	default:
		return []string{string(c)}, false, 1
	}
}

// extendGlobs is each of globs with each way it goes on by a token, which
// adds add, or is a **/ when dirs is set.
func extendGlobs(globs, add []string, dirs bool) []string {
	var next []string
	for _, g := range globs {
		for _, a := range globAlts(g, add, dirs) {
			if strings.HasSuffix(g, "*") && strings.HasPrefix(a, "*") {
				a = a[1:] // a star after a star in one name adds nothing
			}
			next = append(next, g+a)
		}
	}
	return next
}

// globAlts is what the glob g gains by a token: a ** segment for a **/ at
// the start of a name, nothing or a * that ends the name and a ** segment
// for one inside a name, and add for any other token.
func globAlts(g string, add []string, dirs bool) []string {
	switch {
	case dirs && (g == "" || strings.HasSuffix(g, "/")):
		return []string{"**/"} // at the start of a name
	case dirs:
		return []string{"", "*/**/"} // inside a name
	}
	return add
}

// includeKind names an include errata cannot read by its key.
func includeKind(it *core.Node) string {
	for _, k := range []string{"remote", "project", "template", "component"} {
		if it.Field[k] != nil {
			return k
		}
	}
	return "unknown kind of"
}

func shapeName(n *core.Node) string {
	if n.Shape == core.Scalar {
		return "a scalar"
	}
	return n.Shape.String()
}

// merge merges src into dst, a mapping of t, as GitLab merges an include
// and extends: "a deep merge, where hash maps are merged at any depth", and
// any other value, an array or a null among them, replaces the one before
// it. Each key counts against the work limit.
func (l *loader) merge(t *target, dst, src *core.Node) error {
	for i, k := range src.Keys {
		if err := l.mergeKey(t, dst, k, src.Vals[i], src.Line); err != nil {
			return err
		}
	}
	return nil
}

// mergeKey merges the value v of key k into dst, a mapping of t.
func (l *loader) mergeKey(t *target, dst *core.Node, k string, v *core.Node, line int) error {
	if err := l.count(1, line); err != nil {
		return err
	}
	old := dst.Field[k]
	if old != nil && old.Shape == core.Mapping && v.Shape == core.Mapping {
		o := old
		if _, owned := t.owned[o]; !owned {
			if err := l.count(len(old.Keys), line); err != nil {
				return err
			}
			o = core.NewMapping(old.Line)
			o.KeyLine = old.KeyLine
			idx := make(map[string]int, len(old.Keys))
			for i, ok := range old.Keys {
				idx[ok] = i
				o.Keys = append(o.Keys, ok)
				o.Vals = append(o.Vals, old.Vals[i])
				o.Field[ok] = old.Vals[i]
			}
			t.owned[o] = idx
			l.info[o] = nodeInfo{file: l.info[old].file} // a message names the copy's place
		}
		if err := l.merge(t, o, v); err != nil {
			return err
		}
		v = o
	}
	t.set(dst, k, v)
	return nil
}

// checkTag refuses a tag GitLab does not read, as its YAML loader does: it
// reads !reference on a sequence, and YAML's own tags, such as !!str.
func checkTag(n *core.Node, tag string) error {
	switch {
	case tag == "" || strings.HasPrefix(tag, "!!"):
		return nil
	case tag != referenceTag:
		return fmt.Errorf("line %d: the tag %s is not one GitLab reads; it reads !reference", n.Line, core.Quote(tag))
	case n.Shape != core.Sequence:
		return fmt.Errorf("line %d: !reference takes a sequence of a job and the keys below it, such as [.setup, script]", n.Line)
	}
	return nil
}

// count adds n to the nodes merging, extends and !reference have touched,
// and refuses them past core.MaxExpanded, the bound YAML aliases have too:
// each costs a step, and repeated !reference tags could otherwise multiply
// a small file into a large one, as aliases could.
func (l *loader) count(n, line int) error {
	if l.work += n; l.work > core.MaxExpanded {
		return fmt.Errorf("line %d: includes, extends and !reference tags take more than %d steps to resolve, the limit; write the repeated part out, or %s", line, core.MaxExpanded, core.OtherWay)
	}
	return nil
}
