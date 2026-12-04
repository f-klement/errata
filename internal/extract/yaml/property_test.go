package yaml

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/extract/extracttest"
)

func TestPropertyYAMLValuesSitAtTheirLine(t *testing.T) {
	root := t.TempDir()
	rapid.Check(t, func(t *rapid.T) {
		doc := extracttest.GenDoc(t, 3, "")
		data, err := yaml.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		extracttest.CheckLeaves(t, build, root, "f.yaml", data, doc, func(p string) Spec { return Spec{File: "f.yaml", Path: p} })
	})
}

// A document whose scalars rapid tags !Ref, and whose mappings and
// sequences it tags !If, or not, reads each scalar once, with its text, at
// a line of the file that holds it, not literal exactly where it is tagged
// or below a tagged collection. Planted breaks: unknownTag always false;
// convert not passing the mark down.
func TestPropertyYAMLTaggedValuesSitAtTheirLine(t *testing.T) {
	root := t.TempDir()
	rapid.Check(t, func(t *rapid.T) {
		var n yaml.Node
		if err := n.Encode(extracttest.GenDoc(t, 3, "")); err != nil {
			t.Fatal(err)
		}
		tagged := map[string]bool{}
		tagLeaves(t, &n, "$", false, tagged)
		data, err := yaml.Marshal(&n)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "f.yaml"), data, 0o600); err != nil {
			t.Fatal(err)
		}
		fileLines := strings.Split(string(data), "\n")
		for path, want := range tagged {
			got := extracttest.MustExtract(t, build, Spec{File: "f.yaml", Path: path}, root)
			if len(got) != 1 || got[0].NotLiteral != want {
				t.Fatalf("%s: got %+v, want one value, not literal %t\n%s", path, got, want, data)
			}
			extracttest.CheckLine(t, got[0], fileLines, data)
			if !strings.Contains(fileLines[got[0].At.Line-1], got[0].Text) {
				t.Fatalf("%s: line %d is %q, which does not hold %q\n%s", path, got[0].At.Line, fileLines[got[0].At.Line-1], got[0].Text, data)
			}
		}
	})
}

// tagLeaves tags each scalar value under n !Ref, and each mapping or
// sequence !If, or leaves it, as rapid draws, and records in tagged whether
// the scalar at each path is tagged or below a tagged collection (under).
func tagLeaves(t *rapid.T, n *yaml.Node, path string, under bool, tagged map[string]bool) {
	switch n.Kind {
	case yaml.MappingNode:
		under = tagNode(t, n, "!If", path) || under
		for i := 0; i+1 < len(n.Content); i += 2 {
			tagLeaves(t, n.Content[i+1], path+"['"+n.Content[i].Value+"']", under, tagged)
		}
	case yaml.SequenceNode:
		under = tagNode(t, n, "!If", path) || under
		for i, item := range n.Content {
			tagLeaves(t, item, path+"["+strconv.Itoa(i)+"]", under, tagged)
		}
	case yaml.ScalarNode:
		tagged[path] = tagNode(t, n, "!Ref", path) || under
	default:
		// Encode makes no document or alias node below the root it returns.
	}
}

// tagNode tags n tag, or leaves it, as rapid draws, and reports which.
func tagNode(t *rapid.T, n *yaml.Node, tag, path string) bool {
	if rapid.Bool().Draw(t, "tag "+path) {
		n.Tag = tag
		return true
	}
	return false
}
