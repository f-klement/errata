package pipewait

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// kernelNames are the names of syscall and golang.org/x/sys/unix that
// pipewait's code uses: the fork lock and one poll of a pipe.
var kernelNames = []string{
	"syscall.ForkLock",
	"unix.EINTR", "unix.POLLERR", "unix.POLLHUP", "unix.POLLIN", "unix.POLLNVAL",
	"unix.Poll", "unix.PollFd",
}

// depguard's rule pipewait-starts-and-waits admits syscall and
// golang.org/x/sys/unix whole, and both offer Socket and Connect, which
// the plugin's link test, counting imports alone, would not see. This test
// holds pipewait's code to the names of the two it uses now, so a new one
// is a change to kernelNames that review reads. Planted break: a call of
// syscall.Socket in poll_unix.go.
func TestUsesOnlyTheKernelNamesItNeeds(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	used := map[string]bool{}
	for _, name := range files {
		if !strings.HasSuffix(name, "_test.go") {
			kernelNamesIn(t, name, used)
		}
	}
	got := slices.Sorted(maps.Keys(used))
	if want := slices.Sorted(slices.Values(kernelNames)); !slices.Equal(got, want) {
		t.Fatalf("pipewait uses %v of syscall and unix, want %v", got, want)
	}
}

// kernelNamesIn adds to used each name of syscall or golang.org/x/sys/unix
// that the file selects, as "syscall.Name" or "unix.Name". A dot import of
// either would select its names unseen, and fails the test.
func kernelNamesIn(t *testing.T, name string, used map[string]bool) {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	pkgs := map[string]string{}
	for _, imp := range f.Imports {
		path, _ := strconv.Unquote(imp.Path.Value)
		label := map[string]string{"syscall": "syscall", "golang.org/x/sys/unix": "unix"}[path]
		local := label
		if imp.Name != nil {
			local = imp.Name.Name
		}
		if label != "" && local == "." {
			t.Fatalf("%s dot imports %s", name, path)
		}
		if label != "" {
			pkgs[local] = label
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok && pkgs[id.Name] != "" {
				used[pkgs[id.Name]+"."+sel.Sel.Name] = true
			}
		}
		return true
	})
}
