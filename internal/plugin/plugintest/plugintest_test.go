package plugintest

import (
	"context"
	"fmt"
	"go/ast"
	"go/build"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin"
)

// fakeM is a testing.M for run: its Run calls run and returns its status.
type fakeM struct {
	run  func()
	code int
}

func (m fakeM) Run() int {
	m.run()
	return m.code
}

// cronConfig is a rule of the cron plugin's kind, as its own tests write
// one.
const cronConfig = `checks:
  - id: backup-schedule
    reason: the crontab and the values name one schedule for the backup
    scope: repo
    extract:
      crontab: {cron: {file: backup.cron, format: user, command: backup}}
      values: {yaml: {file: values.yaml, path: schedule}}
    agree: [crontab, values]
`

// The cron plugin, built by run as its own tests build it, answers errata
// check from a repository Repo makes: the vendored build is a hard link to
// the build at its sum, the lock pins it, the Config stands in for a
// missing errata.yaml, and the run's status is the tests'. Once run
// returns, the build is gone. Planted breaks: Repo writing no Config; run
// returning 0 whatever the tests return; run leaving the directory.
func TestRunBuildsThePluginForRepoAndCheck(t *testing.T) {
	t.Chdir(filepath.Join("..", "..", "..", "cmd", "errata-ext-cron"))
	p := &Plugin{Name: "cron", Config: cronConfig}
	var dir string
	code := p.run(fakeM{code: 3, run: func() {
		dir = p.Dir()
		files := map[string]string{"backup.cron": "0 3 * * * backup\n", "values.yaml": "schedule: '0 3 * * *'\n"}
		root := p.Repo(t, files)
		if c, out := p.Check(t, root); c != cli.ExitOK || !strings.Contains(out, "ran 1") {
			t.Errorf("exit %d, want 0 with the rule run:\n%s", c, out)
		}
		lock, err := os.ReadFile(filepath.Join(root, plugin.LockFile))
		if err != nil || string(lock) != "cron "+Version+" "+plugin.Platform()+" sha256:"+p.sum+"\n" {
			t.Errorf("errata.lock = %q, %v", lock, err)
		}
		vendored := plugin.BuildPath(filepath.Join(root, plugin.VendorDir), "cron", Version, plugin.Platform(), p.sum)
		if a, b := stat(t, vendored), stat(t, p.Path()); !os.SameFile(a, b) {
			t.Errorf("%s is not a link to %s", vendored, p.Path())
		}
		files["errata.yaml"] = "checks: []\n"
		own := p.Repo(t, files)
		if data, err := os.ReadFile(filepath.Join(own, "errata.yaml")); err != nil || string(data) != "checks: []\n" {
			t.Errorf("errata.yaml = %q, %v, want the files' own", data, err)
		}
	}})
	if code != 3 {
		t.Errorf("run = %d, want the tests' 3", code)
	}
	if _, err := os.Stat(dir); dir == "" || !os.IsNotExist(err) {
		t.Errorf("the build's directory %q is still there: %v", dir, err)
	}
}

// Pin adds a line to the lock that is there, with the variables it grants
// after env=, and a copy where a link cannot be made stands in for it.
// Planted breaks: Pin writing over the lock; Pin leaving env= out.
func TestPinAddsALineWithItsEnv(t *testing.T) {
	root, build := t.TempDir(), filepath.Join(t.TempDir(), "x")
	Write(t, build, "plugin", 0o755)
	Write(t, filepath.Join(root, plugin.LockFile), "first\n", 0o644)
	Pin(t, root, "x", build, "abc", []string{"A", "B"})
	lock, err := os.ReadFile(filepath.Join(root, plugin.LockFile))
	if err != nil || string(lock) != "first\nx "+Version+" "+plugin.Platform()+" sha256:abc env=A,B\n" {
		t.Errorf("errata.lock = %q, %v", lock, err)
	}
	data, err := os.ReadFile(plugin.BuildPath(filepath.Join(root, plugin.VendorDir), "x", Version, plugin.Platform(), "abc"))
	if err != nil || string(data) != "plugin" {
		t.Errorf("vendored = %q, %v", data, err)
	}
}

func stat(t *testing.T, path string) os.FileInfo {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi
}

// A build that fails runs no test, and run returns 1. Planted break: run
// ignoring setUp's error.
func TestRunFailsWithoutABuild(t *testing.T) {
	t.Chdir(t.TempDir())
	ran := false
	if code := (&Plugin{Name: "none"}).run(fakeM{run: func() { ran = true }}); code != 1 || ran {
		t.Errorf("run = %d, ran %v; want 1 and no test run", code, ran)
	}
}

// Prepare runs with the build's directory before the build, and its
// ldflags go into it, and an error of its own stops the run. Planted
// break: setUp leaving Prepare's ldflags out, which built Version alone.
func TestPrepareAddsLdflags(t *testing.T) {
	t.Chdir(filepath.Join("..", "..", "..", "cmd", "errata-ext-cron"))
	var got string
	p := &Plugin{Name: "cron", Prepare: func(dir string) (string, error) {
		got = dir
		return "-X github.com/f-klement/errata/internal/ext/cron.Version=9.9.9", nil
	}}
	p.run(fakeM{run: func() {
		if got != p.Dir() {
			t.Errorf("Prepare ran with %q, want the build's directory %q", got, p.Dir())
		}
		data, err := os.ReadFile(p.Path())
		if err != nil || !strings.Contains(string(data), "9.9.9") {
			t.Errorf("the build holds no 9.9.9: %v", err)
		}
	}})
	refused := &Plugin{Name: "cron", Prepare: func(string) (string, error) { return "", os.ErrPermission }}
	if code := refused.run(fakeM{run: func() { t.Error("a test ran after Prepare failed") }}); code != 1 {
		t.Errorf("run = %d after Prepare failed, want 1", code)
	}
}

// Check runs a check again while the plugin runs past one of errata's
// timeouts, up to three tries, and once otherwise. Planted breaks: the
// retry keyed on another plugin's name; the loop going on after a check
// that did not time out.
func TestCheckRetriesATimeOut(t *testing.T) {
	calls := 0
	reply := func(late int) func(context.Context, []string, io.Writer, io.Writer) int {
		calls = 0
		return func(_ context.Context, args []string, out, _ io.Writer) int {
			calls++
			if calls <= late {
				fmt.Fprint(out, "plugin errata-ext-cron "+Version+" did not finish within 10s")
				return cli.ExitUsage
			}
			fmt.Fprint(out, strings.Join(args, " "))
			return cli.ExitOK
		}
	}
	defer func(e func(context.Context, []string, io.Writer, io.Writer) int) { execute = e }(execute)
	p := &Plugin{Name: "cron"}
	for late, want := range map[int][2]int{0: {cli.ExitOK, 1}, 2: {cli.ExitOK, 3}, 5: {cli.ExitUsage, 3}} {
		execute = reply(late)
		code, out := p.Check(t, "/r")
		if code != want[0] || calls != want[1] || code == cli.ExitOK && out != "check --root /r" {
			t.Errorf("%d late: exit %d after %d tries, %q; want %d after %d", late, code, calls, out, want[0], want[1])
		}
	}
	execute = reply(1)
	if code, _ := (&Plugin{Name: "csv"}).Check(t, "/r"); code != cli.ExitUsage || calls != 1 {
		t.Errorf("another plugin's timeout: exit %d after %d tries, want 2 after 1", code, calls)
	}
}

// Every plugin of the repository holds itself offline: each
// cmd/errata-ext-* runs HoldOffline in every build of its tests
// (holdsItself), so a new plugin that forgets it fails here, and so does
// one whose test would skip it. Planted breaks: the test removed from
// cmd/errata-ext-cron; t.Skip before its call; //go:build never above its
// file.
func TestEveryPluginHoldsItselfOffline(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("..", "..", "..", "cmd", "errata-ext-*"))
	if err != nil || len(dirs) == 0 {
		t.Fatalf("no cmd/errata-ext-* found three directories up: %v", err)
	}
	for _, dir := range dirs {
		if !holdsItself(t, dir) {
			t.Errorf("%s does not run HoldOffline in every build of its tests: it needs a TestNoLinkedPackageReachesBeyondTheList whose body is plug.HoldOffline(t) alone, in a file without a build constraint or a platform in its name, plug a &plugintest.Plugin, and a TestMain, if any, that ends in plug.Main(m)", dir)
		}
	}
}

// everywhere are two builds that share no GOOS and no GOARCH: a test file
// both build has no platform in its name.
var everywhere = func() []build.Context {
	linux, windows := build.Default, build.Default
	linux.GOOS, linux.GOARCH = "linux", "amd64"
	windows.GOOS, windows.GOARCH = "windows", "arm64"
	return []build.Context{linux, windows}
}()

// holdsItself reports whether every build of dir's tests runs HoldOffline,
// read from the source, since a test that is skipped passes as one that
// holds. A file of dir that every build compiles (unconstrained) has a
// TestNoLinkedPackageReachesBeyondTheList whose body is the one statement
// <plug>.HoldOffline(t), so nothing can return or skip before it, where
// <plug> is a variable of dir set to a &plugintest.Plugin (pluginVars); and dir's
// TestMain, if it has one, runs the tests (runsTests). A test of another
// name does not count.
func holdsItself(t *testing.T, dir string) bool {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	var parsed []*ast.File
	var built []bool
	for _, name := range files {
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		parsed = append(parsed, f)
		built = append(built, unconstrained(t, f, name))
	}
	held := false
	for i, f := range parsed {
		plugs := pluginVars(parsed, built, f.Name.Name)
		for _, fn := range testFuncs(f) {
			switch fn.Name.Name {
			case "TestMain":
				if !runsTests(fn, plugs) {
					return false
				}
			case "TestNoLinkedPackageReachesBeyondTheList":
				held = held || built[i] && callsHoldOffline(fn, plugs)
			}
		}
	}
	return held
}

// unconstrained reports whether every build compiles the file f, read
// from name: it has no //go:build or // +build line, and no GOOS or GOARCH
// in its name, nor a leading _ or ., by which go leaves a file out.
func unconstrained(t *testing.T, f *ast.File, name string) bool {
	t.Helper()
	for _, g := range f.Comments {
		for _, c := range g.List {
			if c.Pos() < f.Package && (constraint.IsGoBuild(c.Text) || constraint.IsPlusBuild(c.Text)) {
				return false
			}
		}
	}
	for _, ctx := range everywhere {
		ok, err := ctx.MatchFile(filepath.Dir(name), filepath.Base(name))
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			return false
		}
	}
	return true
}

// testFuncs are the functions of f, not its methods.
func testFuncs(f *ast.File) []*ast.FuncDecl {
	var out []*ast.FuncDecl
	for _, d := range f.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv == nil {
			out = append(out, fn)
		}
	}
	return out
}

// pluginVars are the names of the package variables whose value is a
// &plugintest.Plugin{...}, so a type of the test's own with a method
// HoldOffline that holds nothing does not count. A variable counts only
// with no declared type, which an interface could widen to let an init
// put a fake in it; in a file every build compiles (built), so a
// constrained file cannot hold the plugin while the built one holds a
// fake; and in package pkg, the package of the file that uses it, so a
// _test package's plugin does not stand for the other package's fake.
func pluginVars(files []*ast.File, built []bool, pkg string) map[string]bool {
	out := map[string]bool{}
	for i, f := range files {
		if !built[i] || f.Name.Name != pkg {
			continue
		}
		for _, d := range f.Decls {
			g, ok := d.(*ast.GenDecl)
			if !ok || g.Tok != token.VAR {
				continue
			}
			for _, spec := range g.Specs {
				v := spec.(*ast.ValueSpec)
				if v.Type != nil {
					continue
				}
				for i, name := range v.Names {
					if i < len(v.Values) && isPlugin(v.Values[i]) {
						out[name.Name] = true
					}
				}
			}
		}
	}
	return out
}

// isPlugin reports whether e is &plugintest.Plugin{...}.
func isPlugin(e ast.Expr) bool {
	u, ok := e.(*ast.UnaryExpr)
	if !ok || u.Op != token.AND {
		return false
	}
	c, ok := u.X.(*ast.CompositeLit)
	return ok && isSelector(c.Type, "plugintest", "Plugin")
}

// isSelector reports whether e is x.sel.
func isSelector(e ast.Expr, x, sel string) bool {
	s, ok := e.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	id, ok := s.X.(*ast.Ident)
	return ok && id.Name == x && s.Sel.Name == sel
}

// callsHoldOffline reports whether the body of fn is the one statement
// <plug>.HoldOffline(<t>), with <t> fn's one parameter and <plug> one of
// plugs.
func callsHoldOffline(fn *ast.FuncDecl, plugs map[string]bool) bool {
	return len(fn.Body.List) == 1 && callsOnParam(fn, fn.Body.List[0], plugs, "HoldOffline")
}

// runsTests reports whether TestMain fn runs the tests: it ends in
// <plug>.Main(<m>), and each statement before is an if on runtime.GOOS
// equal to a platform other than linux, where CI runs the tests, as
// baremetal's that leaves out windows, where its fake ssh cannot run.
func runsTests(fn *ast.FuncDecl, plugs map[string]bool) bool {
	n := len(fn.Body.List)
	if n == 0 || !callsOnParam(fn, fn.Body.List[n-1], plugs, "Main") {
		return false
	}
	for _, s := range fn.Body.List[:n-1] {
		if !elsewhere(s) {
			return false
		}
	}
	return true
}

// elsewhere reports whether s is an if, with no init and no else, on
// runtime.GOOS == a string literal whose value, however it is spelled,
// is not "linux".
func elsewhere(s ast.Stmt) bool {
	i, ok := s.(*ast.IfStmt)
	if !ok || i.Init != nil || i.Else != nil {
		return false
	}
	c, ok := i.Cond.(*ast.BinaryExpr)
	if !ok || c.Op != token.EQL || !isSelector(c.X, "runtime", "GOOS") {
		return false
	}
	lit, ok := c.Y.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return false
	}
	v, err := strconv.Unquote(lit.Value)
	return err == nil && v != "linux"
}

// callsOnParam reports whether s is the call <plug>.<method>(<p>), with
// <p> fn's one parameter and <plug> one of plugs.
func callsOnParam(fn *ast.FuncDecl, s ast.Stmt, plugs map[string]bool, method string) bool {
	params := fn.Type.Params.List
	if len(params) != 1 || len(params[0].Names) != 1 {
		return false
	}
	e, ok := s.(*ast.ExprStmt)
	if !ok {
		return false
	}
	c, ok := e.X.(*ast.CallExpr)
	if !ok || len(c.Args) != 1 {
		return false
	}
	arg, ok := c.Args[0].(*ast.Ident)
	if !ok || arg.Name != params[0].Names[0].Name {
		return false
	}
	s2, ok := c.Fun.(*ast.SelectorExpr)
	if !ok || s2.Sel.Name != method {
		return false
	}
	recv, ok := s2.X.(*ast.Ident)
	return ok && plugs[recv.Name]
}

// A test whose name is right but that holds nothing, or not in every build
// of the tests, does not count, nor does a call of HoldOffline in another
// test or on a value that is not a plugintest.Plugin, nor a TestMain that
// may stop before the tests run. Planted breaks: holdsItself matching the
// name alone; t.Skip before the call; the file under //go:build never.
func TestHoldsItselfReadsTheCall(t *testing.T) {
	const plug = "var plug = &plugintest.Plugin{Name: \"x\"}\n\n"
	const test = "func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }\n"
	const skip = "if runtime.GOOS == \"windows\" {\n\t\tos.Exit(0)\n\t}\n\t"
	for _, c := range []struct {
		name, file, head, src string
		want                  bool
	}{
		{"the call alone", "main_test.go", "", plug + test, true},
		{"another call", "main_test.go", "", plug + "func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.Check(t, \"\") }\n", false},
		{"another test", "main_test.go", "", plug + "func TestOther(t *testing.T) { plug.HoldOffline(t) }\n", false},
		{"t.Skip before the call", "main_test.go", "", plug + "func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) {\n\tt.Skip(\"x\")\n\tplug.HoldOffline(t)\n}\n", false},
		{"a return before the call", "main_test.go", "", plug + "func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) {\n\tif true {\n\t\treturn\n\t}\n\tplug.HoldOffline(t)\n}\n", false},
		{"the call in a closure never run", "main_test.go", "", plug + "func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { _ = func() { plug.HoldOffline(t) } }\n", false},
		{"another testing.T", "main_test.go", "", plug + "var other *testing.T\n\nfunc TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(other) }\n", false},
		{"a value of the test's own", "main_test.go", "", "var plug = &fake{}\n\n" + test, false},
		{"a method of that name", "main_test.go", "", plug + "func (fake) TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }\n", false},
		{"//go:build never", "main_test.go", "//go:build never\n\n", plug + test, false},
		{"// +build never", "main_test.go", "// +build never\n\n", plug + test, false},
		{"//go:build that holds everywhere", "main_test.go", "//go:build linux || windows || !linux\n\n", plug + test, false},
		{"a GOOS in the name", "main_windows_test.go", "", plug + test, false},
		{"a GOARCH in the name", "main_arm64_test.go", "", plug + test, false},
		{"a leading underscore", "_main_test.go", "", plug + test, false},
		{"a TestMain that runs the tests", "main_test.go", "", plug + test + "func TestMain(m *testing.M) { plug.Main(m) }\n", true},
		{"a TestMain that leaves out another platform", "main_test.go", "", plug + test + "func TestMain(m *testing.M) {\n\t" + skip + "plug.Main(m)\n}\n", true},
		{"a TestMain that exits first", "main_test.go", "", plug + test + "func TestMain(m *testing.M) {\n\tos.Exit(0)\n\tplug.Main(m)\n}\n", false},
		{"a TestMain that leaves out linux", "main_test.go", "", plug + test + "func TestMain(m *testing.M) {\n\t" + strings.Replace(skip, "windows", "linux", 1) + "plug.Main(m)\n}\n", false},
		{"a TestMain that leaves out linux spelled with an escape", "main_test.go", "", plug + test + "func TestMain(m *testing.M) {\n\t" + strings.Replace(skip, "windows", `linu\x78`, 1) + "plug.Main(m)\n}\n", false},
		{"a TestMain that leaves out linux in a raw string", "main_test.go", "", plug + test + "func TestMain(m *testing.M) {\n\t" + strings.Replace(skip, `"windows"`, "`linux`", 1) + "plug.Main(m)\n}\n", false},
		{"a TestMain that leaves out all but windows", "main_test.go", "", plug + test + "func TestMain(m *testing.M) {\n\tif runtime.GOOS != \"windows\" {\n\t\tos.Exit(0)\n\t}\n\tplug.Main(m)\n}\n", false},
		{"a TestMain with an else", "main_test.go", "", plug + test + "func TestMain(m *testing.M) {\n\tif runtime.GOOS == \"windows\" {\n\t} else {\n\t\tos.Exit(0)\n\t}\n\tplug.Main(m)\n}\n", false},
		{"a TestMain that runs nothing", "main_test.go", "", plug + test + "func TestMain(m *testing.M) {}\n", false},
		{"a TestMain that runs m alone", "main_test.go", "", plug + test + "func TestMain(m *testing.M) { os.Exit(m.Run()) }\n", false},
	} {
		dir := t.TempDir()
		Write(t, filepath.Join(dir, c.file), c.head+"package main\n\n"+c.src, 0o644)
		if got := holdsItself(t, dir); got != c.want {
			t.Errorf("%s: holdsItself = %v, want %v:\n%s", c.name, got, c.want, c.src)
		}
	}
}

// A TestMain in another file than the call's is held all the same, and a
// file of the plugin under a build tag, as every plugin's mutation_test.go,
// does not make the call's file count less. Planted break: TestMain read
// only in the file that holds the call.
func TestHoldsItselfReadsEveryFile(t *testing.T) {
	dir := t.TempDir()
	Write(t, filepath.Join(dir, "main_test.go"), "package main\n\nvar plug = &plugintest.Plugin{}\n\nfunc TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }\n", 0o644)
	Write(t, filepath.Join(dir, "mutation_test.go"), "//go:build mutation\n\npackage main\n", 0o644)
	if !holdsItself(t, dir) {
		t.Errorf("a plugin with a tagged mutation_test.go does not hold itself")
	}
	Write(t, filepath.Join(dir, "z_test.go"), "package main\n\nfunc TestMain(m *testing.M) { os.Exit(0) }\n", 0o644)
	if holdsItself(t, dir) {
		t.Errorf("a TestMain that exits in another file holds the plugin")
	}
}

// The plugin counts only from a variable with no declared type, in a file
// every build compiles, in the package of the test that calls it: an
// interface lets an init put a fake in it, and a constrained file or the
// other package's file can hold the plugin while the test's own holds a
// fake. Planted breaks: the declared type, the file's constraint and the
// package clause each ignored.
func TestHoldsItselfReadsThePlugsFile(t *testing.T) {
	const test = "func TestNoLinkedPackageReachesBeyondTheList(t *testing.T) { plug.HoldOffline(t) }\n"
	for _, c := range []struct {
		name  string
		files map[string]string
		want  bool
	}{
		{"the plugin in another file of the package", map[string]string{
			"main_test.go": "package main\n\n" + test,
			"plug_test.go": "package main\n\nvar plug = &plugintest.Plugin{}\n",
		}, true},
		{"an interface an init sets to a fake", map[string]string{
			"main_test.go": "package main\n\nvar plug interface {\n\tHoldOffline(*testing.T)\n\tMain(*testing.M)\n} = &plugintest.Plugin{}\n\nfunc init() { plug = fake{} }\n\n" + test,
		}, false},
		{"the plugin in a constrained file, a fake in the built one", map[string]string{
			"main_test.go":  "package main\n\nvar plug = fake{}\n\n" + test,
			"never_test.go": "//go:build never\n\npackage main\n\nvar plug = &plugintest.Plugin{}\n",
		}, false},
		{"the plugin in the _test package, a fake in the test's", map[string]string{
			"main_test.go":     "package main\n\nvar plug = fake{}\n\n" + test,
			"external_test.go": "package main_test\n\nvar plug = &plugintest.Plugin{}\n",
		}, false},
	} {
		dir := t.TempDir()
		for name, src := range c.files {
			Write(t, filepath.Join(dir, name), src, 0o644)
		}
		if got := holdsItself(t, dir); got != c.want {
			t.Errorf("%s: holdsItself = %v, want %v", c.name, got, c.want)
		}
	}
}

// Only the plugin's main may import os, and no other package, whatever its
// path; an import offline holds, a package of the standard library and an
// import outside it make no row; an import beyond offline, assembly and
// cgo each make one, sorted and once. Planted breaks: os allowed to any
// package; a standard package's own imports read; offline ignored.
func TestImportRows(t *testing.T) {
	pkgs := []pkg{
		{ImportPath: "example.com/cmd/errata-ext-x", Name: "main", Imports: []string{"os", "fmt", "example.com/x"}},
		{ImportPath: "example.com/cmd/errata-ext-x/sub", Name: "sub", Imports: []string{"os"}},
		{ImportPath: "example.com/x", Name: "x", Imports: []string{"path", "os/exec", "os/exec", "net"}, SFiles: []string{"a.s"}, CgoFiles: []string{"c.go"}},
		{ImportPath: "os", Name: "os", Standard: true, Imports: []string{"syscall"}},
		{ImportPath: "os/exec", Name: "exec", Standard: true},
		{ImportPath: "net", Name: "net", Standard: true},
		{ImportPath: "fmt", Name: "fmt", Standard: true},
		{ImportPath: "path", Name: "path", Standard: true},
		{ImportPath: "syscall", Name: "syscall", Standard: true},
	}
	want := []string{
		"example.com/cmd/errata-ext-x/sub os",
		"example.com/x assembly",
		"example.com/x cgo",
		"example.com/x net",
		"example.com/x os/exec",
	}
	if got := importRows(pkgs); !slices.Equal(got, want) {
		t.Errorf("importRows =\n%q\nwant\n%q", got, want)
	}
}

// A package go list reads on two platforms is one, with each import and
// file it has on either. Planted break: merge leaving out the second
// platform's assembly files.
func TestMergeUnitesPlatforms(t *testing.T) {
	p := pkg{Imports: []string{"a"}, SFiles: []string{"x_amd64.s"}}
	p.merge(pkg{Imports: []string{"a", "b"}, SFiles: []string{"x_arm64.s"}, CgoFiles: []string{"c.go"}})
	if !slices.Equal(p.Imports, []string{"a", "b"}) || !slices.Equal(p.SFiles, []string{"x_amd64.s", "x_arm64.s"}) || !slices.Equal(p.CgoFiles, []string{"c.go"}) {
		t.Errorf("merged = %+v", p)
	}
}

// packageOf names the package of a symbol as go tool nm writes it, a
// method, a closure, an ABI wrapper and an instance of a generic function
// whose type argument holds slashes and dots alike. Planted break: cutting
// at the first dot of the whole name, which named net/http's functions
// net/http/httptrace's.
func TestPackageOf(t *testing.T) {
	for sym, want := range map[string]string{
		"os.Open":                              "os",
		"os.(*File).Read":                      "os",
		"os/exec.(*Cmd).Start.func1":           "os/exec",
		"golang.org/x/sys/unix.Syscall6.abi0":  "golang.org/x/sys/unix",
		"vendor/golang.org/x/net/idna.ToASCII": "vendor/golang.org/x/net/idna",
		"net/http.(*Client).Do":                "net/http",
		"net/http/httptrace.compose1to0[go.shape.func(net/http/httptrace.GotConnInfo)]": "net/http/httptrace",
		"main": "main",
	} {
		if got := packageOf(sym); got != want {
			t.Errorf("packageOf(%q) = %q, want %q", sym, got, want)
		}
	}
}

// reachesOut matches a function of each package through which a program
// reaches out, and none of a package that cannot. Planted break:
// golang.org/x/sys left out of it, whose calls a plugin would then link
// unchecked but for the syscall functions they happen to jump to.
func TestReachesOutNamesEachWayOut(t *testing.T) {
	for _, s := range []string{
		"os.Open", "os/exec.Command", "syscall.Openat", "golang.org/x/sys/unix.Openat",
		"internal/poll.(*FD).Read", "internal/syscall/unix.Fcntl", "io/fs.ReadFile",
		"io/ioutil.ReadFile", "path/filepath.Walk", "net.Dial", "net/http.Get", "crypto/tls.Dial",
		"vendor/golang.org/x/net/dns/dnsmessage.(*Parser).Start",
	} {
		if !reachesOut.MatchString(s) {
			t.Errorf("reachesOut does not match %s", s)
		}
	}
	for _, s := range []string{"encoding/json.Unmarshal", "strings.Cut", "github.com/f-klement/errata/internal/extract/core.CheckPath", "osx.Open", "network.Dial"} {
		if reachesOut.MatchString(s) {
			t.Errorf("reachesOut matches %s, which reaches nothing", s)
		}
	}
}

// The rows of a file are its import rows and its links rows, without the
// comments and blank lines, and the comments above the first row are kept
// for -update. Planted break: a links row read as an import row.
func TestParseRows(t *testing.T) {
	r := parseRows("# why\n\n  a os  \n# later\nlinks os.Open\nlinks  net\n")
	if !slices.Equal(r.imports, []string{"a os"}) || !slices.Equal(r.links, []string{"os.Open", "net"}) || r.preamble != "# why\n\n" {
		t.Errorf("parseRows = %+v", r)
	}
}

// judge passes a plugin that matches its rows both ways, and names each
// way it does not: an import with no row, a row no import has, a function
// beyond the baseline that no links row admits, a links row that admits
// nothing, and a function of the baseline the plugin does not link. A
// links row admits a function by its whole name or its package. Planted
// breaks: judge not reading stale rows, each way; a links row admitting a
// function of another package that shares its prefix.
func TestJudge(t *testing.T) {
	base := map[string]bool{"os.(*File).Read": true}
	fns := map[string]bool{"os.(*File).Read": true, "os.Open": true, "path/filepath.init": true, "net.Dial": true, "net.(*conn).Read": true}
	want := rows{imports: []string{"a os", "a net"}, links: []string{"os.Open", "path/filepath.init", "net"}}
	if errs := judge(want, []string{"a os", "a net"}, fns, base); len(errs) != 0 {
		t.Errorf("judge = %q, want nothing wrong", errs)
	}
	errs := judge(rows{imports: []string{"a os", "stale x"}, links: []string{"os.Open", "net/http", "path/filepath"}}, []string{"a os", "a net"},
		fns, map[string]bool{"os.(*File).Read": true, "os.Exit": true})
	for _, w := range []string{
		"the baseline program links os.Exit, which the plugin does not",
		"a net is linked and has no row",
		`has the row "stale x", which the plugin no longer links`,
		"the plugin links net.(*conn).Read, which the baseline program does not and no links row",
		"the plugin links net.Dial, which the baseline program does not",
		`has the row "links net/http", which admits no function`,
	} {
		if !slices.ContainsFunc(errs, func(e string) bool { return strings.Contains(e, w) }) {
			t.Errorf("judge does not say %q:\n%s", w, strings.Join(errs, "\n"))
		}
	}
	if len(errs) != 6 {
		t.Errorf("judge = %d errors, want 6:\n%s", len(errs), strings.Join(errs, "\n"))
	}
}

// textSymbols reads the functions of go tool nm's listing, of type T or t,
// and nothing else. Planted break: data symbols, of type D, read too.
func TestTextSymbols(t *testing.T) {
	nm := "  4a1000 T main.main\n  4a2000 t os.open\n  5b0000 D os.Stdin\n      U undefined\n"
	if got := textSymbols(nm); !slices.Equal(got, []string{"main.main", "os.open"}) {
		t.Errorf("textSymbols = %q", got)
	}
}

// writeRows writes the preamble, or the header in its place, then the
// import rows and a links row for each function, and removes the file when
// there is no row; readRows reads no file as no rows. Planted break:
// writeRows leaving a file with no rows.
func TestWriteRowsAndReadRows(t *testing.T) {
	t.Chdir(t.TempDir())
	writeRows(t, "", []string{"a os"}, []string{"net"}, []string{"os.Open"})
	data, err := os.ReadFile(RowsFile)
	if err != nil || string(data) != header+"a os\nlinks net\nlinks os.Open\n" {
		t.Errorf("%s = %q, %v", RowsFile, data, err)
	}
	writeRows(t, "# kept\n", []string{"a os"}, nil, nil)
	if r := readRows(t); r.preamble != "# kept\n" || !slices.Equal(r.imports, []string{"a os"}) {
		t.Errorf("readRows = %+v", r)
	}
	writeRows(t, "# kept\n", nil, nil, nil)
	if _, err := os.Stat(RowsFile); !os.IsNotExist(err) {
		t.Errorf("%s with no rows is still there: %v", RowsFile, err)
	}
	if r := readRows(t); r.imports != nil || r.links != nil {
		t.Errorf("readRows of no file = %+v", r)
	}
}

// The function layer reads what a build links: the cron plugin links
// nothing of reachesOut that the baseline does not, and the baseline's
// functions all, and holds finds main.main and cron.Main among its own.
// Planted break: called building without the release's cgo off, which
// linked the cgo resolver.
func TestTheCronPluginLinksTheBaselineAlone(t *testing.T) {
	t.Chdir(filepath.Join("..", "..", "..", "cmd", "errata-ext-cron"))
	p := &Plugin{Name: "cron"}
	fns, base := p.outward(t), baselineOutward(t)
	if !base["os.Exit"] {
		t.Errorf("the baseline links no os.Exit")
	}
	if errs := judge(rows{}, nil, fns, base); len(errs) != 0 {
		t.Errorf("judge = %q", errs)
	}
}
