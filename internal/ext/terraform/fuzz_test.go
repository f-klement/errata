package terraform

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// fuzzSpecs are the specs the fuzz target reads with, one of each fact.
var fuzzSpecs = []string{
	`{"dir": ".", "variable": "v", "var_files": ["x.tfvars.json"]}`,
	`{"dir": ".", "variable": "v", "tool": "opentofu"}`,
	`{"dir": ".", "provider": "hashicorp/aws", "key": "hashes"}`,
	`{"dir": ".", "provider": "hashicorp/aws", "key": "version"}`,
	`{"dir": ".", "provider": "hashicorp/aws", "key": "constraint"}`,
	`{"dir": ".", "module": "m", "key": "source"}`,
	`{"dir": ".", "key": "required_version"}`,
	`{"dir": ".", "key": "backend.a.b"}`,
}

// Whatever the module's files hold and whichever fact errata asks for,
// the plugin replies with a reply errata reads: every value lies on a
// line of a file of the request, as accepttest holds it, with its key;
// and an error names a file of the request, or the tool to set.
func FuzzTerraform(f *testing.F) {
	f.Add(uint8(0), []byte("variable \"v\" {\n  type = number\n  default = \"1.50\"\n}\n"), []byte("v = 1e3\r\n"), []byte(`{"v": "a"}`), []byte(""))
	f.Add(uint8(1), []byte("variable \"v\" {}\n"), []byte("v = \"${a}\"\n"), []byte(`{"v": [1, {"k": null}]}`), []byte(""))
	f.Add(uint8(2), []byte(requiredTF), []byte(""), []byte("{"), []byte("provider \"registry.terraform.io/hashicorp/aws\" {\n  version = \"5.0.0\"\n  hashes = [\"h1:a\", x]\n}\n"))
	f.Add(uint8(4), []byte(requiredTF), []byte("v = \n"), []byte(`{"variable": {"v": {}}}`), []byte("provider {}"))
	f.Add(uint8(6), []byte("terraform {\n  required_version = \"> 1\"\n}\n"), []byte("# a\rb\n"), []byte(`[[[[1e999999]]]]`), []byte(""))
	f.Add(uint8(7), []byte("terraform {\n  backend \"s3\" {\n    a {\n      b = 1\n    }\n  }\n}\n"), []byte(""), []byte(`"é"`), []byte(""))
	f.Fuzz(func(t *testing.T, which uint8, tf, tfvars, js, lock []byte) {
		spec := fuzzSpecs[int(which)%len(fuzzSpecs)]
		fs := []wire.File{
			{Path: "main.tf", Data: tf}, {Path: "terraform.tfvars", Data: tfvars}, {Path: "x.tfvars.json", Data: js},
			{Path: "b.tf.json", Data: js}, {Path: "main.tofu", Data: tfvars}, {Path: lockName, Data: lock},
		}
		reply := ext.Extract(t, spec, fs...)
		if reply.Error != nil && !namesAFile(*reply.Error, fs) {
			t.Fatalf("the error %q names no file", *reply.Error)
		}
		for _, v := range reply.Values {
			if v.Line < 1 || v.Key == nil {
				t.Fatalf("the value %s lies on line 0, or lacks its key", accepttest.JSON(v))
			}
		}
	})
}

// namesAFile reports whether msg starts with the path of one of fs.
func namesAFile(msg string, fs []wire.File) bool {
	for _, f := range fs {
		if strings.HasPrefix(msg, f.Path+":") {
			return true
		}
	}
	return false
}
