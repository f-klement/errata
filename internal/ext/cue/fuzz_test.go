package cue

import (
	"strings"
	"testing"
	"time"

	"cuelang.org/go/cue/parser"
	"cuelang.org/go/cue/scanner"
	"cuelang.org/go/cue/token"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// fuzzBytes is the most bytes a fuzz input's file holds.
const fuzzBytes = 160

// evaluable reports whether code is CUE a fuzz target may evaluate: short,
// and with no comprehension, so no input runs on past the target's
// deadline into the inputs after it.
func evaluable(code []byte) bool {
	return len(code) <= fuzzBytes && !strings.Contains(string(code), "for")
}

// Whatever the entry's file and the package it imports hold, and whatever
// the path, the reply is one errata takes: each value in a file sent, on a
// line the file has.
func FuzzExtract(f *testing.F) {
	f.Add([]byte("package p\nimport \"ex.com/m/l\"\na: l.b\nc: {d: [1, \"y\"]}\n"), []byte("package l\nb: 1\n"), "c.d[*]")
	f.Add([]byte("package p\na: [{n: \"x\", v: 1}, {n: \"y\", v: 2}]\n"), []byte(""), "a[?@.n == 'y'].v")
	f.Add([]byte("package p\r a: 1,\r b: 2\n"), []byte(""), "b")
	f.Add([]byte("package p\na: *1 | int @tag(a)\n"), []byte(""), "a")
	f.Add([]byte("package p\n#D: {x: int}\nv: #D & {x: 3}\n_h: 1\no?: 2\n"), []byte(""), "[*]")
	f.Add([]byte("package p\na: \"\\(b)-x\"\nb: 1 & 2\nc: 1e3\n"), []byte(""), "c")
	f.Fuzz(func(t *testing.T, main, lib []byte, path string) {
		if !evaluable(main) || !evaluable(lib) {
			t.Skip()
		}
		defer func(d time.Duration) { deadline = d }(deadline)
		deadline = 2 * time.Second
		defer settle(t)
		b := ext.Build(t, specOf(path, opts{imports: []string{"m/l"}}))
		if b.Error != nil {
			return
		}
		ext.Within(1<<16).WithNotDirs("m/cue.mod/module.cue").ExtractBuilt(t, b,
			wire.File{Path: "m/cue.mod/module.cue", Data: []byte(modFileText)},
			wire.File{Path: "m/m.cue", Data: main},
			wire.File{Path: "m/l/l.cue", Data: lib})
	})
}

// Whatever a file holds, the guard decides without failing, and a file it
// passes holds no @extern or @embed attribute anywhere, as CUE's scanner
// finds them, and one it passes as untagged no @if or @tag.
func FuzzGuard(f *testing.F) {
	f.Add([]byte("@extern(embed)\npackage p\nv: _ @embed(file=x.json)\n"))
	f.Add([]byte("package p\nl: [ for x in [1] let y = x @embed(a) {y} ]\n"))
	f.Add([]byte("@if(debug)\npackage p\na: {b: 1 @tag(b)}\n"))
	f.Add([]byte("package p\na: [1 @ embed(x)]\n"))
	f.Fuzz(func(t *testing.T, code []byte) {
		file, err := parser.ParseFile("f.cue", code, parser.ParseComments)
		if err != nil || file == nil {
			return
		}
		p := inspect(file)
		var s scanner.Scanner
		s.Init(token.NewFile("f.cue", 0, len(code)), code, nil, scanner.ScanComments)
		for {
			_, tok, lit := s.Scan()
			if tok == token.EOF {
				break
			}
			if tok != token.ATTRIBUTE {
				continue
			}
			key := strings.TrimSpace(strings.SplitN(strings.TrimPrefix(lit, "@"), "(", 2)[0])
			if (key == "extern" || key == "embed") && p.refused == nil {
				t.Fatalf("the guard passed %s in %q", lit, code)
			}
			if (key == "if" || key == "tag") && p.tagged == "" {
				t.Fatalf("the guard saw no tag in %s of %q", lit, code)
			}
		}
	})
}
