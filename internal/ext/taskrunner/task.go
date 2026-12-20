package taskrunner

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/yaml"
	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// taskfileNames are the names go-task 3.45.5 tries, in its order, for the
// Taskfile of a directory an include names (taskfile/taskfile.go,
// DefaultTaskfiles).
var taskfileNames = []string{
	"Taskfile.yml", "taskfile.yml", "Taskfile.yaml", "taskfile.yaml",
	"Taskfile.dist.yml", "taskfile.dist.yml", "Taskfile.dist.yaml", "taskfile.dist.yaml",
}

// taskVersion is the schema versions go-task 3 reads: 3, and 3 with a
// minor and a patch.
var taskVersion = regexp.MustCompile(`^3(\.[0-9]+){0,2}$`)

// canonicalInt is an integer as go-task prints one it decoded, so its text
// is its value.
var canonicalInt = regexp.MustCompile(`^-?(0|[1-9][0-9]{0,17})$`)

// tBinding is a var or env entry a Taskfile sets: its node and where.
type tBinding struct {
	node *core.Node
	file string
}

// tFile is one Taskfile: its global vars and env, its tasks, the include
// that brought it in, and whether it names dotenv files.
type tFile struct {
	path    string
	vars    map[string]tBinding
	env     map[string]tBinding
	tasks   map[string]*core.Node
	via     map[string]tBinding // the vars of the include that brought it in
	ns      string
	dotenv  bool
	parents []string
	// parent is the Taskfile that includes this one, nil for the root;
	// advanced is whether that include is a mapping, which go-task calls
	// an advanced import; includes is whether this one includes any.
	parent   *tFile
	advanced bool
	includes bool
}

// tInclude is how a Taskfile is included: under ns, by parent, with the
// include's vars, and whether the include is a mapping.
type tInclude struct {
	ns       string
	via      map[string]tBinding
	advanced bool
	parent   *tFile
}

// taskfile is a root Taskfile and every Taskfile it includes.
type taskfile struct {
	t       tree
	files   []*tFile
	version string // the root's version, as go-task compares versions
	// siblings is whether a Taskfile includes more than one, which go-task
	// merges in an order that varies between runs.
	siblings bool
}

// readTask is the value s reads in root, a Taskfile, with its includes,
// as go-task 3.45.5 resolves it.
func readTask(s spec, t tree, root wire.File) ([]found, error) {
	tf := &taskfile{t: t}
	if err := tf.load(root, tInclude{}); err != nil {
		return nil, err
	}
	var task *core.Node
	var in *tFile
	if s.hasIn {
		var err error
		if task, in, err = tf.task(root.Path, s.in); err != nil {
			return nil, err
		}
	}
	if err := tf.checkTimestamps(task, in); err != nil {
		return nil, err
	}
	if s.what == readEnv {
		return tf.env(s.name, task, in)
	}
	return tf.vars(s.name, task, in)
}

// load parses f, a Taskfile included under ns, and every Taskfile it
// includes.
func (tf *taskfile) load(f wire.File, inc tInclude) error {
	var parents []string
	if inc.parent != nil {
		parents = inc.parent.parents
	}
	doc, err := parseTaskfile(f, parents)
	if err != nil {
		return err
	}
	file := &tFile{path: f.Path, ns: inc.ns, via: inc.via, parents: append(slices.Clone(parents), f.Path), parent: inc.parent, advanced: inc.advanced}
	if err := tf.checkVersion(f.Path, doc); err != nil {
		return err
	}
	if doc.Field["dotenv"] != nil && len(parents) > 0 {
		return fmt.Errorf("%s:%d: an included Taskfile declares dotenv, which go-task refuses", f.Path, doc.Field["dotenv"].LineOfKey())
	}
	if err := file.read(doc); err != nil {
		return err
	}
	tf.files = append(tf.files, file)
	return tf.includes(file, doc.Field["includes"])
}

// parseTaskfile is f's one YAML mapping, refusing a file one of parents,
// the Taskfiles that include it, already is.
func parseTaskfile(f wire.File, parents []string) (*core.Node, error) {
	if err := checkBytes(f); err != nil {
		return nil, err
	}
	if slices.Contains(parents, f.Path) {
		return nil, fmt.Errorf("%s: the Taskfile includes itself, which go-task refuses", f.Path)
	}
	docs, err := yaml.Parse(f.Data)
	if err != nil {
		return nil, fmt.Errorf("%s: go-task cannot parse the file: %w", f.Path, err)
	}
	if len(docs) != 1 || docs[0].Shape != core.Mapping {
		return nil, fmt.Errorf("%s: a Taskfile is one YAML mapping", f.Path)
	}
	return docs[0], nil
}

// read takes the file's global vars and env, its tasks and its dotenv
// from doc, refusing a var or env entry of a task go-task refuses.
func (file *tFile) read(doc *core.Node) error {
	var err error
	if file.vars, err = bindings(file.path, doc.Field["vars"], "vars"); err != nil {
		return err
	}
	if file.env, err = bindings(file.path, doc.Field["env"], "env"); err != nil {
		return err
	}
	if file.tasks, err = mappingOf(file.path, doc.Field["tasks"], "tasks"); err != nil {
		return err
	}
	for _, name := range sortedKeys(file.tasks) {
		for _, what := range []string{"vars", "env"} {
			if _, err := taskBindings(file, file.tasks[name], what); err != nil {
				return err
			}
		}
	}
	file.dotenv = doc.Field["dotenv"] != nil
	return nil
}

// checkVersion refuses a Taskfile whose version go-task refuses or
// leaves out, and an included one whose version is not the root's, as
// semantic versions compare: go-task refuses 3.0 beside 3.45.1, and takes
// 3 beside 3.0.0.
func (tf *taskfile) checkVersion(file string, doc *core.Node) error {
	v := doc.Field["version"]
	switch {
	case v == nil:
		return fmt.Errorf("%s: the Taskfile has no version, which go-task refuses", file)
	case v.Shape != core.Scalar || v.Type == core.TypeNull || !taskVersion.MatchString(v.Text):
		return fmt.Errorf("%s:%d: the Taskfile's version is not 3, which go-task 3 refuses", file, v.Line)
	}
	parts := append(strings.Split(v.Text, "."), "0", "0")[:3]
	for i, p := range parts {
		parts[i] = strings.TrimLeft(p, "0")
	}
	version := strings.Join(parts, ".")
	if tf.version == "" {
		tf.version = version
	} else if version != tf.version {
		return fmt.Errorf("%s:%d: the Taskfile's version %s is not the root Taskfile's, which go-task refuses", file, v.Line, v.Text)
	}
	return nil
}

// mappingOf is node's keys and values, none for a node the file leaves
// out or writes null, and an error for any other shape.
func mappingOf(file string, node *core.Node, what string) (map[string]*core.Node, error) {
	out := map[string]*core.Node{}
	if node == nil || node.Shape == core.Scalar && node.Type == core.TypeNull {
		return out, nil
	}
	if node.Shape != core.Mapping || node.NotLiteral {
		return nil, fmt.Errorf("%s:%d: %s is not a mapping", file, node.Line, what)
	}
	for i, k := range node.Keys {
		out[k] = node.Vals[i]
	}
	return out, nil
}

// bindings is the vars or env a mapping sets, each one go-task takes:
// go-task refuses the whole file for one it does not.
func bindings(file string, node *core.Node, what string) (map[string]tBinding, error) {
	m, err := mappingOf(file, node, what)
	if err != nil {
		return nil, err
	}
	out := map[string]tBinding{}
	for _, k := range sortedKeys(m) {
		if err := checkBinding(file, m[k]); err != nil {
			return nil, err
		}
		out[k] = tBinding{node: m[k], file: file}
	}
	return out, nil
}

// checkBinding refuses a var or env value go-task 3.45.5 refuses: a
// mapping with a key other than one of sh, ref and map.
func checkBinding(file string, n *core.Node) error {
	if n.Shape == core.Mapping && (len(n.Keys) != 1 || !slices.Contains([]string{"sh", "ref", "map"}, n.Keys[0])) {
		return fmt.Errorf("%s:%d: a var that is a mapping takes one of sh, ref and map, and go-task refuses the file", file, n.LineOfKey())
	}
	return nil
}

// checkTimestamps refuses a run go-task 3.45.5 stops with a panic: one in
// which a var or env entry it takes holds a YAML timestamp. Those are the
// task's own, its include's vars, and each global one that no Taskfile
// read after its own sets again, since go-task merges an included
// Taskfile's globals over the root's.
func (tf *taskfile) checkTimestamps(task *core.Node, in *tFile) error {
	for i, f := range tf.files {
		for _, env := range []bool{false, true} {
			if err := tf.globalTimestamps(i, f.globals(env), env); err != nil {
				return err
			}
		}
	}
	if task == nil {
		return nil
	}
	for _, what := range []string{"vars", "env"} {
		own, _ := taskBindings(in, task, what)
		if err := timestampsIn(own); err != nil {
			return err
		}
	}
	for f := in; f != nil; f = f.parent {
		if err := timestampsIn(f.via); err != nil {
			return err
		}
	}
	return nil
}

// globalTimestamps refuses a timestamp in m, the i-th Taskfile's global
// vars or env, unless a Taskfile read after it sets the name again and no
// Taskfile includes siblings, whose merge order varies between runs.
func (tf *taskfile) globalTimestamps(i int, m map[string]tBinding, env bool) error {
	for _, name := range sortedKeys(m) {
		if !tf.siblings && tf.setLater(i, name, env) {
			continue
		}
		if err := timestampIn(m[name].file, m[name].node); err != nil {
			return err
		}
	}
	return nil
}

// timestampsIn refuses a timestamp in any of m's bindings.
func timestampsIn(m map[string]tBinding) error {
	for _, name := range sortedKeys(m) {
		if err := timestampIn(m[name].file, m[name].node); err != nil {
			return err
		}
	}
	return nil
}

// globals is the file's global env when env is set, else its global vars.
func (file *tFile) globals(env bool) map[string]tBinding {
	if env {
		return file.env
	}
	return file.vars
}

// setLater reports whether a Taskfile read after the i-th sets name among
// its global vars, or env when env is set.
func (tf *taskfile) setLater(i int, name string, env bool) bool {
	for _, f := range tf.files[i+1:] {
		if _, ok := f.globals(env)[name]; ok {
			return true
		}
	}
	return false
}

// timestampIn refuses a YAML timestamp anywhere in n.
func timestampIn(file string, n *core.Node) error {
	if n.Shape == core.Scalar && n.Form == core.FormDateTime {
		return fmt.Errorf("%s:%d: the value %s is a YAML timestamp, on which go-task stops; quote it", file, n.LineOfKey(), n.Text)
	}
	for _, c := range append(slices.Clone(n.Vals), n.Items...) {
		if err := timestampIn(file, c); err != nil {
			return err
		}
	}
	return nil
}

// includes loads each Taskfile file includes.
func (tf *taskfile) includes(file *tFile, node *core.Node) error {
	incs, err := mappingOf(file.path, node, "includes")
	if err != nil {
		return err
	}
	file.includes = len(incs) > 0
	tf.siblings = tf.siblings || len(incs) > 1
	for _, name := range sortedKeys(incs) {
		if err := tf.include(file, name, incs[name]); err != nil {
			return err
		}
	}
	return nil
}

// include loads the Taskfile file's include name names, and those it
// includes: under the namespace name, after file's own, or file's own
// when the include flattens it.
func (tf *taskfile) include(file *tFile, name string, inc *core.Node) error {
	pathNode, vars := inc, map[string]tBinding(nil)
	ns := name
	if file.ns != "" {
		ns = file.ns + ":" + name
	}
	if inc.Shape == core.Mapping {
		var err error
		pathNode = inc.Field["taskfile"]
		if vars, err = bindings(file.path, inc.Field["vars"], "the include's vars"); err != nil {
			return err
		}
		if isTrue(inc.Field["flatten"]) {
			ns = file.ns
		}
	}
	g, err := tf.includedFile(file.path, inc.Line, pathNode)
	if err != nil {
		return err
	}
	return tf.load(g, tInclude{ns: ns, via: vars, advanced: inc.Shape == core.Mapping, parent: file})
}

// includedFile is the Taskfile an include's path names, relative to the
// including Taskfile's directory: the file, or the first of a directory's
// Taskfile names, which errata sends only when it is the first, since
// go-task takes the first that exists and errata alone could say which
// do.
func (tf *taskfile) includedFile(from string, line int, node *core.Node) (wire.File, error) {
	name, err := includePath(from, line, node)
	if err != nil {
		return wire.File{}, err
	}
	if f, ok := tf.t.File(name); ok {
		return f, nil
	}
	first := path.Join(name, taskfileNames[0])
	if f, ok := tf.t.File(first); ok {
		return f, nil
	}
	for _, other := range taskfileNames[1:] {
		if _, ok := tf.t.File(path.Join(name, other)); ok {
			return wire.File{}, notSent(from, node.Line, &sent.NotSent{Name: first})
		}
	}
	return wire.File{}, notSent(from, node.Line, &sent.NotSent{Name: name})
}

// includePath is the path in the repository an include's node names,
// refusing one that is no literal string, a template, a URL or a path
// outside the repository.
func includePath(from string, line int, node *core.Node) (string, error) {
	if node == nil || node.Shape != core.Scalar || node.Type != core.TypeString || node.NotLiteral {
		return "", fmt.Errorf("%s:%d: the include names no Taskfile as a string", from, line)
	}
	p := node.Text
	if strings.Contains(p, "{{") || strings.Contains(p, "://") {
		return "", fmt.Errorf("%s:%d: the include's path %s is a template or a URL, which the kind does not read", from, node.Line, strconv.Quote(p))
	}
	name, err := inside(dirOf(from), p)
	if err != nil {
		return "", fmt.Errorf("%s:%d: %w", from, node.Line, err)
	}
	return name, nil
}

// task is the task named name, as go-task names an included task, with
// the namespace of its Taskfile before it, and the file that defines it.
// A task two Taskfiles define under one name is refused.
func (tf *taskfile) task(root, name string) (*core.Node, *tFile, error) {
	var found *core.Node
	var in *tFile
	for _, f := range tf.files {
		local := name
		if f.ns != "" {
			var ok bool
			if local, ok = strings.CutPrefix(name, f.ns+":"); !ok {
				continue
			}
		}
		if t, ok := f.tasks[local]; ok {
			if found != nil {
				return nil, nil, fmt.Errorf("%s and %s both define the task %s", in.path, f.path, name)
			}
			found, in = t, f
		}
	}
	if found == nil {
		return nil, nil, fmt.Errorf("%s: no task of the Taskfiles is named %s", root, name)
	}
	return found, in, nil
}

// global is the one binding of name that the Taskfiles' global vars or
// env, which go-task merges, hold, and an error when two Taskfiles set it:
// an included Taskfile's then replaces the root's, in an order the kind
// does not hold to.
func (tf *taskfile) global(name string, env bool) (*tBinding, error) {
	var out *tBinding
	for _, f := range tf.files {
		b, ok := f.globals(env)[name]
		if !ok {
			continue
		}
		if out != nil && (out.file != b.file || out.node.Line != b.node.Line) {
			return nil, fmt.Errorf("%s:%d: %s is set in %s too, and go-task merges the Taskfiles' globals so that an included one replaces the other", b.file, b.node.Line, name, out.file)
		}
		out = &b
	}
	return out, nil
}

// taskBindings is a task's own vars or env.
func taskBindings(in *tFile, task *core.Node, what string) (map[string]tBinding, error) {
	if task == nil || task.Shape != core.Mapping {
		return map[string]tBinding{}, nil
	}
	return bindings(in.path, task.Field[what], what)
}

// vars is the value of the var name as go-task resolves it for a task run
// from the command line with no vars given: the task's own vars, then,
// for a task of an included Taskfile, that Taskfile's global vars and the
// vars its include gives, then the global vars of every Taskfile, and
// last the global env entry of that name, which go-task reads as a var
// too; a task's own env entry it does not.
func (tf *taskfile) vars(name string, task *core.Node, in *tFile) ([]found, error) {
	if b, err := localVar(name, task, in); err != nil || b != nil {
		return valueOrError(b, err)
	}
	global := tf.global
	if in != nil && in.parent != nil {
		global = func(name string, _ bool) (*tBinding, error) { return tf.includedVar(name, in) }
	}
	if b, err := global(name, false); err != nil || b != nil {
		return valueOrError(b, err)
	}
	// A task's own env is no var of the task's; only the global env is.
	values, err := tf.env(name, nil, nil)
	if err != nil || len(values) > 0 {
		return values, err
	}
	return nil, tf.dotenvMay(name, task, in)
}

// env is the value of the env entry name as go-task sets it for a task:
// the task's own env, then the env of every Taskfile. The environment go-task
// runs in replaces each, so the value holds unless it sets the name. A
// name no env sets may come from a dotenv file, which the kind does not
// read, so the rule is unknown then; so is a global one for a task that
// reads dotenv files, which go-task merges over the global env
// (compiledTask in variables.go).
func (tf *taskfile) env(name string, task *core.Node, in *tFile) ([]found, error) {
	own, err := taskBindings(in, task, "env")
	if err != nil {
		return nil, err
	}
	cond := "unless the environment go-task runs in sets " + name
	if b, ok := own[name]; ok {
		return valueOf(b, cond)
	}
	b, err := tf.global(name, true)
	if err != nil {
		return nil, err
	}
	if b != nil && taskDotenv(task) {
		return nil, fmt.Errorf("%s:%d: %s is set in the global env of %s, and the task reads dotenv files, which go-task puts over it; read them with the dotenv kind", in.path, task.Line, name, b.file)
	}
	if b != nil {
		return valueOf(*b, cond)
	}
	return nil, tf.dotenvMay(name, task, in)
}

// taskDotenv reports whether a task reads dotenv files of its own.
func taskDotenv(task *core.Node) bool {
	return task != nil && task.Shape == core.Mapping && task.Field["dotenv"] != nil
}

// localVar is the var name of the task's own vars, or for a task of an
// included Taskfile, of that Taskfile's global vars or the vars its
// include gives, the first that sets it; nil when none does.
func localVar(name string, task *core.Node, in *tFile) (*tBinding, error) {
	own, err := taskBindings(in, task, "vars")
	if err != nil {
		return nil, err
	}
	layers := []map[string]tBinding{own}
	if in != nil && in.parent != nil && in.direct() {
		layers = append(layers, in.vars)
	}
	for _, l := range layers {
		if b, ok := l[name]; ok {
			return &b, nil
		}
	}
	return nil, nil
}

// direct reports whether go-task gives a task of this Taskfile its own
// global vars before any other binding: the Taskfile is included by the
// root, as a mapping, and includes none of its own, whose vars go-task
// would merge into its vars first. Measured against go-task 3.45.5: a
// task of a nested include sees the vars of its Taskfile after that
// Taskfile's includes have merged into them, and an include written as a
// string gives its tasks only the merged globals. An include's vars hold
// no place of their own: the outer include's beat the inner's, and the
// root's globals beat a direct include's.
func (file *tFile) direct() bool {
	return file.advanced && file.parent.parent == nil && !file.includes
}

// includedVar is the one binding of the var name that a task of in, an
// included Taskfile, may see after its own and, for a direct one, its
// Taskfile's: the global vars of every Taskfile and the vars of each
// include on the way from the root to in, among which go-task holds to no
// order the kind could follow. Two of them are refused, since which one go-task takes
// depends on the order it merges the Taskfiles in, which varies between
// runs for sibling includes.
func (tf *taskfile) includedVar(name string, in *tFile) (*tBinding, error) {
	var all []tBinding
	for _, f := range tf.files {
		if b, ok := f.vars[name]; ok {
			all = append(all, b)
		}
	}
	for f := in; f != nil; f = f.parent {
		if b, ok := f.via[name]; ok {
			all = append(all, b)
		}
	}
	for _, b := range all[min(1, len(all)):] {
		if b.file != all[0].file || b.node.Line != all[0].node.Line {
			return nil, fmt.Errorf("%s:%d: %s is set in %s too, and for a task of a nested include or of one written as a string, which one go-task takes depends on the order it merges the Taskfiles in", b.file, b.node.Line, name, all[0].file)
		}
	}
	if len(all) == 0 {
		return nil, nil
	}
	return &all[0], nil
}

// valueOrError is b's value, or err when b is nil.
func valueOrError(b *tBinding, err error) ([]found, error) {
	if b == nil {
		return nil, err
	}
	return valueOf(*b, "")
}

// dotenvMay refuses a name no var or env of the Taskfiles sets when a
// dotenv file the root or the task reads may set it, since go-task reads
// each dotenv entry as an env entry and a var both.
func (tf *taskfile) dotenvMay(name string, task *core.Node, in *tFile) error {
	if taskDotenv(task) {
		return fmt.Errorf("%s:%d: nothing in the Taskfiles sets %s, and the task reads dotenv files, which may; read them with the dotenv kind", in.path, task.Line, name)
	}
	for _, f := range tf.files {
		if f.dotenv {
			return fmt.Errorf("%s: nothing in the Taskfiles sets %s, and the Taskfile reads dotenv files, which may; read them with the dotenv kind", f.path, name)
		}
	}
	return nil
}

// valueOf is the value a var or env entry gives: a string's text, an
// integer's or a bool's when go-task prints it as the file wrote it, and
// else, a template, a dynamic sh, a ref, a map, a list or another scalar,
// the text the file wrote, not literal.
func valueOf(b tBinding, condition string) ([]found, error) {
	n := b.node
	f := found{file: b.file, line: n.LineOfKey(), condition: condition}
	switch n.Shape {
	case core.Mapping:
		f.text = n.Keys[0] + ": " + nodeText(n.Vals[0])
	case core.Sequence:
		f.text = "a list of " + strconv.Itoa(len(n.Items))
	default:
		f.text, f.literal = n.Text, scalarLiteral(n)
	}
	return []found{f}, nil
}

// scalarLiteral reports whether go-task's value of a scalar is its text:
// a string with no template in it, an integer in its shortest decimal
// form, or true or false.
func scalarLiteral(n *core.Node) bool {
	if n.NotLiteral {
		return false
	}
	switch n.Type {
	case core.TypeString:
		return n.Form == core.FormText && !strings.Contains(n.Text, "{{")
	case core.TypeNumber:
		return canonicalInt.MatchString(n.Text) && n.Text != "-0"
	case core.TypeBool:
		return n.Text == "true" || n.Text == "false"
	default:
		return false
	}
}

// nodeText is a scalar's text, or what a container holds.
func nodeText(n *core.Node) string {
	if n.Shape == core.Scalar {
		return n.Text
	}
	return n.Shape.String()
}

// isTrue reports whether node is the bool true.
func isTrue(node *core.Node) bool {
	return node != nil && node.Shape == core.Scalar && node.Type == core.TypeBool && node.Text == "true"
}
