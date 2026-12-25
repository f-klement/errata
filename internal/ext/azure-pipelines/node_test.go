package azurepipelines

import (
	"strconv"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// A file Azure Pipelines would not read as the plugin does, or that does
// not parse, is an error naming the file and the line. Planted breaks:
// checkKey passing a repeated key; convert following an alias; parseFile
// reading the first of two documents.
func TestAFileThatDoesNotParseIsAnError(t *testing.T) {
	for data, want := range map[string]string{
		"steps: []\nsteps: []\n":        `azure-pipelines.yml:2: the key "steps" is repeated in one mapping, which Azure Pipelines refuses`,
		"a: &x 1\nsteps: *x\n":          "azure-pipelines.yml:2: alias *x: the plugin reads no YAML alias",
		"a: {b: 1}\nc:\n  <<: {b: 2}\n": "azure-pipelines.yml:3: a merge key (<<)",
		"? [a]\n: 1\n":                  "azure-pipelines.yml:1: a key is a mapping, a list or an alias",
		"!!str a: 1\n":                  `azure-pipelines.yml:1: the key "a" carries the tag !!str`,
		"a: [1\n":                       "azure-pipelines.yml: ",
		"a: \"x\u2028y\"\n":             `azure-pipelines.yml:1: holds "\u2028", which YAML reads as a line end`,
		"a: 1\n\xff\n":                  "azure-pipelines.yml: is not UTF-8",
		"just text\n":                   "azure-pipelines.yml:1: the document is no mapping of keys",
		"steps: []\n---\nsteps: []\n":   "azure-pipelines.yml: holds more than one YAML document",
		"a: " + strings.Repeat("[", 1002) + strings.Repeat("]", 1002): "azure-pipelines.yml:1: nested more than 1000 levels deep, the limit",
		"steps: x\n":   "azure-pipelines.yml:1: steps is a scalar, where Azure Pipelines reads a list",
		"steps: [x]\n": "azure-pipelines.yml:1: an item of steps is a scalar, where Azure Pipelines reads a mapping",
	} {
		failsWith(t, read(t, `{"step": "s", "key": "script"}`, data), want)
	}
	failsWith(t, read(t, `{"key": "pool"}`, ""), "holds no stages, jobs, steps or extends")
	failsWith(t, read(t, `{"variable": "V"}`, "variables: [{value: x}]\nsteps: [{script: x}]\n"), "azure-pipelines.yml:1: an item of variables holds no name, group or template")
}

// A file denser than max_bytes allows is refused before it is parsed, by
// the bound the yaml kind uses: one node for every 7 bytes. Planted
// break: checkBytes not counting.
func TestADenseFileIsRefusedBeforeItIsParsed(t *testing.T) {
	data := "pool: {vmImage: [" + strings.Repeat("1,", 100) + "1]}\nsteps: []\n"
	n := nodeCount([]byte(data))
	failsWith(t, ext.Within(n*7-1).Extract(t, `{"key": "pool.vmImage[0]"}`, pipe(data)), "azure-pipelines.yml: may hold")
	same(t, ext.Within(n*7).Extract(t, `{"key": "pool.vmImage[0]"}`, pipe(data)), "azure-pipelines.yml:1=1")
}

// A plain scalar is literal unless Azure's YAML reader types it as a
// boolean, or as a number whose string form may differ from its text; a
// quoted scalar and one tagged !!str are their text, and one under another
// tag is not literal. Planted breaks: scalar reading a quoted 3.10 as
// typed; azureTyped passing 010.
func TestWhichScalarsAreLiteral(t *testing.T) {
	data := `variables:
- {name: a, value: 20.11.1}
- {name: b, value: 3.10}
- {name: c, value: "3.10"}
- {name: d, value: 010}
- {name: e, value: 20}
- {name: f, value: true}
- {name: g, value: yes}
- {name: h, value: 0x1F}
- {name: i, value: !!str 3.10}
- {name: j, value: !custom x}
- {name: k, value: 1e3}
- {name: l, value: ~}
- {name: m}
steps: [{script: x}]
`
	for name, want := range map[string]string{
		"a": "azure-pipelines.yml:2=20.11.1",
		"b": "azure-pipelines.yml:3=3.10 (not literal)",
		"c": "azure-pipelines.yml:4=3.10",
		"d": "azure-pipelines.yml:5=010 (not literal)",
		"e": "azure-pipelines.yml:6=20",
		"f": "azure-pipelines.yml:7=true (not literal)",
		"g": "azure-pipelines.yml:8=yes (not literal)",
		"h": "azure-pipelines.yml:9=0x1F (not literal)",
		"i": "azure-pipelines.yml:10=3.10",
		"j": "azure-pipelines.yml:11=x (not literal)",
		"k": "azure-pipelines.yml:12=1e3 (not literal)",
		"l": "azure-pipelines.yml:13=~ (not literal)",
		"m": "azure-pipelines.yml:14= (not literal)",
	} {
		same(t, read(t, `{"variable": "`+name+`"}`, data), want)
	}
}

// The templates a pipeline includes are bounded as Azure bounds them, and
// a template inserted many times by the items max_bytes allows. Planted
// breaks: insert not counting the depth; spend never refusing.
func TestTemplatesAreBounded(t *testing.T) {
	self := accepttest.File("t.yml", "steps:\n- template: t.yml\n")
	failsWith(t, read(t, `{"step": "s", "key": "script", "templates": ["t.yml"]}`, "steps:\n- template: t.yml\n", self), "templates nest more than 100 levels")
	var files []wire.File
	for i := range 4 {
		next := "t" + strconv.Itoa(i+1) + ".yml"
		files = append(files, accepttest.File("t"+strconv.Itoa(i)+".yml", "steps:\n"+strings.Repeat("- template: "+next+"\n", 40)))
	}
	files = append(files, accepttest.File("t4.yml", "steps: [{script: x}]\n"))
	failsWith(t, ext.Within(1<<16).Extract(t, `{"step": "s", "key": "script", "templates": ["*.yml"]}`, append([]wire.File{pipe("steps: [{template: t0.yml}]\n")}, files...)...), "the templates insert more items than max_bytes allows")
}
