package pythontool

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/rogpeppe/go-internal/txtar"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// testdata/generated.txtar holds trees a seeded generator composed for
// each tool of the table: the tool's files and its neighbours' in the
// directories from the root down to dir, each with the tool's section, a
// section the tool passes over or none, the key in its spellings and in
// values of each type, and ruff's extend and pyright's extends to a base
// beside them. Each case holds what the tool itself made of the tree:
// testdata/oracle/oracle.py ran it from dir, at the releases the table
// cites, and recorded the value its own introspection reports (ruff
// check --show-settings, black --verbose, isort --show-config, pylint
// --generate-toml-config, pyright --verbose, and the options mypy,
// pytest, flake8 and coverage build), or the error it stopped on. A case
// named default-<tool>-<key> is an empty tree, and its answer the tool's
// default. TestGenerated asks the kind. To write the corpus again:
//
//	ERRATA_PYTOOL_CORPUS=write go test ./internal/ext/python-tool -run TestWriteCorpus
//	python -I testdata/oracle/oracle.py testdata/generated.txtar
//
// the second in a Python with testdata/oracle/requirements.txt installed,
// which CI does not have, so the answers are committed.

const (
	corpusPath   = "testdata/generated.txtar"
	casesPerSeed = 400
)

// corpusSeeds are the seeds of the corpus.
var corpusSeeds = []uint64{69, 307, 4099}

// kind is the type of a key's values.
type kind uint8

const (
	kInt kind = iota
	kBool
	kStr
	kList
)

// genKey is a key a case asks a tool for, with its type and, for a
// string, the values the generator chooses among.
type genKey struct {
	name string
	kind kind
	pool []string
	low  int // the least integer the generator writes
}

// site is where a file may set a tool's key: the file's name, and the
// table or section, "" for the top of a TOML or JSON file. A TOML table
// takes the key's dotted path, split anywhere below it.
type site struct{ file, table string }

// genTool is a tool's part of the generator: its keys, the sites that set
// them as the tool reads them, and decoys, sites the tool passes over.
type genTool struct {
	name   string
	keys   []genKey
	sites  []site
	decoys []site
	twins  bool // the tool reads - and _ in a key as one
	// iniKey is how an INI section spells key, when it is not key itself.
	iniKey func(key string) (section, name string)
}

var genTools = []genTool{
	{name: "ruff", keys: []genKey{{name: "line-length", low: 90}, {name: "indent-width", low: 2}, {name: "lint.mccabe.max-complexity", low: 3}},
		sites:  []site{{".ruff.toml", ""}, {"ruff.toml", ""}, {"pyproject.toml", "tool.ruff"}},
		decoys: []site{{"pyproject.toml", "tool.ruff.format"}, {"pyproject.toml", "tool.black"}}},
	{name: "black", twins: true, keys: []genKey{{name: "line-length", low: 90}, {name: "skip-string-normalization", kind: kBool}},
		sites:  []site{{"pyproject.toml", "tool.black"}},
		decoys: []site{{"pyproject.toml", "tool.ruff"}, {"pyproject.toml", "tool.blackish"}}},
	{name: "mypy", keys: []genKey{{name: "warn_unused_ignores", kind: kBool}, {name: "ignore_missing_imports", kind: kBool},
		{name: "python_version", kind: kStr, pool: []string{"3.10", "3.11", "3.12", "3.14"}}},
		sites:  []site{{"mypy.ini", "mypy"}, {".mypy.ini", "mypy"}, {"pyproject.toml", "tool.mypy"}, {"setup.cfg", "mypy"}},
		decoys: []site{{"setup.cfg", "mypy-foo"}, {"mypy.ini", "mypy-foo"}, {"setup.cfg", "tool:mypy"}, {"pyproject.toml", "tool.mypyx"}}},
	{name: "pyright", keys: []genKey{{name: "pythonVersion", kind: kStr, pool: []string{"3.10", "3.11", "3.12"}},
		{name: "pythonPlatform", kind: kStr, pool: []string{"Windows", "Darwin", "All"}}},
		sites:  []site{{"pyrightconfig.json", ""}, {"pyproject.toml", "tool.pyright"}},
		decoys: []site{{"pyproject.toml", "tool.basedpyright"}, {"pyproject.toml", "tool.mypy"}}},
	{name: "pytest", keys: []genKey{{name: "minversion", kind: kStr, pool: []string{"7.0", "7.4", "8.1", "8.3", "9.0"}},
		{name: "xfail_strict", kind: kBool}, {name: "testpaths", kind: kList}},
		sites: []site{{"pytest.toml", "pytest"}, {".pytest.toml", "pytest"}, {"pytest.ini", "pytest"}, {".pytest.ini", "pytest"},
			{"pyproject.toml", "tool.pytest.ini_options"}, {"pyproject.toml", "tool.pytest"}, {"tox.ini", "pytest"}, {"setup.cfg", "tool:pytest"}},
		decoys: []site{{"tox.ini", "tool:pytest"}, {"setup.cfg", "pytestx"}, {"pyproject.toml", "tool.pytestx"}}},
	{name: "flake8", twins: true, keys: []genKey{{name: "max-line-length", low: 90}, {name: "max-complexity", low: 3}, {name: "extend-ignore", kind: kList}},
		sites:  []site{{"setup.cfg", "flake8"}, {"tox.ini", "flake8"}, {".flake8", "flake8"}},
		decoys: []site{{"setup.cfg", "tool:flake8"}, {"tox.ini", "flake8:local-plugins"}, {"setup.cfg", "pycodestyle"}}},
	{name: "isort", keys: []genKey{{name: "line_length", low: 90}, {name: "force_single_line", kind: kBool},
		{name: "known_first_party", kind: kList}, {name: "profile", kind: kStr, pool: []string{"black", "google", "django", "pycharm"}}},
		sites: []site{{".isort.cfg", "settings"}, {".isort.cfg", "isort"}, {"pyproject.toml", "tool.isort"}, {"setup.cfg", "isort"},
			{"setup.cfg", "tool:isort"}, {"tox.ini", "isort"}, {"tox.ini", "tool:isort"}},
		decoys: []site{{"setup.cfg", "isortx"}, {"pyproject.toml", "tool.isortx"}}},
	{name: "coverage", keys: []genKey{{name: "run.branch", kind: kBool}, {name: "report.precision", low: 1},
		{name: "report.fail_under", low: 50}, {name: "run.data_file", kind: kStr, pool: []string{"cov.dat", "out/.cov", "data"}}},
		sites: []site{{".coveragerc", "coverage:%s"}, {".coveragerc", "%s"}, {".coveragerc.toml", "tool.coverage"}, {".coveragerc.toml", ""},
			{"setup.cfg", "coverage:%s"}, {"tox.ini", "coverage:%s"}, {"pyproject.toml", "tool.coverage"}},
		decoys: []site{{"setup.cfg", "%s"}, {"tox.ini", "%s"}, {"pyproject.toml", "tool.coveragex"}},
		iniKey: func(key string) (string, string) { s, n, _ := strings.Cut(key, "."); return s, n }},
	{name: "pylint", keys: []genKey{{name: "max-line-length", low: 90}, {name: "max-args", low: 3}, {name: "good-names", kind: kList}},
		sites: []site{{"pylintrc", "MAIN"}, {"pylintrc", "FORMAT"}, {".pylintrc", "BASIC"}, {"pylintrc.toml", "tool.pylint.format"},
			{".pylintrc.toml", "tool.pylint"}, {"pyproject.toml", "tool.pylint.main"}, {"pyproject.toml", "tool.pylint"},
			{"setup.cfg", "pylint.format"}, {"setup.cfg", "pylint"}, {"tox.ini", "pylint.basic"}},
		decoys: []site{{"setup.cfg", "pylintx"}, {"pyproject.toml", "tool.pylintx"}, {"tox.ini", "flake8"}}},
}

// genCase is one case of the corpus: an entry, a tree and the oracle's
// answer, "" before it ran.
type genCase struct {
	name, spec string
	files      []wire.File
	oracle     string
}

// generate composes the corpus's cases: one default case for each tool's
// key, and casesPerSeed from each seed.
func generate() []genCase {
	var out []genCase
	for _, gt := range genTools {
		for _, k := range gt.keys {
			out = append(out, genCase{name: "default-" + gt.name + "-" + k.name, spec: specJSON(gt.name, k.name, ".")})
		}
	}
	for _, seed := range corpusSeeds {
		r := rand.New(rand.NewPCG(seed, 0))
		for i := range casesPerSeed {
			c := generateOne(r)
			c.name = fmt.Sprintf("s%d-g%03d", seed, i)
			out = append(out, c)
		}
	}
	return out
}

func specJSON(tool, key, dir string) string {
	b, _ := json.Marshal(map[string]string{"tool": tool, "key": key, "dir": dir})
	return string(b)
}

// tree is a case's files as the generator builds them: each file's
// sections, in the order they were made.
type tree struct {
	order []string
	files map[string]*genFile
}

type genFile struct {
	syntax  byte // 't' TOML, 'i' INI, 'j' JSON
	order   []string
	entries map[string][]string // by table, the lines of its entries
}

func (tr *tree) file(name string) *genFile {
	if f, ok := tr.files[name]; ok {
		return f
	}
	f := &genFile{syntax: syntaxOf(name), entries: map[string][]string{}}
	tr.files[name] = f
	tr.order = append(tr.order, name)
	return f
}

func syntaxOf(name string) byte {
	switch base := path.Base(name); {
	case strings.HasSuffix(base, ".toml"):
		return 't'
	case strings.HasSuffix(base, ".json"):
		return 'j'
	}
	return 'i'
}

func (f *genFile) add(table, line string) {
	if _, ok := f.entries[table]; !ok {
		f.order = append(f.order, table)
	}
	f.entries[table] = append(f.entries[table], line)
}

// generateOne composes a case: a tool, one of its keys, a dir, and in
// each directory from the root to dir up to two files that set the key,
// set another, or hold a decoy.
func generateOne(r *rand.Rand) genCase {
	gt := genTools[r.IntN(len(genTools))]
	key := gt.keys[r.IntN(len(gt.keys))]
	dir := []string{".", "a", "a/b"}[r.IntN(3)]
	tr := &tree{files: map[string]*genFile{}}
	g := &composer{r: r, gt: gt, key: key, tr: tr}
	for _, d := range dirsDown(dir) {
		for range r.IntN(3) {
			g.place(d)
		}
	}
	if r.IntN(6) == 0 {
		g.place(path.Join(dir, "c")) // below dir, where no tool looks
	}
	if r.IntN(4) == 0 {
		g.extend(dir)
	}
	if gt.name == "pylint" && r.IntN(2) == 0 {
		// pylint looks for an rc file in each package above dir
		ds := dirsDown(dir)
		for _, d := range ds[r.IntN(len(ds)):] {
			tr.file(path.Join(d, "__init__.py"))
		}
	}
	return genCase{spec: specJSON(gt.name, key.name, dir), files: tr.render()}
}

// dirsDown are the directories from the root down to dir.
func dirsDown(dir string) []string {
	out := []string{"."}
	if dir == "." {
		return out
	}
	parts := strings.Split(dir, "/")
	for i := range parts {
		out = append(out, strings.Join(parts[:i+1], "/"))
	}
	return out
}

// composer is the state of one case's composition: values are numbered so that
// each file's value differs from the others'.
type composer struct {
	r   *rand.Rand
	gt  genTool
	key genKey
	tr  *tree
	n   int
}

// place puts one site of the tool, or a decoy, in directory d.
func (g *composer) place(d string) {
	s := g.gt.sites[g.r.IntN(len(g.gt.sites))]
	if len(g.gt.decoys) > 0 && g.r.IntN(4) == 0 {
		s = g.gt.decoys[g.r.IntN(len(g.gt.decoys))]
	}
	f := g.tr.file(path.Join(d, s.file))
	switch g.r.IntN(7) {
	case 2: // configparser's DEFAULT, which every section inherits
		if f.syntax == 'i' {
			g.set(f, site{file: s.file, table: "DEFAULT"}, g.key)
			return
		}
		g.set(f, s, g.key)
	case 0: // another key of the tool, or the table alone
		if other := g.gt.keys[g.r.IntN(len(g.gt.keys))]; other.name != g.key.name {
			g.set(f, s, other)
		} else {
			f.add(g.tableOf(s, g.key.name), "")
		}
	case 1: // the key, and once more in its other spelling
		g.set(f, s, g.key)
		if g.gt.twins {
			g.set(f, s, genKey{name: swapSpelling(g.key.name), kind: g.key.kind, pool: g.key.pool, low: g.key.low})
		}
	default:
		g.set(f, s, g.key)
	}
}

func swapSpelling(key string) string {
	if strings.Contains(key, "-") {
		return strings.ReplaceAll(key, "-", "_")
	}
	return strings.ReplaceAll(key, "_", "-")
}

// tableOf is the table of site s that holds key, the %s of coverage's
// sections filled.
func (g *composer) tableOf(s site, key string) string {
	if strings.Contains(s.table, "%s") {
		sec, _ := g.gt.iniKey(key)
		return strings.ReplaceAll(s.table, "%s", sec)
	}
	return s.table
}

// set writes key at site s of f, as its syntax writes it.
func (g *composer) set(f *genFile, s site, k genKey) {
	g.n++
	switch f.syntax {
	case 'i':
		name := k.name
		if g.gt.iniKey != nil {
			_, name = g.gt.iniKey(name)
		}
		if g.r.IntN(10) == 0 {
			name = strings.ToUpper(name[:1]) + name[1:]
		}
		sep := []string{" = ", "=", ": "}[g.r.IntN(3)]
		value := g.iniValue(k)
		switch g.r.IntN(16) {
		case 0:
			value += " # c" // an inline comment, which some dialects take off
		case 1:
			value += " ; c"
		case 2:
			value = "" // an empty value
		}
		f.add(g.tableOf(s, k.name), strings.TrimRight(name+sep+value, " "))
	case 'j':
		f.add("", strconv.Quote(k.name)+": "+g.tomlValue(k))
	default:
		table, dotted := g.tomlPlace(s, k.name)
		f.add(table, dotted+" = "+g.tomlValue(k))
	}
}

// tomlPlace splits key's dotted path below site s's table at a point the
// generator picks: [tool.ruff] lint.mccabe.max-complexity = 1, or
// [tool.ruff.lint.mccabe] max-complexity = 1. Ruff's lint.* keys are also
// written at the top, as ruff's deprecated spelling.
func (g *composer) tomlPlace(s site, key string) (string, string) {
	parts := strings.Split(key, ".")
	if strings.HasPrefix(key, "lint.") && g.r.IntN(4) == 0 {
		parts = parts[1:]
	}
	cut := g.r.IntN(len(parts))
	table := strings.Join(append(splitTable(s.table), parts[:cut]...), ".")
	return table, strings.Join(parts[cut:], ".")
}

func splitTable(t string) []string {
	if t == "" {
		return nil
	}
	return strings.Split(t, ".")
}

// number is the integer of key k for the n-th value of the case.
func (g *composer) number(k genKey) int { return k.low + g.n }

var iniTrue = []string{"true", "True", "yes", "on", "1", "TRUE"}
var iniFalse = []string{"false", "False", "no", "off", "0"}

// iniValue writes a value of k as an INI file does, a list on one line or
// on indented lines.
func (g *composer) iniValue(k genKey) string {
	switch k.kind {
	case kBool:
		if g.n%2 == 1 {
			return iniTrue[g.r.IntN(len(iniTrue))]
		}
		return iniFalse[g.r.IntN(len(iniFalse))]
	case kStr:
		return k.pool[(g.n+g.r.IntN(2))%len(k.pool)]
	case kList:
		items := g.items()
		switch g.r.IntN(3) {
		case 0:
			return strings.Join(items, ", ")
		case 1:
			return "\n    " + strings.Join(items, "\n    ")
		}
		return strings.Join(items, " ")
	case kInt:
	}
	return strconv.Itoa(g.number(k))
}

func (g *composer) items() []string {
	pool := []string{"src", "tests", "E203", "W503", "app", "x"}
	out := []string{pool[g.n%len(pool)]}
	if g.r.IntN(2) == 0 {
		out = append(out, pool[(g.n+1+g.r.IntN(3))%len(pool)])
	}
	return out
}

// tomlValue writes a value of k as TOML and JSON do, now and then as a
// string where the tool takes another type.
func (g *composer) tomlValue(k genKey) string {
	quoted := g.r.IntN(8) == 0
	var v string
	switch k.kind {
	case kBool:
		v = strconv.FormatBool(g.n%2 == 1)
	case kStr:
		return strconv.Quote(k.pool[(g.n+g.r.IntN(2))%len(k.pool)])
	case kList:
		items := g.items()
		if quoted {
			return strconv.Quote(strings.Join(items, ","))
		}
		q := make([]string, len(items))
		for i, it := range items {
			q[i] = strconv.Quote(it)
		}
		return "[" + strings.Join(q, ", ") + "]"
	default:
		v = strconv.Itoa(g.number(k))
	}
	if quoted {
		return strconv.Quote(v)
	}
	return v
}

// extend gives the closest ruff or pyright file of the tree an extend of
// a base in cfg/ that sets the key.
func (g *composer) extend(dir string) {
	var field, base, table string
	switch g.gt.name {
	case "ruff":
		field, base = "extend", "cfg/base.toml"
	case "pyright":
		field, base = "extends", "cfg/base.json"
	default:
		return
	}
	from := g.closest(dir)
	if from == "" {
		return
	}
	rel := relTo(path.Dir(from), base)
	f := g.tr.files[from]
	if f.syntax == 't' && strings.HasSuffix(from, "pyproject.toml") {
		table = "tool." + g.gt.name
	}
	if f.syntax == 'j' {
		f.add("", strconv.Quote(field)+": "+strconv.Quote(rel))
	} else {
		f.add(table, field+" = "+strconv.Quote(rel))
	}
	g.set(g.tr.file(base), site{file: base}, g.key)
}

// closest is the file of the tree in dir or above that the tool's sites
// name, the deepest first, or "".
func (g *composer) closest(dir string) string {
	ds := dirsDown(dir)
	for i := len(ds) - 1; i >= 0; i-- {
		for _, s := range g.gt.sites {
			if name := path.Join(ds[i], s.file); g.tr.files[name] != nil {
				return name
			}
		}
	}
	return ""
}

// relTo is target relative to directory from, both relative to the root.
func relTo(from, target string) string {
	if from == "." {
		return target
	}
	return strings.Repeat("../", strings.Count(from, "/")+1) + target
}

// render writes each file of the tree, the top of a TOML or JSON file
// first.
func (tr *tree) render() []wire.File {
	out := make([]wire.File, 0, len(tr.order))
	for _, name := range tr.order {
		out = append(out, wire.File{Path: name, Data: []byte(tr.files[name].render())})
	}
	return out
}

func (f *genFile) render() string {
	var b strings.Builder
	if f.syntax == 'j' {
		b.WriteString("{\n  " + strings.Join(f.entries[""], ",\n  ") + "\n}\n")
		return b.String()
	}
	tables := slices.Clone(f.order)
	slices.SortStableFunc(tables, func(x, y string) int { return boolInt(x != "") - boolInt(y != "") })
	for _, t := range tables {
		if t != "" {
			b.WriteString("[" + t + "]\n")
		}
		for _, line := range f.entries[t] {
			if line != "" {
				b.WriteString(line + "\n")
			}
		}
	}
	return b.String()
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// readCorpus reads the cases of the corpus, in order: a case's parts are
// name/spec, name/tree/<path> for each file, and name/oracle.
func readCorpus(t *testing.T) []genCase {
	t.Helper()
	a, err := txtar.ParseFile(corpusPath)
	if err != nil {
		t.Fatal(err)
	}
	var out []genCase
	for _, f := range a.Files {
		name, part, _ := strings.Cut(f.Name, "/")
		if len(out) == 0 || out[len(out)-1].name != name {
			out = append(out, genCase{name: name})
		}
		c := &out[len(out)-1]
		switch p, ok := strings.CutPrefix(part, "tree/"); {
		case ok:
			c.files = append(c.files, wire.File{Path: p, Data: f.Data})
		case part == "spec":
			c.spec = strings.TrimSpace(string(f.Data))
		case part == "oracle":
			c.oracle = strings.TrimSpace(string(f.Data))
		default:
			t.Fatalf("%s: a part %q the corpus does not have", f.Name, part)
		}
	}
	return out
}

// TestWriteCorpus writes the generator's cases, with no oracle answers,
// to the corpus, which oracle.py then answers.
func TestWriteCorpus(t *testing.T) {
	if os.Getenv("ERRATA_PYTOOL_CORPUS") != "write" {
		t.Skip("ERRATA_PYTOOL_CORPUS is not write")
	}
	a := &txtar.Archive{Comment: []byte("Generated by generate() in generated_test.go from its seeds; testdata/oracle/oracle.py\nanswers each case with what the tool made of it.\n")}
	for _, c := range generate() {
		a.Files = append(a.Files, txtar.File{Name: c.name + "/spec", Data: []byte(c.spec + "\n")})
		for _, f := range c.files {
			a.Files = append(a.Files, txtar.File{Name: c.name + "/tree/" + f.Path, Data: f.Data})
		}
	}
	if err := os.WriteFile(corpusPath, txtar.Format(a), 0o644); err != nil {
		t.Fatal(err)
	}
}

// answer is the oracle's answer for a case: the value the tool reports,
// or the error it stopped on, and the file it says it read.
type answer struct {
	Value  any    `json:"value"`
	Error  string `json:"error"`
	Read   any    `json:"read"`
	Oracle string `json:"oracle"` // the oracle's own failure
}

// The committed corpus is the generator's, every case has the oracle's
// answer, and the kind reads no value as literal that is not the value the
// tool took, and gives no value only where the tool took its default. The
// counts go to the test's log, by tool. Planted breaks: ruff's
// pyproject.toml counted by any [tool.*] table; coverage looking up from
// dir as the others do; flake8's and mypy's setup.cfg counted without
// their section; pylint's later left out.
func TestGenerated(t *testing.T) {
	cases := readCorpus(t)
	want := generate()
	if len(cases) != len(want) {
		t.Fatalf("the corpus holds %d cases and the generator makes %d; write it again (top of this file)", len(cases), len(want))
	}
	defaults := map[string]any{}
	counts := map[string]map[string]int{}
	for i, c := range cases {
		if c.spec != want[i].spec || !sameFiles(c.files, want[i].files) {
			t.Fatalf("%s is not the generator's case; write the corpus again (top of this file)", c.name)
		}
		var a answer
		if err := json.Unmarshal([]byte(c.oracle), &a); err != nil || a.Oracle != "" {
			t.Fatalf("%s: the oracle's answer %q: %v", c.name, c.oracle, err)
		}
		var s struct{ Tool, Key string }
		_ = json.Unmarshal([]byte(c.spec), &s)
		if strings.HasPrefix(c.name, "default-") {
			defaults[s.Tool+" "+s.Key] = a.Value
		}
		verdict, problem := judge(s.Tool, ext.Extract(t, c.spec, c.files...), a, defaults[s.Tool+" "+s.Key])
		if counts[s.Tool] == nil {
			counts[s.Tool] = map[string]int{}
		}
		counts[s.Tool][verdict]++
		if problem != "" {
			t.Errorf("%s %s: %s\n%s", c.name, c.spec, problem, showTree(c.files))
		}
	}
	j, _ := json.Marshal(counts)
	t.Logf("%d generated cases: %s", len(cases), j)
	for tool, n := range counts {
		if n["literal"] < 10 {
			t.Errorf("%s: only %d literal readings, too few to measure", tool, n["literal"])
		}
	}
}

// The judge takes pylint's null as any falsy value the kind reads, since
// pylint's generated config leaves such an option out: an empty
// good-names, as in a seed's a/b/pylintrc with `good-names=`, is pylint's
// [], and the oracle records null. A truthy reading is still wrong, and
// another tool's null is no value at all. Planted break: denotes without
// its nil case.
func TestJudgeTakesPylintsNullAsAFalsyValue(t *testing.T) {
	reading := func(text string) wire.ExtractReply {
		return wire.ExtractReply{Values: []wire.Value{{Text: &text, File: "a/b/pylintrc", Line: 2}}}
	}
	for _, c := range []struct {
		tool, text string
		wrong      bool
	}{
		{"pylint", "", false},
		{"pylint", " , ", false},
		{"pylint", "0", false},
		{"pylint", "no", false},
		{"pylint", "i,j", true},
		{"pylint", "90", true},
		{"isort", "", true},
	} {
		_, problem := judge(c.tool, reading(c.text), answer{Value: nil, Read: "a/b/pylintrc"}, float64(100))
		if (problem != "") != c.wrong {
			t.Errorf("%s %q against null: problem %q, want wrong=%v", c.tool, c.text, problem, c.wrong)
		}
	}
}

func sameFiles(a, b []wire.File) bool {
	return slices.EqualFunc(a, b, func(x, y wire.File) bool { return x.Path == y.Path && string(x.Data) == string(y.Data) })
}

func showTree(files []wire.File) string {
	var b strings.Builder
	for _, f := range files {
		b.WriteString("== " + f.Path + "\n" + string(f.Data))
	}
	return b.String()
}

// suppliedBy matches a no value message that names the setting the tool
// takes the key from in place of its default: isort's profile, pyright's
// typeCheckingMode, or requires-python for ruff's and black's
// target-version (each tool's unset).
var suppliedBy = regexp.MustCompile(`profile "|typeCheckingMode|requires-python`)

// judge is the kind's verdict on a case, and what is wrong with it beside
// the tool's answer a: a literal reading that is not the value the tool
// took, or no value where the tool took another than def, its default,
// unless the message names the setting that supplied it. A refusal or a
// not literal value is never wrong, nor a literal reading of a file the
// tool stops on with an error (docs/reference.md).
func judge(tool string, r wire.ExtractReply, a answer, def any) (string, string) {
	switch {
	case r.Error != nil:
		return "refused", ""
	case r.NoValue != nil:
		if a.Error == "" && !sameJSON(a.Value, def) && !suppliedBy.MatchString(*r.NoValue) {
			return "no value", fmt.Sprintf("no value (%s), and the tool took %s from %v", *r.NoValue, jsonOf(a.Value), a.Read)
		}
		return "no value", ""
	}
	texts := make([]string, len(r.Values))
	for i, v := range r.Values {
		if v.NotLiteral {
			return "not literal", ""
		}
		texts[i] = *v.Text
	}
	if a.Error != "" {
		return "tool fails", ""
	}
	if !denotes(tool, texts, a.Value) {
		where := make([]string, len(r.Values))
		for i, v := range r.Values {
			where[i] = v.File + ":" + strconv.Itoa(v.Line)
		}
		return "literal", fmt.Sprintf("the kind reads %q at %s, and the tool took %s from %v", texts, strings.Join(where, " "), jsonOf(a.Value), a.Read)
	}
	return "literal", ""
}

func sameJSON(x, y any) bool { return jsonOf(x) == jsonOf(y) }

func jsonOf(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// denotes reports whether texts, the kind's literal reading, is the value
// v the tool reported: a boolean as any spelling the tools take of it, a
// number as its value, a string as itself, and a list as the same items,
// each item of a TOML array, or one text split as the tool splits it.
// pylint's null is a falsy value (pylintFalsy).
func denotes(tool string, texts []string, v any) bool {
	switch v := v.(type) {
	case nil:
		return tool == "pylint" && pylintFalsy(texts)
	case bool:
		return len(texts) == 1 && boolText(texts[0]) == strconv.FormatBool(v)
	case float64:
		f, err := strconv.ParseFloat(strings.TrimSpace(firstOf(texts)), 64)
		return len(texts) == 1 && err == nil && f == v
	case string:
		return len(texts) == 1 && texts[0] == v
	case []any:
		return sameSet(listItems(tool, texts), v)
	}
	return false
}

// pylintFalsy reports whether texts, a literal reading of pylint's, is
// a value pylint holds as falsy: an empty list or text, 0 or a false
// boolean.
// pylint --generate-toml-config writes a falsy option as a comment
// (arguments_manager.py:361-368, `if not value`), so the oracle records
// null for it, as it does for an option pylint left at a null default.
func pylintFalsy(texts []string) bool {
	if len(listItems("pylint", texts)) == 0 {
		return true
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(firstOf(texts)), 64)
	return len(texts) == 1 && (err == nil && f == 0 || boolText(texts[0]) == "false")
}

func firstOf(texts []string) string {
	if len(texts) == 0 {
		return ""
	}
	return texts[0]
}

func boolText(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "true", "yes", "on", "1", "y", "t":
		return "true"
	case "false", "no", "off", "0", "n", "f":
		return "false"
	}
	return s
}

// listItems are the items of a list the kind read as texts: each text, or
// one text split as tool splits it, each item without white space at its
// ends and none empty. pylint splits at commas alone (config/utils.py's
// _csv_transformer), isort at commas and line ends (settings.py _as_list),
// flake8 at commas and white space (options/manager.py
// parse_comma_separated_list) and pytest at white space (shlex.split).
func listItems(tool string, texts []string) []string {
	if len(texts) != 1 {
		return texts
	}
	sep := func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == '\t' }
	switch tool {
	case "pylint":
		sep = func(r rune) bool { return r == ',' }
	case "isort":
		sep = func(r rune) bool { return r == ',' || r == '\n' }
	case "pytest":
		sep = func(r rune) bool { return r == ' ' || r == '\n' || r == '\t' }
	}
	var out []string
	for _, item := range strings.FieldsFunc(texts[0], sep) {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

func sameSet(items []string, v []any) bool {
	got := slices.Clone(items)
	var want []string
	for _, x := range v {
		s, ok := x.(string)
		if !ok {
			return false
		}
		want = append(want, s)
	}
	slices.Sort(got)
	slices.Sort(want)
	return slices.Equal(slices.Compact(got), slices.Compact(want))
}
