package taskrunner

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// fuzzRead reads the spec of f's name over a root file data and one file
// it may import, as context, and checks each value: its file is one of
// the two, its line lies inside that file, and the line names the name,
// as every line the kind gives a value at does but an alias's.
func fuzzRead(t *testing.T, f format, name, in string, root, other []byte) {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{"format": f, "var": name, "context": []string{"inc"}})
	if in != "" {
		raw, _ = json.Marshal(map[string]any{"format": f, "var": name, "in": in, "context": []string{"inc"}})
	}
	b := buildOne(t, string(raw))
	if b.Error != nil {
		return
	}
	files := []wire.File{{Path: oracleRoots[f], Data: root}, {Path: "inc", Data: other}}
	out := respond(t, wire.ExtractRequest{Protocol: wire.Protocol, Op: wire.OpExtract, Spec: b.Spec, Files: files, Values: map[string][]wire.Value{}, MaxBytes: 1 << 20})
	var reply wire.ExtractReply
	if err := wire.Decode(out, &reply); err != nil {
		t.Fatalf("errata refuses the reply %s: %v", out, err)
	}
	for _, v := range reply.Values {
		checkOnItsLine(t, v, files, name)
	}
}

// checkOnItsLine fails the test unless v lies inside one of files, on a
// line that names name, as the file holds it.
func checkOnItsLine(t tb, v wire.Value, files []wire.File, name string) {
	t.Helper()
	for _, f := range files {
		if f.Path != v.File {
			continue
		}
		lines := bytes.Count(f.Data, []byte("\n")) + 1
		if v.Line < 1 || v.Line > lines {
			t.Fatalf("the value %q is at %s:%d, outside its %d lines", *v.Text, v.File, v.Line, lines)
		}
		// A YAML alias keeps its anchor's line, which names the anchor's
		// key.
		if line := extracttest.RawLine(f.Data, v.Line); !strings.Contains(line, name) && !bytes.Contains(f.Data, []byte("*")) {
			t.Fatalf("the value %q of %s is at %s:%d, %q, which does not name it", *v.Text, name, v.File, v.Line, line)
		}
		return
	}
	t.Fatalf("the value %q is in %s, which the request does not hold", *v.Text, v.File)
}

func FuzzJust(f *testing.F) {
	f.Add([]byte("set allow-duplicate-variables\nimport 'inc'\nv := '1'\nb p=\"x\\ty\" *r='z':\n  echo {{p}}\n"), []byte("v := '''\n  a\n'''\n"), "v", "")
	f.Add([]byte("[linux]\nb p=('q'):\n  #!/bin/sh\n    {{{{x}}\nalias c := b\n"), []byte(""), "p", "c")
	f.Add([]byte("v := if HEX == 'x' { `echo` } else { x'~/a' / env('A') }\n"), []byte("w := v\n"), "v", "")
	f.Fuzz(func(t *testing.T, root, other []byte, name, in string) {
		fuzzRead(t, formatJust, name, in, root, other)
	})
}

func FuzzTask(f *testing.F) {
	f.Add([]byte("version: '3'\nvars:\n  V: '1'\nincludes:\n  i:\n    taskfile: ./inc\n    vars: {W: x}\ntasks:\n  b:\n    vars:\n      V: |\n        two\n"), []byte("version: '3'\nvars:\n  W: inc\ntasks:\n  t: {}\n"), "V", "b")
	f.Add([]byte("version: 3\nenv:\n  E: {sh: echo}\ndotenv: [a]\n"), []byte(""), "E", "")
	f.Add([]byte("version: '3'\nvars:\n  A: &a 1\n  B: *a\n"), []byte(""), "B", "")
	f.Fuzz(func(t *testing.T, root, other []byte, name, in string) {
		fuzzRead(t, formatTask, name, in, root, other)
	})
}

func FuzzNinja(f *testing.F) {
	f.Add([]byte("v = 1\ninclude inc\nrule r\n  command = $v\nbuild o: r i\n  v = edge$ x\nv = 2\n"), []byte("v = inc\n"), "v", "o")
	f.Add([]byte("ninja_required_version = 1.10\nsubninja inc\nv = a$\n  b\n"), []byte("v = sub\nbuild $v: phony\n"), "v", "")
	f.Add([]byte("rule r\n  command = c\n  description = $out\nbuild ./a//b: r\r\n"), []byte(""), "description", "a/b")
	f.Fuzz(func(t *testing.T, root, other []byte, name, in string) {
		fuzzRead(t, formatNinja, name, in, root, other)
	})
}
