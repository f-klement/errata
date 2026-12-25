package terraform

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// propertyLayers are the files of the property's module in Terraform's
// order of precedence, the default's first and the var files last, as
// the spec lists them.
var propertyLayers = []string{"main.tf", "terraform.tfvars", "terraform.tfvars.json", "A.auto.tfvars", "a.auto.tfvars.json", "b.auto.tfvars", "envs/2.tfvars", "envs/1.tfvars.json"}

// Every value lies inside its file, on the line its expression starts on,
// and comes from the last layer in Terraform's order that sets the
// variable, whatever the layers hold around it: blank lines, comments
// that hold a lone CR, which ends a line for errata and not for HCL, CRLF
// and LF line ends, other variables, and files sent in any order. The
// oracle counts the line of the offset each value was written at with
// lineend, as every built in reader counts lines.
func TestPropertyTheLastLayerSetsTheValueAtItsLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		var fs []wire.File
		want := "no value"
		for i, name := range propertyLayers {
			sets := i == 0 && rapid.Bool().Draw(t, "default") || i > 0 && rapid.IntRange(0, 2).Draw(t, "sets "+name) == 0
			if i > 0 && i < 6 && !sets && !rapid.Bool().Draw(t, "holds "+name) {
				continue
			}
			data, at := layerFile(t, name, i, sets)
			fs = append(fs, wire.File{Path: "m/" + name, Data: []byte(data)})
			if sets {
				want = "m/" + name + ":" + strconv.Itoa(lineend.Line([]byte(data), at)) + "=L" + strconv.Itoa(i)
			}
		}
		perm := rapid.Permutation(fs).Draw(t, "order")
		got := read(t, `{"dir": "m", "variable": "v", "var_files": ["envs/2.tfvars", "envs/1.tfvars.json"]}`, perm...)
		if want == "no value" && strings.HasPrefix(got, "no value: ") {
			return
		}
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})
}

// layerFile is the file name, the i-th layer, and the offset of v's
// value in it when sets says it sets v: main.tf declares v and u, and a
// tfvars file sets u and maybe v, each between blank lines and comments,
// a JSON file between blank lines alone. The var files are always there,
// since Terraform refuses a -var-file that is not.
func layerFile(t *rapid.T, name string, i int, sets bool) (string, int) {
	nl := rapid.SampledFrom([]string{"\n", "\r\n"}).Draw(t, "line end")
	pad := func() string {
		return rapid.SampledFrom([]string{"", nl, "# a\rb" + nl, "/* x\ry */" + nl + nl}).Draw(t, "pad")
	}
	value := strconv.Quote("L" + strconv.Itoa(i))
	var b strings.Builder
	at := -1
	switch {
	case name == "main.tf":
		b.WriteString(pad() + "variable \"u\" {}" + nl + pad() + "variable \"v\" {" + nl + pad())
		if sets {
			b.WriteString("  default = ")
			at = b.Len()
			b.WriteString(value + nl)
		}
		b.WriteString("}" + nl)
	case strings.HasSuffix(name, ".json"):
		b.WriteString("{" + nl + "  \"u\": 1")
		if sets {
			b.WriteString("," + nl + rapid.SampledFrom([]string{"", nl}).Draw(t, "blank") + "  \"v\": ")
			at = b.Len()
			q, _ := json.Marshal("L" + strconv.Itoa(i))
			b.Write(q)
		}
		b.WriteString(nl + "}" + nl)
	default:
		b.WriteString(pad() + "u = 1" + nl + pad())
		if sets {
			b.WriteString("v = ")
			at = b.Len()
			b.WriteString(value + nl + pad())
		}
	}
	return b.String(), at
}
