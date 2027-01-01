package aspnetcore

import (
	"bytes"
	"slices"
	"testing"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// fuzzSpecs are the entries the fuzz target reads its files with, one of
// each way of reading.
var fuzzSpecs = []string{
	specOf(), specOf("environment", "Development", "key", "a"), specOf("path", "a[0]"),
	specOf("profile", "p"), specOf("profile", "p", "connection_string", "db"),
	specOf("connection_string", "db", "part", "host"), specOf("launch", "urls"),
	specOf("launch", "ports"), specOf("launch", "variables", "profile", "p"),
}

// Whatever appsettings.json, the environment's file and launchSettings.json
// hold, the plugin replies with a reply errata reads, and each value lies
// on a line of one of the files sent: from 1 to its last as errata counts
// lines. A value is marked not literal only with a profile, whose
// arguments and %NAME%s errata cannot see. parseConnection never panics,
// and a string it reads gives each keyword once. Planted break: value
// putting each value a line below its own, which the first seed fails.
func FuzzAspnetcore(f *testing.F) {
	f.Add([]byte("{\"a\": [1, {\"b\": null}], // c\n \"ConnectionStrings\": {\"db\": \"Host=h:1;Database=d\"},}"),
		[]byte("{\"A\":\n1}"), []byte(launch), uint8(0))
	f.Add([]byte("\xef\xbb\xbf{\"a\":\"x\"}"), []byte("{\"a\":{}}"),
		[]byte(`{"profiles":{"p":{"commandName":"Project","applicationUrl":"http://[::1]:5;https://h","environmentVariables":{"a":"%X%","CUSTOMCONNSTR_db":"Server=s,9"}}}}`), uint8(3))
	f.Add([]byte("{\"a\":[]}"), []byte("{"), []byte(`{"profiles":{"p":{"commandName":"Project","commandLineArgs":"--a=1"}}}`), uint8(4))
	f.Fuzz(func(t *testing.T, app, env, launchData []byte, which uint8) {
		spec := fuzzSpecs[int(which)%len(fuzzSpecs)]
		files := []wire.File{{Path: "appsettings.json", Data: app}, {Path: "appsettings.Development.json", Data: env},
			{Path: "appsettings.Production.json", Data: env}, {Path: "Properties/launchSettings.json", Data: launchData}}
		if bytes.Contains([]byte(spec), []byte("launch")) {
			files = []wire.File{files[3]}
		}
		reply := ext.Within(1<<20).Extract(t, spec, files...)
		for _, v := range reply.Values {
			i := slices.IndexFunc(files, func(f wire.File) bool { return f.Path == v.File })
			if i < 0 || v.Line < 1 || v.Line > len(lineend.Starts(files[i].Data)) {
				t.Fatalf("%s: the value %+v lies on no line of the files sent", spec, v)
			}
			if v.NotLiteral && !bytes.Contains([]byte(spec), []byte(`"profile"`)) && !bytes.Contains([]byte(spec), []byte("launch")) {
				t.Fatalf("%s: the value %+v is not literal, and the entry reads no profile", spec, v)
			}
		}
		pairs, err := parseConnection(string(app))
		if err == nil {
			seen := map[string]bool{}
			for _, p := range pairs {
				if seen[p.key] || p.key == "" {
					t.Fatalf("parseConnection(%q) gives the keyword %q twice or empty", app, p.key)
				}
				seen[p.key] = true
			}
		}
	})
}
