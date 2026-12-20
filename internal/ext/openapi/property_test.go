package openapi

import (
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"

	"pgregory.net/rapid"
)

// gen writes one file line by line, so a test knows the line each value
// stands on.
type gen struct {
	b    strings.Builder
	line int
}

// write adds one line.
func (g *gen) write(s string) { g.b.WriteString(s + "\n"); g.line++ }

// filler adds up to two lines that hold no value: a blank line or a
// comment.
func (g *gen) filler(t *rapid.T) {
	for range rapid.IntRange(0, 2).Draw(t, "filler") {
		g.write(rapid.SampledFrom([]string{"", "# $ref: 'x.yaml'", "   "}).Draw(t, "line"))
	}
}

// Every value lies inside its file, on the line its node stands on in the
// file that writes it, whether the path's Path Item is written in the
// document or in a file of its own that a $ref names, in a directory a
// $ref leaves and comes back to; paths gives each path at its key's line.
// Planted breaks: arrive keeping the $ref's place; selection's add taking
// the operation's line for its operationId.
func TestPropertyEveryValueLiesOnItsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		var d gen
		d.write("openapi: 3.1.0")
		d.filler(t)
		d.write("paths:")
		files := []wire.File{}
		var ids, paths []string
		for i := range rapid.IntRange(1, 4).Draw(t, "paths") {
			n := strconv.Itoa(i)
			d.filler(t)
			d.write("  /p" + n + ":")
			paths = append(paths, "o.yaml:"+strconv.Itoa(d.line)+"=/p"+n+` key paths["/p`+n+`"]`)
			if !rapid.Bool().Draw(t, "ref") {
				d.write("    get:")
				d.write("      summary: s")
				d.filler(t)
				d.write("      operationId: op" + n)
				ids = append(ids, "o.yaml:"+strconv.Itoa(d.line)+"=op"+n+` key paths["/p`+n+`"].get`)
				continue
			}
			d.write("    $ref: 'items/../items/p" + n + ".yaml'")
			var item gen
			item.filler(t)
			item.write("get:")
			item.write("  summary: s")
			item.filler(t)
			item.write("  operationId: \"op" + n + "\"")
			ids = append(ids, "items/p"+n+".yaml:"+strconv.Itoa(item.line)+"=op"+n+` key paths["/p`+n+`"].get`)
			files = append(files, wire.File{Path: "items/p" + n + ".yaml", Data: []byte(item.b.String())})
		}
		d.filler(t)
		files = append([]wire.File{accepttest.File("o.yaml", d.b.String())}, files...)
		for spec, want := range map[string][]string{`{"select": "operation_ids"}`: ids, `{"select": "paths"}`: paths} {
			got := ext.Extract(t, spec, files...)
			for _, v := range got.Values {
				checkOnALine(t, v)
				if !strings.Contains(extracttest.RawLine(fileData(files, v.File), v.Line), *v.Text) {
					t.Fatalf("%s: %q is not on %s:%d", spec, *v.Text, v.File, v.Line)
				}
			}
			if len(want) == 0 {
				continue
			}
			if g := shown(got); strings.Join(g, "\n") != strings.Join(want, "\n") {
				t.Fatalf("%s: got\n%s\nwant\n%s\nfrom\n%s", spec, strings.Join(g, "\n"), strings.Join(want, "\n"), d.b.String())
			}
		}
	})
}

// fileData is the bytes of the file of files named path.
func fileData(files []wire.File, path string) []byte {
	for _, f := range files {
		if f.Path == path {
			return f.Data
		}
	}
	return nil
}
