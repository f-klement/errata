package dockerbuild

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// Whatever a bake file holds, read as HCL or as JSON beside an override,
// and whatever target, variable and key errata asks for, the plugin
// replies with a reply errata reads, and every value lies inside its
// file, on a line from 1 to its last. An error names a file.
func FuzzBake(f *testing.F) {
	f.Add([]byte(bakeHCL), []byte("target \"app\" {\n  tags = [\"x\"]\n}\n"), false, "target", "app", "tags[*]")
	f.Add([]byte(`{"variable": {"T": {"default": "1"}}, "target": {"a": {"args": {"X": "${T}"}, "inherits": ["b"]}, "b": {"tags": ["${T}"]}}}`), []byte(""), true, "target", "*", "args[*]")
	f.Add([]byte("A = \"x\"\nvariable \"B\" {\n  type = list(string)\n  default = [\"${A}\", 1]\n}\n"), []byte("B = 2"), false, "variable", "*", "")
	f.Add([]byte("variable \"N\" {\n  type = number\n  default = \"x\"\n}\ntarget \"t\" {\n  args = { n = -N }\n}\n"), []byte(""), false, "target", "t", "args.n")
	f.Fuzz(func(t *testing.T, bake, override []byte, isJSON bool, field, name, key string) {
		spec := map[string]string{field: name}
		if key != "" {
			spec["key"] = key
		}
		raw, err := json.Marshal(spec)
		if err != nil {
			return
		}
		b := ext.Build(t, string(raw))
		if b.Error != nil {
			return
		}
		path := "docker-bake.hcl"
		if isJSON {
			path = "docker-bake.json"
		}
		files := []wire.File{{Path: path, Data: bake}, {Path: "docker-bake.override.hcl", Data: override}}
		reply := ext.Within(1<<20).ExtractBuilt(t, b, files...)
		namesAFile(t, reply, files)
		insideItsFile(t, reply, files...)
	})
}

// Whatever a Dockerfile and the .dockerignore beside it hold, and whatever
// directive or ignored mode errata asks for, the plugin replies with a
// reply errata reads, and every value lies inside its file, on a line from
// 1 to its last. An error names a file.
func FuzzDockerfile(f *testing.F) {
	f.Add([]byte("# syntax=docker/dockerfile:1\n# escape=`\nFROM a\nARG D=src\nCOPY ${D} *.go /\n"), []byte("src\n!src/keep\n"), "directive", "*")
	f.Add([]byte("#!/bin/x\n# check=skip=all\nFROM a\nCOPY <<EOF /x\nhi\nEOF\nADD https://x/y /z\n"), []byte("\uFEFF# c\n**/*.go\n"), "ignored", "copies")
	f.Add([]byte("FROM a\r\nCOPY a\\\r\n b /\r\n"), []byte("a\r\n/b/**\r\n"), "ignored", "patterns")
	f.Fuzz(func(t *testing.T, dockerfile, ignore []byte, field, name string) {
		raw, err := json.Marshal(map[string]string{field: name})
		if err != nil {
			return
		}
		b := ext.Build(t, string(raw))
		if b.Error != nil {
			return
		}
		files := []wire.File{{Path: "Dockerfile", Data: dockerfile}, {Path: ".dockerignore", Data: ignore}}
		if name == "patterns" {
			files = files[1:]
		}
		reply := ext.Within(1<<20).ExtractBuilt(t, b, files...)
		namesAFile(t, reply, files)
		insideItsFile(t, reply, files...)
	})
}

// namesAFile fails t unless an error reply names one of files.
func namesAFile(t *testing.T, reply wire.ExtractReply, files []wire.File) {
	t.Helper()
	if reply.Error == nil {
		return
	}
	for _, f := range files {
		if strings.Contains(*reply.Error, f.Path) {
			return
		}
	}
	t.Fatalf("the error %q names no file", *reply.Error)
}
