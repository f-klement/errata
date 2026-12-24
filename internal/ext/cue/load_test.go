package cue

import (
	"strings"
	"testing"

	"cuelang.org/go/cue/parser"
)

// The guard parses only a source the loader gives it: the parser reads a
// file it is given none for from the machine, by name. Planted break:
// parse without its check, which read this package's own load.go.
func TestTheGuardParsesNoFileOfTheMachine(t *testing.T) {
	g := &guard{files: map[string]parsed{}}
	if _, err := g.parse("load.go", nil, parser.NewConfig()); err == nil || !strings.Contains(err.Error(), "errata reads no file of the machine") {
		t.Fatalf("got %v, want the parse refused", err)
	}
	if f, err := g.parse("x.cue", []byte{}, parser.NewConfig()); err != nil || f == nil {
		t.Fatalf("got %v, want an empty source parsed", err)
	}
}

// What the guard records of a file is what its parses saw together,
// whichever order the loader parses it in: a parse of the imports alone
// sees the file's @if, and only the whole file's sees a field's @embed.
// Planted break: a later parse replacing an earlier one that saw more.
func TestTheGuardRecordsEveryParseOfAFile(t *testing.T) {
	src := []byte("@if(debug)\n\npackage p\n\nv: _ @embed(file=\"x.json\")\n")
	whole, head := parser.NewConfig(), parser.NewConfig().Apply(parser.ImportsOnly)
	for _, order := range [][]parser.Config{{whole, head}, {head, whole}} {
		g := &guard{files: map[string]parsed{}}
		for _, cfg := range order {
			if _, err := g.parse("x.cue", src, cfg); err != nil {
				t.Fatal(err)
			}
		}
		p, _ := g.file("x.cue")
		if p.pkg != "p" || p.tagged != "@if(debug)" || p.refused == nil || !strings.Contains(p.refused.Error(), "@embed") {
			t.Errorf("got %+v, want package p, tagged by @if(debug) and refused for @embed", p)
		}
	}
}
