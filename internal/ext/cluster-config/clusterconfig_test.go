package clusterconfig

import (
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// ext is the plugin under test, each request written in protocol 3 and
// each reply read as errata reads it.
var ext = accepttest.Plugin{Respond: Respond, Protocol: wire.Protocol3}

// shown writes a reply as the tests compare it: each value as
// file:line=text, with key= before the text for a value under a key, ! for
// one not literal and its condition in braces, or the error or the reason
// for no value.
func shown(r wire.ExtractReply) string {
	switch {
	case r.Error != nil:
		return "error: " + *r.Error
	case r.NoValue != nil:
		return "no value: " + *r.NoValue
	}
	var out []string
	for _, v := range r.Values {
		s := v.File + ":" + strconv.Itoa(v.Line) + "="
		if v.Key != nil {
			s += *v.Key + "="
		}
		s += *v.Text
		if v.NotLiteral {
			s += " !"
		}
		if v.Condition != nil {
			s += " {" + *v.Condition + "}"
		}
		out = append(out, s)
	}
	return strings.Join(out, " | ")
}

// read is what the entry spec reads in files, as shown.
func read(t *testing.T, spec string, files ...wire.File) string {
	t.Helper()
	return shown(ext.Extract(t, spec, files...))
}

// holds holds what spec reads in files to want, or to an error or a reason
// that holds want when want starts with error: or no value:.
func holds(t *testing.T, spec, want string, files ...wire.File) {
	t.Helper()
	got := read(t, spec, files...)
	if strings.HasPrefix(want, "error: ") || strings.HasPrefix(want, "no value: ") {
		kind, part, _ := strings.Cut(want, ": ")
		if !strings.HasPrefix(got, kind+": ") || !strings.Contains(got, part) {
			t.Fatalf("%s:\ngot  %s\nwant %s", spec, got, want)
		}
		return
	}
	if got != want {
		t.Fatalf("%s:\ngot  %s\nwant %s", spec, got, want)
	}
}

// f is a file of the request.
func f(path, data string) wire.File { return accepttest.File(path, data) }

// The describe offers protocol 3 alone, names the plugin cluster-config
// at its version, with tool required, for a files entry. Planted break:
// Speaks protocol 1, where a k3s entry cannot declare its search.
func TestDescribeChoosesProtocol3(t *testing.T) {
	out := ext.Send(t, wire.DescribeRequest{Op: wire.OpDescribe, Protocols: []int{1, 2, 3}})
	var d wire.DescribeReply
	if err := wire.Decode(out, &d); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	var names []string
	for _, fl := range d.Fields {
		names = append(names, fl.Name+":"+fl.Type+":"+strconv.FormatBool(fl.Required))
	}
	want := "tool:string:true fact:string:false key:string:false"
	if d.Protocol != 3 || d.Name != "cluster-config" || d.Where != wire.WhereFiles || strings.Join(names, " ") != want {
		t.Fatalf("describe: %s", out)
	}
}

// A k3s entry declares the search for its drop ins, every file of the
// directory named for its file with .d after it; no other tool's does.
// Planted break: dropInSearch's pattern without the .d.
func TestAK3sEntryDeclaresItsDropIns(t *testing.T) {
	b := ext.Build(t, `{"tool": "k3s", "fact": "pod_cidr"}`)
	if b.Description.Searches == nil || len(b.Description.Searches) != 1 || strings.Join(b.Description.Searches[0].Patterns, " ") != "{file}.d/*" {
		t.Fatalf("searches: %+v", b.Description.Searches)
	}
	if b := ext.Build(t, `{"tool": "kind", "fact": "pod_cidr"}`); b.Description.Searches != nil {
		t.Fatalf("kind's searches: %+v", b.Description.Searches)
	}
}

// Each spec errata should not send, or the kind cannot read, is refused
// at build with the reason. Planted break: checkFact without the lacks
// check, so a k3s entry for the version builds.
func TestSpecRefusals(t *testing.T) {
	for spec, want := range map[string]string{
		`{"fact": "pod_cidr"}`:                              "tool is required",
		`{"tool": "k0s", "fact": "pod_cidr"}`:               `tool is "k0s"; write one of "kind", "k3d"`,
		`{"tool": "kind"}`:                                  "set one of fact and key",
		`{"tool": "k3s", "fact": "pod_cidr", "key": "x"}`:   "set one of fact and key",
		`{"tool": "kind", "fact": "podSubnet"}`:             `fact is "podSubnet"; write one of "kubernetes_version"`,
		`{"tool": "k3s", "fact": "kubernetes_version"}`:     "k3s's version is the binary's",
		`{"tool": "kind", "fact": "node_taints"}`:           "kind sets a node's taints only through a kubeadm patch",
		`{"tool": "minikube", "fact": "pod_cidr"}`:          "--extra-config",
		`{"tool": "kind", "key": "networking"}`:             "kind takes fact, or read its file with the yaml kind",
		`{"tool": "k3s", "key": "no-such-flag"}`:            `which names no flag of k3s server v1.37.4+k3s1`,
		`{"tool": "k3s", "key": "t"}`:                       `key is "t", which k3s takes for "token"; write "token"`,
		`{"tool": "minikube", "key": "Kubernetes-Version"}`: "is no setting of minikube",
		`{"tool": "k3s", "fact": "pod_cidr", "dir": "x"}`:   "dir",
	} {
		if got := ext.Refusal(t, spec); !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want it to hold %q", spec, got, want)
		}
	}
}
