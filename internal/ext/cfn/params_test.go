package cfn

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// stack is a template whose Size property Refs a parameter with a default
// and whose Name Refs one without.
const stack = `Parameters:
  Size:
    Type: String
    Default: small
  Name:
    Type: String
  Ami:
    Type: AWS::SSM::Parameter::Value<String>
Resources:
  R:
    Type: AWS::S3::Bucket
    Properties:
      Size: !Ref Size
      Name: !Ref Name
      Ami: !Ref Ami
`

// withParams reads R's properties in stack with the parameter files
// files, named in parameters, in config_env env when it is not "".
func withParams(t *testing.T, env string, files ...wire.File) []string {
	t.Helper()
	var names []string
	for _, f := range files {
		names = append(names, `"`+f.Path+`"`)
	}
	spec := `{"resource": "R", "key": "Properties[*]", "parameters": [` + strings.Join(names, ", ") + `]`
	if env != "" {
		spec += `, "config_env": "` + env + `"`
	}
	return shown(ext.Extract(t, spec+"}", append([]wire.File{accepttest.File("template.yaml", stack)}, files...)...))
}

// A parameter file the rule names sets the value a Ref of a parameter
// gives, at that value's line in it, over the template's default and in
// place of a missing one: the CLI's JSON list, and samconfig.toml's
// parameter_overrides in the environment config_env names, from its
// deploy command or else its global one. A value a deploy keeps from the
// last, and one of an SSM type, is not literal. Planted breaks:
// resolveRef preferring the default; cliParam reading UsePreviousValue as
// a value; samconfigParams reading no global table; unvouched checked
// after the override.
func TestAParameterFileSetsWhatARefGives(t *testing.T) {
	cli := accepttest.File("params.json", `[
  {"ParameterKey": "Size", "ParameterValue": "large"},
  {"ParameterKey": "Name", "ParameterValue": "logs"},
  {"ParameterKey": "Ami", "ParameterValue": "ami-1"}
]`)
	if got, want := withParams(t, "", cli), []string{
		"params.json:2=large key Size when Resources.R.Properties.Size",
		"params.json:3=logs key Name when Resources.R.Properties.Name",
		`template.yaml:15={"Ref": "Ami"} (not literal) key Ami when Resources.R.Properties.Ami`,
	}; strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("the CLI's list: got\n  %s", strings.Join(got, "\n  "))
	}
	previous := accepttest.File("params.json", `[{"ParameterKey": "Size", "UsePreviousValue": true}]`)
	if got := withParams(t, "", previous); got[0] != `template.yaml:13={"Ref": "Size"} (not literal) key Size when Resources.R.Properties.Size` {
		t.Errorf("UsePreviousValue: got %s", got[0])
	}
	sam := accepttest.File("samconfig.toml", `version = 0.1
[default.deploy.parameters]
stack_name = "app"
parameter_overrides = "Size=medium Name=\"my logs\""

[prod.global.parameters]
parameter_overrides = [
  "Size=huge",
  "Name=prodlogs",
]
`)
	for env, want := range map[string]string{
		"":     "samconfig.toml:4=medium key Size when Resources.R.Properties.Size|samconfig.toml:4=my logs key Name when Resources.R.Properties.Name",
		"prod": "samconfig.toml:8=huge key Size when Resources.R.Properties.Size|samconfig.toml:9=prodlogs key Name when Resources.R.Properties.Name",
		"dev":  `template.yaml:4=small key Size when Resources.R.Properties.Size|template.yaml:14={"Ref": "Name"} (not literal) key Name when Resources.R.Properties.Name`,
	} {
		if got := strings.Join(withParams(t, env, sam)[:2], "|"); got != want {
			t.Errorf("samconfig.toml in %q: got %s, want %s", env, got, want)
		}
	}
}

// A parameter file errata cannot read as the deploy reads it is refused,
// naming the file and the line, rather than read in part. Planted
// breaks, each its row's: readParamFile taking any extension; cliParam
// taking an unknown key; isString passing a number as the ParameterKey;
// overrideToken taking a value with a backslash;
// tokens taking a string of many lines; covers missing an inline table
// above the table; readOverrides taking a parameter two files set.
func TestAParameterFileErrataCannotReadIsRefused(t *testing.T) {
	for _, c := range []struct {
		name, data, want string
	}{
		{"params.yaml", "Size: x", "params.yaml: a parameter file is the CLI's JSON list"},
		{"params.json", `{"Size": "x"}`, "params.json:1: is no list"},
		{"params.json", `[{"ParameterKey": "Size", "Value": "x"}]`, `params.json:1: the key "Value" is none of ParameterKey`},
		{"params.json", `[{"ParameterKey": "Size"}]`, `the parameter "Size" has no ParameterValue string`},
		{"params.json", `[{"ParameterKey": "Size", "ParameterValue": 3}]`, `the parameter "Size" has no ParameterValue string`},
		{"params.json", `[{"ParameterValue": "x"}]`, "params.json:1: an item has no ParameterKey string"},
		{"params.json", `[{"ParameterKey": 1, "ParameterValue": "x"}]`, "params.json:1: an item has no ParameterKey string"},
		{"params.json", `[1]`, "params.json:1: an item of the list is no object"},
		{"params.json", `[{"ParameterKey": "Size", "ParameterKey": "Name"}]`, `the key "ParameterKey" is repeated`},
		{"params.json", `[`, "is not JSON in UTF-8"},
		{"samconfig.toml", "[default.deploy.parameters]\nparameter_overrides = \"Size=a\\\\b\"\n", `samconfig.toml:2: parameter_overrides holds "Size=a\\b"`},
		{"samconfig.toml", "[default.deploy.parameters]\nparameter_overrides = \"Size='a b'\"\n", `holds "Size='a b'"`},
		{"samconfig.toml", "[default.deploy.parameters]\nparameter_overrides = \"Size=\\\"a\"\n", `holds "Size=\"a"`},
		{"samconfig.toml", "[default.deploy.parameters]\nparameter_overrides = \"Size=a,Name=b\"\n", `holds "Size=a,Name=b"`},
		{"samconfig.toml", "[default.deploy.parameters]\nparameter_overrides = \"ParameterKey=Size\"\n", "written as ParameterKey=...,ParameterValue=..."},
		{"samconfig.toml", "[default.deploy.parameters]\nparameter_overrides = \"\"\"\nSize=a\"\"\"\n", "samconfig.toml:2: parameter_overrides is a string of many lines"},
		{"samconfig.toml", "[default.deploy.parameters]\nparameter_overrides = 3\n", "parameter_overrides is no string nor list of strings"},
		{"samconfig.toml", "[default.deploy.parameters]\nparameter_overrides = [3]\n", "samconfig.toml:2: an item of parameter_overrides is no string"},
		{"samconfig.toml", "[default]\ndeploy = {parameters = {parameter_overrides = \"Size=a\"}}\n", `samconfig.toml:2: "default"."deploy". is an inline table`},
		{"samconfig.toml", "[[default.deploy.parameters]]\nparameter_overrides = \"Size=a\"\n", "is an array of tables"},
		{"samconfig.toml", "[default.deploy.parameters]\na = 1\n[default.deploy.parameters]\n", "samconfig.toml:3: the table"},
		{"samconfig.toml", "[default.deploy.parameters]\nparameter_overrides = \"Size=a\"\nparameter_overrides = \"Size=b\"\n", "samconfig.toml:3: the key"},
		{"samconfig.toml", "[default.deploy.parameters\n", "samconfig.toml: "},
	} {
		got := withParams(t, "", accepttest.File(c.name, c.data))
		if len(got) != 1 || !strings.HasPrefix(got[0], "error: ") || !strings.Contains(got[0], c.want) {
			t.Errorf("%s %q: got %q, want an error with %q", c.name, c.data, got, c.want)
		}
	}
	two := withParams(t, "", accepttest.File("a.json", `[{"ParameterKey": "Size", "ParameterValue": "x"}]`), accepttest.File("b.json", `[{"ParameterKey": "Size", "ParameterValue": "y"}]`))
	if len(two) != 1 || !strings.Contains(two[0], `b.json:1: sets the parameter "Size", which a.json sets too`) {
		t.Errorf("two files: got %q", two)
	}
	failsWith(t, ext.Extract(t, `{"resource": "R", "key": "Type", "parameters": ["./missing.json"]}`, accepttest.File("template.yaml", stack)),
		`parameters names "missing.json", which is none of the entry's files`)
}

// A dotted key and an inline table beside the table parameter_overrides
// is read from are read as TOML reads them; only one that may hold it is
// refused. Planted break: covers taking every inline table.
func TestASamconfigReadsDottedKeys(t *testing.T) {
	sam := accepttest.File("samconfig.toml", "[default]\ndeploy.parameters.parameter_overrides = \"Size=dotted\"\ntags = {a = \"b\"}\n")
	if got := withParams(t, "", sam); got[0] != "samconfig.toml:2=dotted key Size when Resources.R.Properties.Size" {
		t.Errorf("got %q", got)
	}
}

// A parameter file is found by its clean name (sent.Index), however the
// request spells its path, as the spec's parameters are cleaned. errata
// sends clean paths alone, so this pins the lookup, not a reply users
// see. Planted breaks: split checking parameters against each path as it
// is sent; split parting the files by the path as it is sent.
func TestAParameterFileIsFoundByItsCleanName(t *testing.T) {
	spec := `{"resource": "R", "key": "Properties.Size", "parameters": ["p.json"]}`
	same(t, ext.Extract(t, spec, accepttest.File("template.yaml", stack), accepttest.File("./p.json", `[{"ParameterKey": "Size", "ParameterValue": "large"}]`)),
		"./p.json:1=large key Size")
}
