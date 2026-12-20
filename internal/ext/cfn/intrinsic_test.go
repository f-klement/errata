package cfn

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// params is the Parameters section the intrinsic tests' templates share.
const params = `Parameters:
  Stage:
    Type: String
    Default: prod
  NoDefault:
    Type: String
  Count:
    Type: Number
    Default: 3
  Ami:
    Type: AWS::SSM::Parameter::Value<AWS::EC2::Image::Id>
    Default: /aws/service/ami
  Subnets:
    Type: List<AWS::EC2::Subnet::Id>
    Default: subnet-1,subnet-2
  Names:
    Type: CommaDelimitedList
    Default: a,b
  Odd:
    Type: String
    Default: yes
  Typed:
    Type: !Ref Stage
    Default: x
Mappings:
  Env:
    prod:
      Size: large
Resources:
  Bucket:
    Type: AWS::S3::Bucket
    Properties:
      P: `

// prop is the one value of Bucket's property P, whose value yaml writes,
// in a template of params, read with files besides it.
func prop(t *testing.T, yaml string) string {
	t.Helper()
	return strings.Join(shown(ext.Extract(t, `{"resource": "Bucket", "key": "Properties.P"}`, accepttest.File("t.yaml", params+yaml+"\n"))), "\n")
}

// Every function CloudFormation computes when it deploys is not literal,
// in its short form and its long form, and is written in its long form.
// A mapping of a function's key and another is no function. Planted
// breaks: shortTags missing !GetAZs; intrinsicOf taking a mapping of two
// keys; at walking into a function's argument; unvouched missing List; the
// TaggedStyle bit read as quoting, which wrote the short form's 3 as "3";
// writeMapping writing no space after a comma; writeList closing with a
// brace.
func TestAFunctionIsNotLiteral(t *testing.T) {
	for _, c := range []struct{ short, long, want string }{
		{"!Sub ${Stage}-x", "{Fn::Sub: '${Stage}-x'}", `{"Fn::Sub": "${Stage}-x"}`},
		{"!GetAtt Bucket.Arn", "{Fn::GetAtt: [Bucket, Arn]}", `{"Fn::GetAtt": ["Bucket", "Arn"]}`},
		{"!ImportValue shared", "{Fn::ImportValue: shared}", `{"Fn::ImportValue": "shared"}`},
		{"!If [C, a, b]", "{Fn::If: [C, a, b]}", `{"Fn::If": ["C", "a", "b"]}`},
		{"!Join [-, [a, b]]", "{Fn::Join: [-, [a, b]]}", `{"Fn::Join": ["-", ["a", "b"]]}`},
		{"!Select [0, [a, b]]", "{Fn::Select: [0, [a, b]]}", `{"Fn::Select": [0, ["a", "b"]]}`},
		{"!GetAZs ''", "{Fn::GetAZs: ''}", `{"Fn::GetAZs": ""}`},
		{"!Base64 abc", "{Fn::Base64: abc}", `{"Fn::Base64": "abc"}`},
		{"!Base64 3", "{Fn::Base64: 3}", `{"Fn::Base64": 3}`},
		{"!Cidr [10.0.0.0/16, 4, 8]", "{Fn::Cidr: [10.0.0.0/16, 4, 8]}", `{"Fn::Cidr": ["10.0.0.0/16", 4, 8]}`},
		{"!Split [',', 'a,b']", "{Fn::Split: [',', 'a,b']}", `{"Fn::Split": [",", "a,b"]}`},
		{"!Ref Bucket", "{Ref: Bucket}", `{"Ref": "Bucket"}`},
		{"!Ref AWS::Region", "{Ref: AWS::Region}", `{"Ref": "AWS::Region"}`},
		{"!Ref NoDefault", "{Ref: NoDefault}", `{"Ref": "NoDefault"}`},
		{"!Ref Ami", "{Ref: Ami}", `{"Ref": "Ami"}`},
		{"!Ref Subnets", "{Ref: Subnets}", `{"Ref": "Subnets"}`},
		{"!Ref Names", "{Ref: Names}", `{"Ref": "Names"}`},
		{"!Ref Typed", "{Ref: Typed}", `{"Ref": "Typed"}`},
		{"!Ref {Fn::Sub: Stage}", "{Ref: {Fn::Sub: Stage}}", `{"Ref": {"Fn::Sub": "Stage"}}`},
		{"!FindInMap [Env, !Ref AWS::Region, Size]", "{Fn::FindInMap: [Env, {Ref: AWS::Region}, Size]}", `{"Fn::FindInMap": ["Env", {"Ref": "AWS::Region"}, "Size"]}`},
		{"!FindInMap [Env, prod, Size, {DefaultValue: x}]", "{Fn::FindInMap: [Env, prod, Size, {DefaultValue: x}]}", `{"Fn::FindInMap": ["Env", "prod", "Size", {"DefaultValue": "x"}]}`},
		{"!FindInMap [Env, test, Size]", "{Fn::FindInMap: [Env, test, Size]}", `{"Fn::FindInMap": ["Env", "test", "Size"]}`},
		{"!Transform {Name: AWS::Include}", "{Fn::Transform: {Name: AWS::Include}}", `{"Fn::Transform": {"Name": "AWS::Include"}}`},
		{"!Transform {Name: AWS::Include, Parameters: {Location: s3://b/k}}", "{Fn::Transform: {Name: AWS::Include, Parameters: {Location: s3://b/k}}}", `{"Fn::Transform": {"Name": "AWS::Include", "Parameters": {"Location": "s3://b/k"}}}`},
		{"{Fn::Future: x}", "{Fn::Future: x}", `{"Fn::Future": "x"}`},
	} {
		want := "t.yaml:33=" + c.want + " (not literal) key P"
		if got := prop(t, c.short); got != want {
			t.Errorf("%s: got %s, want %s", c.short, got, want)
		}
		if got := prop(t, c.long); got != want {
			t.Errorf("%s: got %s, want %s", c.long, got, want)
		}
	}
	if got := prop(t, "{Ref: Stage, Other: x}"); !strings.Contains(got, "selects a mapping") {
		t.Errorf("a mapping of Ref and another key: got %s, want the mapping refused", got)
	}
}

// A Ref of a parameter of a type whose value is its text, with a scalar
// default, gives the default at its line, literal as the default is; a
// FindInMap whose keys are literal, or Refs that resolve, gives its entry.
// A path goes on into what they give. A key of a FindInMap that is not
// literal finds no entry, and what a Ref or a FindInMap gives does not
// resolve again. Planted breaks: findInMap taking a key that does not
// resolve; intrinsic resolving below a resolved value.
func TestARefOfAParameterAndAFindInMapResolve(t *testing.T) {
	for yaml, want := range map[string]string{
		"!Ref Stage":                         "t.yaml:4=prod key P",
		"{Ref: Stage}":                       "t.yaml:4=prod key P",
		"!Ref Count":                         "t.yaml:9=3 key P",
		"!Ref Odd":                           "t.yaml:21=yes (not literal) key P",
		"!FindInMap [Env, prod, Size]":       "t.yaml:28=large key P",
		"!FindInMap [Env, !Ref Stage, Size]": "t.yaml:28=large key P",
		"{Fn::FindInMap: [Env, {Ref: Stage}, Size]}": "t.yaml:28=large key P",
	} {
		if got := prop(t, yaml); got != want {
			t.Errorf("%s: got %s, want %s", yaml, got, want)
		}
	}
	same(t, ext.Extract(t, `{"resource": "Bucket", "key": "Properties.P.Size"}`, accepttest.File("t.yaml", params+"!FindInMap [Env, prod]\n")),
		`t.yaml:33={"Fn::FindInMap": ["Env", "prod"]} (not literal) key P`)
	data := params + "x\n  Other:\n    Type: AWS::S3::Bucket\n    Properties:\n      P: !FindInMap [Env, !FindInMap [Env, prod, Size], Size]\n"
	same(t, ext.Extract(t, `{"resource": "Other", "key": "Properties.P"}`, accepttest.File("t.yaml", data)),
		`t.yaml:37={"Fn::FindInMap": ["Env", {"Fn::FindInMap": ["Env", "prod", "Size"]}, "Size"]} (not literal) key P`)
	yes := "Mappings:\n  Env:\n    'yes':\n      Size: small\nResources:\n  R:\n    Type: X\n    Properties:\n      P: !FindInMap [Env, yes, Size]\n"
	same(t, ext.Extract(t, `{"resource": "R", "key": "Properties.P"}`, accepttest.File("t.yaml", yes)),
		`t.yaml:9={"Fn::FindInMap": ["Env", "yes", "Size"]} (not literal) key P`)
	chain := "Parameters:\n  Stage:\n    Type: String\n    Default: prod\n  Alias:\n    Type: String\n    Default: !Ref Stage\nResources:\n  R:\n    Type: X\n    Properties:\n      P: !Ref Alias\n"
	same(t, ext.Extract(t, `{"resource": "R", "key": "Properties.P"}`, accepttest.File("t.yaml", chain)),
		`t.yaml:7={"Ref": "Stage"} (not literal) key P`)
}

// A dynamic reference, {{resolve:...}}, names a value CloudFormation looks
// up in Systems Manager or Secrets Manager when it deploys, and is not
// literal wherever it stands in a string. Planted break: scalar ignoring
// {{resolve:.
func TestADynamicReferenceIsNotLiteral(t *testing.T) {
	for _, yaml := range []string{"'{{resolve:ssm:/app/size}}'", "'{{resolve:secretsmanager:db:SecretString:password}}'", "pre-{{resolve:ssm-secure:k}}"} {
		if got := prop(t, yaml); !strings.HasSuffix(got, "(not literal) key P") {
			t.Errorf("%s: got %s", yaml, got)
		}
	}
	if got := prop(t, "'{{other}}'"); got != "t.yaml:33={{other}} key P" {
		t.Errorf("got %s", got)
	}
}
