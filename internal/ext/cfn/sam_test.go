package cfn

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// samTemplate has Globals for its functions: a runtime, a map of
// variables, a list of layers and a tracing mode that one function sets
// to an intrinsic, and one sets its environment to an intrinsic in long
// form. Odd's type is a key of Globals without SAM's prefix.
const samTemplate = `Transform: AWS::Serverless-2016-10-31
Globals:
  Function:
    Runtime: python3.12
    Timeout: 3
    Environment:
      Variables:
        STAGE: prod
        LOG: info
    Layers:
      - arn:global
    Tracing: Active
Resources:
  Plain:
    Type: AWS::Serverless::Function
    Properties:
      Handler: a.handler
  Own:
    Type: AWS::Serverless::Function
    Properties:
      Runtime: nodejs22.x
      Environment:
        Variables:
          LOG: debug
      Layers:
        - arn:own
      Tracing: !If [C, Active, PassThrough]
  Bare:
    Type: AWS::Serverless::Function
  Queue:
    Type: AWS::SQS::Queue
    Properties:
      Timeout: 9
  Cond:
    Type: AWS::Serverless::Function
    Properties:
      Environment: {"Fn::If": [C, {Variables: {A: b}}, {Ref: AWS::NoValue}]}
  Odd:
    Type: Function
    Properties:
      Handler: a.handler
`

// SAM's Globals apply to each AWS::Serverless resource of their type, as
// SAM merges them: a primitive the resource sets replaces the global's, a
// map merges key by key with the resource's winning, a list is the
// global's items then the resource's, an intrinsic is a primitive, and a
// function with no Properties gets the global's. A value that comes from
// Globals is at its line there. A resource of another type gets none.
// Planted breaks: mergeNodes letting the global win; items putting the
// resource's first; samToken reading an intrinsic as a mapping;
// globalised skipping a resource without Properties; globalised merging
// any type; run applying Globals under a resource selector alone, which
// left a key from the top reading the file as written; samToken reading
// a tagged list as a list, which merged the global's items into !Foo [x].
func TestSAMGlobalsApplyAsSAMMergesThem(t *testing.T) {
	f := accepttest.File("template.yaml", samTemplate)
	for spec, want := range map[string]string{
		`{"resource": "Plain", "key": "Properties.Runtime"}`:                    "template.yaml:4=python3.12 key Runtime",
		`{"resource": "Own", "key": "Properties.Runtime"}`:                      "template.yaml:21=nodejs22.x key Runtime",
		`{"resource": "Bare", "key": "Properties.Timeout"}`:                     "template.yaml:5=3 key Timeout",
		`{"resource": "Own", "key": "Properties.Environment.Variables[*]"}`:     "template.yaml:8=prod key STAGE when Resources.Own.Properties.Environment.Variables.STAGE|template.yaml:24=debug key LOG when Resources.Own.Properties.Environment.Variables.LOG",
		`{"resource": "Own", "key": "Properties.Layers[*]"}`:                    "template.yaml:11=arn:global key Layers when Resources.Own.Properties.Layers[0]|template.yaml:26=arn:own key Layers when Resources.Own.Properties.Layers[1]",
		`{"resource": "Own", "key": "Properties.Layers[1]"}`:                    "template.yaml:26=arn:own key Layers",
		`{"resource": "Own", "key": "Properties.Tracing"}`:                      `template.yaml:27={"Fn::If": ["C", "Active", "PassThrough"]} (not literal) key Tracing`,
		`{"resource": "Queue", "key": "Properties[*]"}`:                         "template.yaml:33=9 key Timeout when Resources.Queue.Properties.Timeout",
		`{"resource": "*", "key": "Properties.Runtime"}`:                        "template.yaml:4=python3.12 key Runtime when Resources.Plain.Properties.Runtime|template.yaml:21=nodejs22.x key Runtime when Resources.Own.Properties.Runtime|template.yaml:4=python3.12 key Runtime when Resources.Bare.Properties.Runtime|template.yaml:4=python3.12 key Runtime when Resources.Cond.Properties.Runtime",
		`{"resource": "Cond", "key": "Properties.Environment.Variables.STAGE"}`: `template.yaml:37={"Fn::If": ["C", {"Variables": {"A": "b"}}, {"Ref": "AWS::NoValue"}]} (not literal) key Environment`,
		`{"resource": "Odd", "key": "Properties.Runtime"}`:                      `no value: nothing in template.yaml matches resource "Odd", key Properties.Runtime`,
		`{"resource": "Plain", "key": "Properties[*]"}`:                         "",
		`{"key": "Resources.Own.Properties.Layers[0]"}`:                         "template.yaml:11=arn:global key Layers",
		`{"key": "Resources.Plain.Properties.Runtime"}`:                         "template.yaml:4=python3.12 key Runtime",
		`{"key": "Resources[*].Properties.Timeout"}`:                            "template.yaml:5=3 key Timeout when Resources.Plain.Properties.Timeout|template.yaml:5=3 key Timeout when Resources.Own.Properties.Timeout|template.yaml:5=3 key Timeout when Resources.Bare.Properties.Timeout|template.yaml:33=9 key Timeout when Resources.Queue.Properties.Timeout|template.yaml:5=3 key Timeout when Resources.Cond.Properties.Timeout",
	} {
		got := strings.Join(shown(ext.Extract(t, spec, f)), "|")
		if want == "" {
			if !strings.Contains(got, "selects a mapping") {
				t.Errorf("%s: got %s, want the mapping Environment refused", spec, got)
			}
			continue
		}
		if got != want {
			t.Errorf("%s: got\n  %s\nwant\n  %s", spec, got, want)
		}
	}
	tagged := "Transform: AWS::Serverless-2016-10-31\nGlobals:\n  Function:\n    Layers: [g]\nResources:\n  F:\n    Type: AWS::Serverless::Function\n    Properties:\n      Layers: !Foo [x]\n"
	same(t, ext.Extract(t, `{"resource": "F", "key": "Properties.Layers[0]"}`, accepttest.File("t.yaml", tagged)), `t.yaml:9=!Foo ["x"] (not literal) key Layers`)
	noTransform := strings.Replace(samTemplate, "Transform: AWS::Serverless-2016-10-31\n", "", 1)
	same(t, ext.Extract(t, `{"resource": "Plain", "key": "Properties.Runtime"}`, accepttest.File("t.yaml", noTransform)), `no value: nothing in t.yaml matches resource "Plain", key Properties.Runtime`)
}

// SAM's sample function, which sets no timeout, has the global one, at the
// line of Globals that sets it. Planted break: run applying no Globals.
func TestTheSAMSampleHasTheGlobalTimeout(t *testing.T) {
	same(t, ext.Extract(t, `{"resource": "HelloWorldFunction", "key": "Properties.Timeout"}`, sample(t, "sam-hello.yaml")), "sam-hello.yaml:11=3 key Timeout")
}

// A transform errata does not know may rewrite any value, so every value
// of a template with one is not literal; the SAM transform and the
// language extensions are known, alone or in a list. A mapping with
// Fn::Transform beside other keys has an AWS::Include snippet spliced into
// it, and a loop of the language extensions is made once for each item,
// so a value under either is not literal. Planted breaks: newDoc taking
// any transform; hasTransform ignoring the key; mapping ignoring
// Fn::ForEach.
func TestATransformMakesValuesNotLiteral(t *testing.T) {
	body := "Resources:\n  R:\n    Type: AWS::S3::Bucket\n    Properties:\n      P: x\n"
	for transform, literal := range map[string]bool{
		"":                                     true,
		"Transform: AWS::LanguageExtensions\n": true,
		"Transform: [AWS::LanguageExtensions, AWS::Serverless-2016-10-31]\n": true,
		"Transform: My::Macro\n":                    false,
		"Transform: [AWS::LanguageExtensions, M]\n": false,
		"Transform: !Ref T\n":                       false,
		"Transform: {Name: AWS::Include}\n":         false,
	} {
		got := strings.Join(shown(ext.Extract(t, `{"resource": "R", "key": "Properties.P"}`, accepttest.File("t.yaml", transform+body))), "|")
		if strings.HasSuffix(got, "(not literal) key P") == literal {
			t.Errorf("%q: got %s", transform, got)
		}
	}
	include := "Resources:\n  R:\n    Type: AWS::S3::Bucket\n    Properties:\n      Fn::Transform: {Name: AWS::Include, Parameters: {Location: s3://b/k}}\n      P: x\n"
	same(t, ext.Extract(t, `{"resource": "R", "key": "Properties.P"}`, accepttest.File("t.yaml", include)), "t.yaml:6=x (not literal) key P")
	loop := "Transform: AWS::LanguageExtensions\nParameters:\n  Name:\n    Type: String\n    Default: d\nResources:\n  Fn::ForEach::Topics:\n    - Name\n    - [a, b]\n    - Topic${Name}:\n        Type: AWS::SNS::Topic\n        Properties:\n          TopicName: !Ref Name\n"
	same(t, ext.Extract(t, `{"resource": "*", "key": "[2][*].Properties.TopicName"}`, accepttest.File("t.yaml", loop)),
		`t.yaml:13={"Ref": "Name"} (not literal) key TopicName when Resources["Fn::ForEach::Topics"][2]["Topic${Name}"].Properties.TopicName`)
	same(t, ext.Extract(t, `{"resource": "Fn::ForEach::Topics", "key": "[0]"}`, accepttest.File("t.yaml", loop)), "t.yaml:8=Name (not literal) key Fn::ForEach::Topics")
}

// include is the parameters of an AWS::Include snippet.
const include = "{Name: AWS::Include, Parameters: {Location: s3://b/k}}"

// A mapping with Fn::Transform beside other keys may have any of them set
// by its snippet, wherever errata reads it from: the entry a FindInMap
// gives, a parameter's Default a Ref gives, and a merge of SAM's Globals,
// whichever half holds it. Globals with one, or a function in place of
// Globals or of its entry, may set every global, so no value of an
// AWS::Serverless resource is literal. Planted breaks: plainField
// skipping the check; findInMap and resolveRef reading with field;
// resolveRef ignoring the parameter's own; mergeNodes marking no merge;
// hasTransform ignoring the mark; globalised ignoring Globals' own, a
// function as Globals, a function as the entry, or marking nothing.
func TestAnIncludeHoldsInEveryLookup(t *testing.T) {
	findInMap := func(m string) string {
		return "Mappings:\n  M:\n" + m + "Resources:\n  R:\n    Type: AWS::S3::Bucket\n    Properties:\n      P: !FindInMap [M, K, V]\n"
	}
	ref := func(p string) string {
		return "Parameters:\n  S:\n    Type: String\n    Default: d\n" + p + "Resources:\n  R:\n    Type: AWS::S3::Bucket\n    Properties:\n      P: !Ref S\n"
	}
	sam := func(globals, props string) string {
		return "Transform: AWS::Serverless-2016-10-31\nGlobals:\n" + globals + "Resources:\n  F:\n    Type: AWS::Serverless::Function\n    Properties:\n" + props
	}
	for _, c := range []struct{ spec, yaml, want string }{
		{`{"resource": "R", "key": "Properties.P"}`, findInMap("    K:\n      V: mapped\n"), "t.yaml:4=mapped key P"},
		{`{"resource": "R", "key": "Properties.P"}`, findInMap("    K:\n      V: mapped\n    Fn::Transform: " + include + "\n"), `t.yaml:10={"Fn::FindInMap": ["M", "K", "V"]} (not literal) key P`},
		{`{"resource": "R", "key": "Properties.P"}`, findInMap("    K:\n      V: mapped\n      Fn::Transform: " + include + "\n"), `t.yaml:10={"Fn::FindInMap": ["M", "K", "V"]} (not literal) key P`},
		{`{"resource": "R", "key": "Properties.P"}`, ref(""), "t.yaml:4=d key P"},
		{`{"resource": "R", "key": "Properties.P"}`, ref("    Fn::Transform: " + include + "\n"), `t.yaml:10={"Ref": "S"} (not literal) key P`},
		{`{"resource": "R", "key": "Properties.P"}`, ref("  Fn::Transform: " + include + "\n"), `t.yaml:10={"Ref": "S"} (not literal) key P`},
		{`{"resource": "F", "key": "Properties.Handler"}`, sam("  Function:\n    Runtime: python3.12\n", "      Handler: h\n"), "t.yaml:9=h key Handler"},
		{`{"resource": "F", "key": "Properties.Handler"}`, sam("  Function:\n    Runtime: python3.12\n", "      Handler: h\n      Fn::Transform: "+include+"\n"), "t.yaml:9=h (not literal) key Handler"},
		{`{"resource": "F", "key": "Properties.Runtime"}`, sam("  Function:\n    Runtime: python3.12\n    Fn::Transform: "+include+"\n", "      Handler: h\n"), "t.yaml:4=python3.12 (not literal) key Runtime"},
		{`{"resource": "F", "key": "Properties.Handler"}`, sam("  Function:\n    Runtime: python3.12\n  Fn::Transform: "+include+"\n", "      Handler: h\n"), "t.yaml:10=h (not literal) key Handler"},
		{`{"resource": "F", "key": "Properties.Handler"}`, sam("  Fn::Transform: "+include+"\n", "      Handler: h\n"), "t.yaml:8=h (not literal) key Handler"},
		{`{"resource": "F", "key": "Properties.Handler"}`, sam("  Function: {Fn::Transform: "+include+"}\n", "      Handler: h\n"), "t.yaml:8=h (not literal) key Handler"},
	} {
		if got := strings.Join(shown(ext.Extract(t, c.spec, accepttest.File("t.yaml", c.yaml))), "|"); got != c.want {
			t.Errorf("%s in\n%s\ngot  %s\nwant %s", c.spec, c.yaml, got, c.want)
		}
	}
}
