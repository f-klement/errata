package cfn

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// named is a template whose functions name parameters, resources, pseudo
// parameters and conditions, some it does not declare.
const named = `Description: !Ref Nothing
Metadata:
  Note: !Ref Nothing
Parameters:
  Env:
    Type: String
Conditions:
  IsProd: !Equals [!Ref Env, prod]
  IsBig: !And [!Condition IsProd, {Condition: Missing}]
Resources:
  Bucket:
    Type: AWS::S3::Bucket
    Condition: IsProd
    Properties:
      Name: !If [IsBig, !Ref AWS::StackName, !GetAtt Gone.Name]
      Other: {"Fn::GetAtt": [Bucket, Arn]}
      Policy:
        Condition: {Bool: x}
Outputs:
  Out:
    Condition: Absent
    Value: !Ref Bucket
`

// names lists, as values errata compares with subset, each name a Ref or
// a GetAtt gives and each a template declares, and each condition named
// and each defined, in the file's order, keyed by where it stands.
// Description and Metadata are not evaluated, and a {Condition: ...}
// outside Conditions is a property's key. Planted breaks: scanTop
// scanning Metadata; getAttTarget taking the whole Name.Attr; called
// taking a Condition outside Conditions; namedConditions missing
// Outputs; targets missing the pseudo parameters.
func TestNamesListWhatFunctionsNameAndWhatTheTemplateDeclares(t *testing.T) {
	f := accepttest.File("t.yaml", named)
	for kind, want := range map[string]string{
		"refs":               "t.yaml:8=Env key Ref|t.yaml:15=AWS::StackName key Ref|t.yaml:15=Gone key Fn::GetAtt|t.yaml:16=Bucket key Fn::GetAtt|t.yaml:22=Bucket key Ref",
		"targets":            "t.yaml:5=Env key Parameters|t.yaml:11=Bucket key Resources|t.yaml:0=AWS::AccountId|t.yaml:0=AWS::NotificationARNs|t.yaml:0=AWS::NoValue|t.yaml:0=AWS::Partition|t.yaml:0=AWS::Region|t.yaml:0=AWS::StackId|t.yaml:0=AWS::StackName|t.yaml:0=AWS::URLSuffix",
		"conditions":         "t.yaml:13=IsProd key Condition|t.yaml:21=Absent key Condition|t.yaml:9=IsProd key Condition|t.yaml:9=Missing key Condition|t.yaml:15=IsBig key Fn::If",
		"defined_conditions": "t.yaml:8=IsProd key Conditions|t.yaml:9=IsBig key Conditions",
	} {
		if got := strings.Join(shown(ext.Extract(t, `{"names": "`+kind+`"}`, f)), "|"); got != want {
			t.Errorf("%s: got\n  %s\nwant\n  %s", kind, got, want)
		}
	}
}

// A name a function gives that is no literal string is not literal; in a
// template with a transform, which makes resources it does not declare,
// such as a SAM function's role, a Ref to a name it does not declare is
// not literal; and a name inside a loop of the language extensions may be
// the loop's identifier. A template with a transform errata does not know
// has no literal name. Planted breaks: name ignoring transform; scan
// losing forEach below the loop.
func TestANameErrataCannotVouchForIsNotLiteral(t *testing.T) {
	data := "Transform: AWS::Serverless-2016-10-31\nResources:\n  Fn:\n    Type: AWS::Serverless::Function\n    Properties:\n      Role: !GetAtt FnRole.Arn\n      Self: !Ref Fn\n      Odd: !Ref [a]\n"
	same(t, ext.Extract(t, `{"names": "refs"}`, accepttest.File("t.yaml", data)),
		"t.yaml:6=FnRole (not literal) key Fn::GetAtt",
		"t.yaml:7=Fn key Ref",
		`t.yaml:8=["a"] (not literal) key Ref`)
	loop := "Transform: AWS::LanguageExtensions\nResources:\n  Fn::ForEach::L:\n    - Id\n    - [a]\n    - T${Id}:\n        Type: AWS::SNS::Topic\n        Properties:\n          N: !Ref Id\n"
	same(t, ext.Extract(t, `{"names": "refs"}`, accepttest.File("t.yaml", loop)), "t.yaml:9=Id (not literal) key Ref")
	declared := "Transform: AWS::LanguageExtensions\nParameters:\n  Id:\n    Type: String\n" + strings.TrimPrefix(loop, "Transform: AWS::LanguageExtensions\n")
	same(t, ext.Extract(t, `{"names": "refs"}`, accepttest.File("t.yaml", declared)), "t.yaml:12=Id (not literal) key Ref")
	if got := shown(ext.Extract(t, `{"names": "targets"}`, accepttest.File("t.yaml", loop+"  Plain:\n    Type: AWS::SNS::Topic\n"))); got[0] != "t.yaml:10=Plain key Resources" {
		t.Errorf("a loop's key is a target: got %q", got)
	}
	opaque := "Transform: My::Macro\nResources:\n  A:\n    Type: X\n    Properties:\n      P: !Ref A\n"
	same(t, ext.Extract(t, `{"names": "refs"}`, accepttest.File("t.yaml", opaque)), "t.yaml:6=A (not literal) key Ref")
}
