package codeowners

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// testdata/gitlab-cases.json is 8294 CODEOWNERS files, each with a path, a
// required flag and the owners GitLab's own parser at 2c21494d gives the
// path, as owner|section (testdata/gitlab-cases.rb writes it and says how
// to run it): 2000 of named forms, 3000 of random characters, 3000 of
// composed patterns under optional and approval headers, and the bounds
// of each owner pattern, a character on each side of each range end, and
// section names Unicode folds. 1572 give an owner. The plugin gives each
// path the same owners, in the same order, each keyed by its section. The
// test passes over the 389 paths errata refuses, which hold a . or ..
// name. Planted breaks, each failing cases: maxLocal at 99, maxDomain at
// 254, maxAncestors at 19, maxNameLen at 255, validName passing a .atom,
// role taking an s but no S after a role, startsReference ignoring a @
// before it, splitEntry ignoring a \ before a blank, required never
// leaving out an optional section, isWordByte without z, Z, 9 or _ (each
// its own plant), skipApprovals without its blanks or 9, isOwnerByte
// without /.
func TestGitLabReadsAsGitLabsParser(t *testing.T) {
	data, err := os.ReadFile("testdata/gitlab-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Cases [][4]json.RawMessage `json:"cases"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	var wrong []string
	refused := 0
	for _, raw := range doc.Cases {
		var c struct {
			text, path string
			required   bool
			want       []string
		}
		for i, v := range []any{&c.text, &c.path, &c.required, &c.want} {
			if err := json.Unmarshal(raw[i], v); err != nil {
				t.Fatal(err)
			}
		}
		if checkPath(c.path) != nil {
			refused++
			continue
		}
		s := spec{path: c.path, forge: gitlab, required: c.required}
		got, ok := ownersAndSections(s.resolve([]wire.File{accepttest.File("CODEOWNERS", c.text)}, 1<<20))
		if !ok || strings.Join(got, ",") != strings.Join(c.want, ",") {
			wrong = append(wrong, c.path+" in "+c.text+": got "+strings.Join(got, ",")+", want "+strings.Join(c.want, ","))
		}
	}
	if len(doc.Cases) != 8294 || refused != 389 || len(wrong) > 0 {
		t.Fatalf("%d cases, %d refused, %d wrong, the first: %q", len(doc.Cases), refused, len(wrong), wrong[:min(len(wrong), 5)])
	}
}

// ownersAndSections are the values of r as owner|section, a value with no
// key in GitLab's default section, and false when r is an error.
func ownersAndSections(r wire.ExtractReply) ([]string, bool) {
	if r.Error != nil {
		return []string{"error: " + *r.Error}, false
	}
	var out []string
	for _, v := range r.Values {
		sec := defaultSection
		if v.Key != nil {
			sec = *v.Key
		}
		out = append(out, *v.Text+"|"+sec)
	}
	return out, true
}
