package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin"
)

// readOnly are the packages only the plugin's read path links: the cluster
// package and the client-go packages it alone imports, to load a kubeconfig
// and to map a kind from discovery. Helm links client-go's rest and
// dynamic clients already, for lookup, which the render refuses (ADR 0024);
// these it does not.
var readOnly = []string{
	"github.com/f-klement/errata/internal/ext/kubernetes/cluster",
	"k8s.io/client-go/tools/clientcmd",
	"k8s.io/client-go/restmapper",
}

// deps are the packages pkg links on any platform errata ships for.
func deps(t *testing.T, pkg string) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	for _, p := range plugin.Platforms {
		goos, goarch, _ := strings.Cut(p, "/")
		list := exec.CommandContext(t.Context(), "go", "list", "-deps", "-f", "{{.ImportPath}}", pkg)
		list.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED=0")
		data, err := list.Output()
		if err != nil {
			t.Fatalf("go list %s for %s: %v", pkg, p, err)
		}
		for line := range strings.Lines(string(data)) {
			out[strings.TrimSpace(line)] = true
		}
	}
	return out
}

// The render package links none of the packages only the read path links,
// on any platform, so the render handler cannot reach a cluster or load a
// kubeconfig: the command hands read to kubernetes.Main, and render is
// never handed it (ADR 0025). Each package of readOnly is one the read path
// does link, so the list names what the split keeps apart. Planted breaks,
// each in internal/ext/kubernetes: _ ".../kubernetes/cluster"; _
// "k8s.io/client-go/tools/clientcmd"; the same in a file that builds only
// on windows.
func TestTheRenderLinksNoReadPath(t *testing.T) {
	render := deps(t, "github.com/f-klement/errata/internal/ext/kubernetes")
	read := deps(t, readOnly[0])
	for _, p := range readOnly {
		if !read[p] {
			t.Errorf("the read path no longer links %s: name in readOnly what only it links", p)
		}
		if render[p] {
			t.Errorf("internal/ext/kubernetes links %s, which only the read path may: hand the operation to Main as kubernetes.Online instead", p)
		}
	}
}
