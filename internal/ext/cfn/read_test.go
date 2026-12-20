package cfn

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// template is a template of the ticket's examples: a function with a
// parameter, an output and a mapping.
const template = `AWSTemplateFormatVersion: "2010-09-09"
Parameters:
  Stage:
    Type: String
    Default: prod
  Size:
    Type: Number
Mappings:
  Region:
    eu-west-1:
      Ami: ami-1234
Resources:
  Api:
    Type: AWS::Lambda::Function
    Properties:
      Runtime: python3.12
      MemorySize: 512
      Timeout: !Ref Size
      Description: !Ref Stage
      Handler: !Sub "${Stage}.handler"
    DependsOn: [Table]
  Table:
    Type: AWS::DynamoDB::Table
Outputs:
  ApiUrl:
    Value: https://api.example.com
  Stage:
    Value: !Ref Stage
`

// The ticket's examples read what they name, each at its line with the
// key the value is set under: a resource's property, a parameter's
// default, an output's value, a mapping's entry and a resource's
// DependsOn. A Ref of a parameter with a default is literal at the
// default's line; one of a parameter without a default is not, nor is a
// Sub. Planted breaks: steps leaving out the section; along.into keeping
// the key above; resolveRef taking no Default.
func TestTheTicketsExamplesReadWhatTheyName(t *testing.T) {
	f := accepttest.File("template.yaml", template)
	for spec, want := range map[string]string{
		`{"resource": "Api", "key": "Properties.Runtime"}`:     "template.yaml:16=python3.12 key Runtime",
		`{"resource": "Api", "key": "Properties.MemorySize"}`:  "template.yaml:17=512 key MemorySize",
		`{"resource": "Api", "key": "Properties.Description"}`: "template.yaml:5=prod key Description",
		`{"resource": "Api", "key": "Properties.Timeout"}`:     `template.yaml:18={"Ref": "Size"} (not literal) key Timeout`,
		`{"resource": "Api", "key": "Properties.Handler"}`:     `template.yaml:20={"Fn::Sub": "${Stage}.handler"} (not literal) key Handler`,
		`{"resource": "Api", "key": "DependsOn[0]"}`:           "template.yaml:21=Table key DependsOn",
		`{"resource": "Api", "key": "Type"}`:                   "template.yaml:14=AWS::Lambda::Function key Type",
		`{"parameter": "Stage", "key": "Default"}`:             "template.yaml:5=prod key Default",
		`{"output": "ApiUrl", "key": "Value"}`:                 "template.yaml:26=https://api.example.com key Value",
		`{"output": "Stage", "key": "Value"}`:                  "template.yaml:5=prod key Value",
		`{"mapping": "Region", "key": "eu-west-1.Ami"}`:        "template.yaml:11=ami-1234 key Ami",
		`{"key": "AWSTemplateFormatVersion"}`:                  "template.yaml:1=2010-09-09 key AWSTemplateFormatVersion",
	} {
		if got := strings.Join(shown(ext.Extract(t, spec, f)), "\n"); got != want {
			t.Errorf("%s: got\n  %s\nwant\n  %s", spec, got, want)
		}
	}
}

// A selector of every logical id, and a key with [*], give each value with
// the steps that reached it as its condition. Planted break: fans
// ignoring a selector of "*".
func TestEveryLogicalIDIsReadWithItsSteps(t *testing.T) {
	f := accepttest.File("template.yaml", template)
	same(t, ext.Extract(t, `{"resource": "*", "key": "Type"}`, f),
		"template.yaml:14=AWS::Lambda::Function key Type when Resources.Api.Type",
		"template.yaml:23=AWS::DynamoDB::Table key Type when Resources.Table.Type")
	same(t, ext.Extract(t, `{"parameter": "Stage", "key": "[*]"}`, f),
		"template.yaml:4=String key Type when Parameters.Stage.Type",
		"template.yaml:5=prod key Default when Parameters.Stage.Default")
}

// A key that selects a mapping or a list is refused, since it holds no
// value to compare, and one that selects nothing is no value. Planted
// breaks: mapping returning nothing for no steps; sequence likewise.
func TestAKeyThatSelectsNoValue(t *testing.T) {
	f := accepttest.File("template.yaml", template)
	failsWith(t, ext.Extract(t, `{"resource": "Api", "key": "Properties"}`, f), `template.yaml:16: resource "Api", key Properties selects a mapping`)
	failsWith(t, ext.Extract(t, `{"resource": "Api", "key": "DependsOn"}`, f), `template.yaml:21: resource "Api", key DependsOn selects a list`)
	same(t, ext.Extract(t, `{"resource": "Nope", "key": "Type"}`, f), `no value: nothing in template.yaml matches resource "Nope", key Type`)
	same(t, ext.Extract(t, `{"resource": "Api", "key": "DependsOn[1]"}`, f), `no value: nothing in template.yaml matches resource "Api", key DependsOn[1]`)
}

// sameValues fails the test unless a and b hold the same values, text,
// literal mark and key, whatever their lines.
func sameValues(t *testing.T, what string, a, b wire.ExtractReply) {
	t.Helper()
	strip := func(r wire.ExtractReply) []string {
		var out []string
		for _, s := range shown(r) {
			_, rest, _ := strings.Cut(s, "=")
			out = append(out, rest)
		}
		return out
	}
	if x, y := strings.Join(strip(a), "\n  "), strings.Join(strip(b), "\n  "); x != y {
		t.Errorf("%s: the short form gives\n  %s\nand the long form\n  %s", what, x, y)
	}
}

// The short form of each function and its long form read the same, on
// AWS's samples: EIP_With_Association in YAML, in short forms, and in
// JSON, in long forms, on the keys both write; SAM's hello world with its
// !Sub and !GetAtt and the same in Fn::Sub and Fn::GetAtt. A Ref of a
// parameter with a default resolves in both, one of an SSM parameter or of
// a list resolves in neither. Planted breaks: intrinsicOf reading no long
// form; render writing the short form's tag; longArg leaving A.B whole.
func TestShortAndLongFormsReadTheSame(t *testing.T) {
	yml, jsn := sample(t, "EIP_With_Association.yaml"), sample(t, "EIP_With_Association.json")
	for _, spec := range []string{
		`{"resource": "EC2Instance", "key": "Properties.InstanceType"}`,
		`{"resource": "EC2Instance", "key": "Properties.UserData"}`,
		`{"resource": "EC2Instance", "key": "Properties.SubnetId"}`,
		`{"resource": "EC2Instance", "key": "Properties.KeyName"}`,
		`{"resource": "EC2Instance", "key": "Properties.ImageId"}`,
		`{"resource": "IPAssoc", "key": "Properties[*]"}`,
		`{"resource": "InstanceSecurityGroup", "key": "Properties.SecurityGroupIngress[*][*]"}`,
		`{"output": "*", "key": "Value"}`,
		`{"parameter": "*", "key": "Default"}`,
		`{"names": "targets"}`,
	} {
		sameValues(t, spec, ext.Extract(t, spec, yml), ext.Extract(t, spec, jsn))
	}
	same(t, ext.Extract(t, `{"resource": "EC2Instance", "key": "Properties.InstanceType"}`, jsn), "EIP_With_Association.json:55=t3.small key InstanceType")
	same(t, ext.Extract(t, `{"resource": "EC2Instance", "key": "Properties.ImageId"}`, yml), `EIP_With_Association.yaml:95={"Ref": "LatestAmiId"} (not literal) key ImageId`)
	same(t, ext.Extract(t, `{"resource": "EC2Instance", "key": "Properties.SubnetId"}`, yml), `EIP_With_Association.yaml:89={"Fn::Select": [0, {"Ref": "Subnets"}]} (not literal) key SubnetId`)
	same(t, ext.Extract(t, `{"resource": "IPAssoc", "key": "Properties.AllocationId"}`, jsn), `EIP_With_Association.json:146={"Fn::GetAtt": ["IPAddress", "AllocationId"]} (not literal) key AllocationId`)
	short, long := sample(t, "sam-hello.yaml"), sample(t, "sam-hello-long.yaml")
	for _, spec := range []string{`{"output": "*", "key": "Value"}`, `{"names": "refs"}`, `{"resource": "*", "key": "Properties.Events[*][*][*]"}`} {
		sameValues(t, spec, ext.Extract(t, spec, short), ext.Extract(t, spec, long))
	}
	same(t, ext.Extract(t, `{"output": "HelloWorldFunction", "key": "Value"}`, short), `sam-hello.yaml:38={"Fn::GetAtt": ["HelloWorldFunction", "Arn"]} (not literal) key Value`)
}
