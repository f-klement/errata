package clusterconfig

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// corpus is what one tool held for each generated case, as its oracle
// under testdata/oracle/<tool> wrote it, run in a pod at the tool's
// release: the tool's own loader read the case's files.
type corpus struct {
	Tool     string        `json:"tool"`
	Version  string        `json:"version"`
	Defaults *toolAnswer   `json:"defaults"`
	Cases    []corpusEntry `json:"cases"`
}

type corpusEntry struct {
	Name   string            `json:"name"`
	Order  []string          `json:"order"`
	Files  map[string]string `json:"files"`
	Answer toolAnswer        `json:"answer"`
}

// toolAnswer is the tool's error, or what it holds: each fact's values
// as cond|text, or for k3s each flag's.
type toolAnswer struct {
	Error string              `json:"error"`
	Facts map[string][]string `json:"facts"`
	Flags map[string][]string `json:"flags"`
}

// tally counts the comparisons of one tool's corpus.
type tally struct {
	agree, refused, toolRefused, partial int
}

// The plugin's values are the tool's. For every generated case the tool
// reads, each literal value of each fact is one the tool holds, under the
// same condition, and every value the tool holds that the plugin does not
// give is the tool's default, or stands for a value the plugin gives as
// not literal; a fact the plugin finds no value for is the tool's default.
// A case the plugin refuses is counted, not failed: unknown is the safe
// answer. For k3s every flag the tool sets is read by its key too, and
// must give the tool's values exactly. Planted breaks: splitList keeping
// an empty part; merge replacing a key+'s values. It checks every
// raceSample-th case, and its slowOnly twin the rest.
func TestTheToolsOwnLoadersAgree(t *testing.T) { agree(t, sampled) }

// The cases TestTheToolsOwnLoadersAgree leaves out.
func TestTheToolsOwnLoadersAgreeOnTheRest(t *testing.T) {
	slowOnly(t)
	agree(t, unsampled)
}

// agree compares the cases of every corpus that take.
func agree(t *testing.T, take func(int) bool) {
	t.Helper()
	paths, _ := filepath.Glob(filepath.Join("testdata", "oracle", "*.json"))
	if len(paths) == 0 {
		t.Fatal("no corpus under testdata/oracle")
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var c corpus
		if err := json.Unmarshal(data, &c); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		t.Run(c.Tool, func(t *testing.T) {
			var n tally
			for i, e := range c.Cases {
				if take(i) {
					compareCase(t, c, e, &n)
				}
			}
			t.Logf("%s %s: %d cases, %d facts agree, %d partly literal, %d refused by the plugin, %d read by the plugin where the tool refuses the file",
				c.Tool, c.Version, len(c.Cases), n.agree, n.partial, n.refused, n.toolRefused)
		})
	}
}

// compareCase compares every fact the tool states, and for k3s every flag
// it sets, of one case.
func compareCase(t *testing.T, c corpus, e corpusEntry, n *tally) {
	t.Helper()
	tl := toolNamed(c.Tool)
	files := make([]wire.File, 0, len(e.Order))
	for _, name := range e.Order {
		files = append(files, f(name, e.Files[name]))
	}
	held := heldFacts(c.Tool, e.Answer)
	defaults := map[string][]string{}
	if c.Defaults != nil {
		defaults = heldFacts(c.Tool, *c.Defaults)
	}
	for _, fact := range facts {
		if _, ok := tl.lacks[fact]; ok {
			continue
		}
		reply := ext.Within(1<<22).Extract(t, `{"tool": "`+c.Tool+`", "fact": "`+fact+`"}`, files...)
		compareFact(t, e, fact, reply, held[fact], defaults[fact], e.Answer.Error != "", n)
	}
	if c.Tool != toolK3s || e.Answer.Error != "" {
		return
	}
	for flag, want := range e.Answer.Flags {
		reply := ext.Within(1<<22).Extract(t, `{"tool": "k3s", "key": "`+flag+`"}`, files...)
		if reply.Error != nil {
			n.refused++
			continue
		}
		var got []string
		for _, v := range reply.Values {
			if v.NotLiteral {
				got = nil
				break
			}
			got = append(got, *v.Text)
		}
		if got != nil && !slices.Equal(got, want) {
			t.Errorf("%s key %s: the plugin reads %q, k3s holds %q\n%s", e.Name, flag, got, want, show(e))
		}
	}
}

// compareFact holds one fact's reply to what the tool holds.
func compareFact(t *testing.T, e corpusEntry, fact string, reply wire.ExtractReply, held, defaults []string, toolRefused bool, n *tally) {
	t.Helper()
	switch {
	case reply.Error != nil:
		n.refused++
		return
	case toolRefused:
		if len(reply.Values) > 0 {
			n.toolRefused++
		}
		return
	}
	left := slices.Clone(held)
	notLiteral := 0
	for _, v := range reply.Values {
		if v.NotLiteral {
			notLiteral++
			continue
		}
		s := factText(fact, v)
		i := slices.Index(left, s)
		if i < 0 {
			t.Errorf("%s %s: the plugin gives %q, which the tool does not hold; it holds %q\n%s", e.Name, fact, s, held, show(e))
			return
		}
		left = slices.Delete(left, i, i+1)
	}
	var unexplained []string
	for _, s := range left {
		if !slices.ContainsFunc(defaults, func(d string) bool { return plain(d) == plain(s) }) {
			unexplained = append(unexplained, s)
		}
	}
	if len(unexplained) > notLiteral {
		t.Errorf("%s %s: the tool holds %q, which the plugin does not give and which are no defaults; it gives %s\n%s", e.Name, fact, unexplained, shown(reply), show(e))
		return
	}
	if notLiteral > 0 {
		n.partial++
		return
	}
	n.agree++
}

// factText is v as the tools' answers write a fact: its condition, a |,
// and the text, with the key and = before it for a mirror.
func factText(fact string, v wire.Value) string {
	s := *v.Text
	if v.Key != nil && fact == factMirrors {
		s = *v.Key + "=" + s
	}
	if v.Condition != nil {
		s = *v.Condition + "|" + s
	}
	return s
}

// plain is s without its condition.
func plain(s string) string {
	_, after, ok := strings.Cut(s, "|")
	if !ok {
		return s
	}
	return after
}

// heldFacts is each fact the tool holds in a, as cond|text.
func heldFacts(tool string, a toolAnswer) map[string][]string {
	switch tool {
	case toolK3s:
		return flagFacts("", a.Flags)
	case toolK3d:
		out := map[string][]string{}
		for fact, vs := range a.Facts {
			if fact != "args" {
				out[fact] = vs
			}
		}
		for _, x := range a.Facts["args"] {
			cond, arg, ok := strings.Cut(x, "|")
			if !ok {
				cond, arg = "", x
			}
			name, value, _ := strings.Cut(strings.TrimLeft(arg, "-"), "=")
			// k3d's port is the host's, kubeAPI.hostPort; a k3s flag
			// moves the port inside the node.
			for fact, vs := range flagFacts(cond, map[string][]string{name: {value}}) {
				if fact != factPort {
					out[fact] = append(out[fact], vs...)
				}
			}
		}
		out[factVersion] = tags(out[factVersion])
		return out
	case toolKind, toolTalos:
		out := maps(a.Facts)
		out[factVersion] = tags(out[factVersion])
		return out
	case toolMinikube:
		return map[string][]string{factVersion: a.Facts["kubernetes-version"]}
	}
	return maps(a.Facts)
}

// flagFacts is the facts k3s's flags state, each under cond.
func flagFacts(cond string, flags map[string][]string) map[string][]string {
	out := map[string][]string{}
	pre := ""
	if cond != "" {
		pre = cond + "|"
	}
	for fact, flag := range map[string]string{factPodCIDR: "cluster-cidr", factSvcCIDR: "service-cidr", factPort: "https-listen-port", factLabels: "node-label", factTaints: "node-taint"} {
		for _, v := range flags[flag] {
			// k3s keeps a flag's item whole, and joins the labels and the
			// taints with commas into the kubelet's own flags, which split
			// them again, so each part is one the node gets.
			parts := strings.FieldsFunc(v, func(r rune) bool { return r == ',' })
			if fact == factPort {
				parts = []string{v}
			}
			for _, p := range parts {
				out[fact] = append(out[fact], pre+p)
			}
		}
	}
	return out
}

// maps is a copy of m, which the caller may change.
func maps(m map[string][]string) map[string][]string {
	out := make(map[string][]string, len(m))
	for k, v := range m {
		out[k] = slices.Clone(v)
	}
	return out
}

// tags is each cond|image of images as cond|tag, the image's tag as the
// plugin gives it.
func tags(images []string) []string {
	out := make([]string, 0, len(images))
	for _, s := range images {
		cond, image, ok := strings.Cut(s, "|")
		if !ok {
			cond, image = "", s
		}
		tag := imageTag(image)
		if cond != "" {
			tag = cond + "|" + tag
		}
		out = append(out, tag)
	}
	return out
}

// show is the case's files, for a message.
func show(e corpusEntry) string {
	var b strings.Builder
	for _, name := range e.Order {
		b.WriteString("--- " + name + "\n" + e.Files[name] + "\n")
	}
	return b.String()
}
