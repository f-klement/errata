package azurepipelines

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// levels is a pipeline that sets V at every level a job sees, the
// pipeline's, a stage's, a job's and a variable template's, each job
// seeing a different innermost one.
const levels = `variables:
  V: root
stages:
- stage: plain
  jobs:
  - job: none
    steps: [{script: echo}]
- stage: staged
  variables:
  - name: V
    value: stage
  jobs:
  - job: none
    steps: [{script: echo}]
  - job: own
    variables:
      V: job
    steps: [{script: echo}]
  - job: templated
    variables:
    - name: V
      value: job
    - template: vars.yml
    steps: [{script: echo}]
`

// varsYML is the variable template levels' job templated inserts.
var varsYML = accepttest.File("vars.yml", "variables:\n  V: template\n")

// The innermost level that sets a variable gives it: the job's over the
// stage's over the pipeline's, and at one level the last that sets it,
// so a template inserted after a job's own variable wins. Planted
// breaks: inLevels reading the pipeline first; inLevel taking the first
// entry of a level.
func TestTheInnermostLevelGivesAVariable(t *testing.T) {
	for _, c := range []struct{ stage, job, want string }{
		{"plain", "none", "azure-pipelines.yml:2=root"},
		{"staged", "none", "azure-pipelines.yml:11=stage"},
		{"staged", "own", "azure-pipelines.yml:17=job"},
		{"staged", "templated", "vars.yml:2=template"},
	} {
		same(t, read(t, `{"stage": "`+c.stage+`", "job": "`+c.job+`", "variable": "V", "templates": ["vars.yml"]}`, levels, varsYML), c.want)
	}
}

// Variable names compare in any case, as Azure's do. Planted break:
// inLevel comparing names by bytes.
func TestAVariableNameComparesInAnyCase(t *testing.T) {
	same(t, read(t, `{"variable": "node_version"}`, "variables:\n  NODE_VERSION: \"20\"\nsteps: [{script: echo}]\n"), "azure-pipelines.yml:2=20")
}

// A variable whose name a template expression writes, in the list form or
// in a mapping key with the expression anywhere in it, may be the one
// read, and at its level or a level inside overrides it: the variable is
// unknown. So is a job one of whose keys holds an expression, which may
// write any key. One before the variable's own line at its level is
// overridden. Planted breaks: names matching an expression's name as
// text; vars and expression reading only a key that starts with ${{.
func TestANameATemplateExpressionWritesMayBeAnyVariable(t *testing.T) {
	list := "variables:\n  V: root\njobs:\n- job: j\n  variables:\n  - {name: V, value: vv}\n  - {name: '${{ parameters.n }}', value: xx}\n  steps: [{script: echo}]\n- job: k\n  variables:\n  - {name: '${{ parameters.n }}', value: xx}\n  - {name: V, value: vv}\n  steps: [{script: echo}]\n"
	failsWith(t, read(t, `{"job": "j", "variable": "V"}`, list), `azure-pipelines.yml:7: the variable V is unknown: the template expression "${{ parameters.n }}" names a variable here`)
	same(t, read(t, `{"job": "k", "variable": "V"}`, list), "azure-pipelines.yml:12=vv")
	mapping := "jobs:\n- job: j\n  variables:\n    V: vv\n    pre_${{ parameters.n }}: xx\n  steps: [{script: echo}]\n"
	failsWith(t, read(t, `{"job": "j", "variable": "V"}`, mapping), `the variable V is unknown: azure-pipelines.yml:5: the template expression "pre_${{ parameters.n }}" decides variables`)
	stage := "variables:\n  V: root\nstages:\n- stage: s\n  variables:\n  - {name: '${{ parameters.n }}', value: xx}\n  jobs:\n  - job: j\n    steps: [{script: echo}]\n"
	failsWith(t, read(t, `{"job": "j", "variable": "V"}`, stage), `azure-pipelines.yml:6: the variable V is unknown: the template expression`)
	key := "jobs:\n- job: j\n  timeout${{ parameters.unit }}: 5\n  timeoutInMinutes: 9\n  steps: [{script: echo}]\n"
	failsWith(t, read(t, `{"job": "j", "key": "timeoutInMinutes"}`, key), `the job "j" is unknown: azure-pipelines.yml:3: the template expression "timeout${{ parameters.unit }}" decides items of jobs`)
	matrix := "strategy:\n  matrix:\n    a:\n      pre_${{ parameters.n }}: x\nvariables: {V: v}\nsteps: [{script: echo}]\n"
	failsWith(t, read(t, `{"variable": "V"}`, matrix), `the template expression "pre_${{ parameters.n }}" decides the matrix job's variables`)
}

// The agent finds a variable by OrdinalIgnoreCase, which folds ASCII
// letters and others only by .NET's own table: e acute (U+00E9) is its capital there, but k is not
// the Kelvin sign, nor s the long s, though Go's Unicode folding says
// both are (.NET 10.0.15, every code point). So a name that matches only
// by a fold beyond ASCII is unknown, at a level and in a matrix, and an
// ASCII fold or the same bytes are a match. Planted breaks: names
// matching by strings.EqualFold; asciiFold comparing bytes as they are.
func TestAVariableNameFoldsAsTheAgentDoes(t *testing.T) {
	for _, c := range []struct{ set, read string }{
		{"k", "\u212a"}, {"s", "\u017f"}, {"\u00e9", "\u00c9"},
	} {
		data := "variables: {\"" + c.set + "\": '20'}\nsteps:\n- script: echo\n  name: s1\n  env: {V: $(" + c.read + ")}\n"
		failsWith(t, read(t, `{"step": "s1", "key": "env.V"}`, data), "matches it only by a Unicode case fold")
	}
	matrix := "strategy:\n  matrix:\n    a: {k: x}\nsteps:\n- script: echo\n  name: s1\n  env: {V: $(\u212a), W: $(K)}\n"
	failsWith(t, read(t, `{"step": "s1", "key": "env.V"}`, matrix), "azure-pipelines.yml:3: the variable \u212a is unknown: \"k\" matches it only by a Unicode case fold")
	same(t, read(t, `{"step": "s1", "key": "env.W"}`, matrix), "azure-pipelines.yml:3=x")
	same(t, read(t, `{"step": "s1", "key": "env.W"}`, "variables: {akK_9.z: '1', \u00e9: '2'}\nsteps:\n- script: echo\n  name: s1\n  env: {W: $(AKk_9.Z), E: $(\u00e9)}\n"), "azure-pipelines.yml:1=1")
	same(t, read(t, `{"step": "s1", "key": "env.E"}`, "variables: {akK_9.z: '1', \u00e9: '2'}\nsteps:\n- script: echo\n  name: s1\n  env: {W: $(AKk_9.Z), E: $(\u00e9)}\n"), "azure-pipelines.yml:1=2")
}

// A variable group may set any variable, so one that comes after a
// variable's own line at its level, or at a level inside it, makes the
// variable unknown; one before it at its level, or outside it, does not.
// A variable no level sets is no value, and one only a group may set is
// unknown. Planted breaks: inLevel passing a group; lookup reading groups
// as setting nothing.
func TestAVariableGroupMakesWhatItMaySetUnknown(t *testing.T) {
	data := `variables:
- group: outer
- name: V
  value: "1"
jobs:
- job: after
  variables:
  - group: inner
  steps: [{script: echo}]
- job: before
  variables:
  - group: inner
  - name: V
    value: "2"
  steps: [{script: echo}]
- job: plain
  steps: [{script: echo}]
`
	failsWith(t, read(t, `{"job": "after", "variable": "V"}`, data), `azure-pipelines.yml:8: the variable group "inner" may set the variable V`)
	same(t, read(t, `{"job": "before", "variable": "V"}`, data), "azure-pipelines.yml:14=2")
	same(t, read(t, `{"job": "plain", "variable": "V"}`, data), "azure-pipelines.yml:4=1")
	failsWith(t, read(t, `{"job": "plain", "variable": "W"}`, data), `the variable group "outer" may set the variable W`)
	same(t, read(t, `{"variable": "W"}`, "steps: [{script: echo}]\n"),
		`no value: nothing in azure-pipelines.yml matches variable "W"; no level of the pipeline sets the variable, so it may come from the pipeline's settings, the run, or a variable the agent predefines`)
}

// Each job of a matrix sees its own variables, so a value that reads one
// gives one value for each job, named by the job; a value no job differs
// in is one value. A variable both the matrix and a level set is unknown,
// since Azure documents no order between them, and so is one a template
// expression reads, which sees no matrix. Planted breaks: collapse always
// keeping one value; lookup preferring the matrix silently.
func TestEachJobOfAMatrixSeesItsOwnVariables(t *testing.T) {
	data := `strategy:
  matrix:
    linux:
      imageName: ubuntu-latest
      PY: "3.12"
    mac:
      imageName: macOS-latest
      PY: "3.12"
variables:
  both: x
pool:
  vmImage: $(imageName)
steps:
- task: UsePythonVersion@0
  name: py
  inputs:
    versionSpec: $(PY)
    both: $(both)
    compiled: ${{ variables.PY }}
`
	same(t, read(t, `{"key": "pool.vmImage"}`, data),
		"azure-pipelines.yml:4=ubuntu-latest when matrix linux",
		"azure-pipelines.yml:7=macOS-latest when matrix mac")
	same(t, read(t, `{"variable": "imageName"}`, data),
		"azure-pipelines.yml:4=ubuntu-latest when matrix linux",
		"azure-pipelines.yml:7=macOS-latest when matrix mac")
	same(t, read(t, `{"step": "py", "key": "inputs.versionSpec"}`, data),
		"azure-pipelines.yml:5=3.12 when matrix linux",
		"azure-pipelines.yml:8=3.12 when matrix mac")
	same(t, read(t, `{"variable": "both"}`, data), "azure-pipelines.yml:10=x")
	failsWith(t, read(t, `{"step": "py", "key": "inputs.compiled"}`, data), "which a template expression does not see at compile time")
	both := strings.Replace(data, "PY: \"3.12\"\n    mac:", "PY: \"3.12\"\n      both: y\n    mac:", 1)
	failsWith(t, read(t, `{"variable": "both"}`, both), `azure-pipelines.yml:6: the variable both is set by the matrix job "linux" and at azure-pipelines.yml:11`)
}

// A matrix a runtime expression writes may set any variable, so every
// variable is unknown. Planted break: matrix reading a scalar as no
// matrix.
func TestAMatrixAnExpressionWritesMakesVariablesUnknown(t *testing.T) {
	data := "strategy:\n  matrix: $[ dependencies.gen.outputs['m.json'] ]\nvariables:\n  V: \"1\"\nsteps: [{script: echo}]\n"
	failsWith(t, read(t, `{"variable": "V"}`, data), `the variable V is unknown: azure-pipelines.yml:2: the matrix is the expression`)
}

// A matrix Azure would not read as jobs of variables is an error, and one
// whose jobs or variables a template expression decides makes a variable
// unknown, as does a stage whose name is an expression for a job searched
// in every stage. Planted breaks: instances passing a scalar job;
// skipsStage reading an expression's name as no match.
func TestAMatrixOrAStageErrataCannotRead(t *testing.T) {
	for strategy, want := range map[string]string{
		"matrix: [a]":                               "azure-pipelines.yml:2: the matrix is a list, where Azure Pipelines reads a mapping of jobs",
		"matrix: {a: x}":                            `azure-pipelines.yml:2: the matrix job "a" is a scalar, where Azure Pipelines reads a mapping of variables`,
		"matrix:\n    ${{ each x in y }}: {}":       `the template expression "${{ each x in y }}" decides the matrix's jobs`,
		"matrix:\n    a:\n      ${{ if true }}: {}": `the template expression "${{ if true }}" decides the matrix job's variables`,
		"${{ if true }}:\n    matrix: {}":           `the template expression "${{ if true }}" decides the job's strategy`,
	} {
		failsWith(t, read(t, `{"variable": "V"}`, "strategy:\n  "+strategy+"\nvariables: {V: x}\nsteps: [{script: x}]\n"), want)
	}
	data := "stages:\n- stage: ${{ parameters.s }}\n  jobs: [{job: j}]\n- stage: b\n  jobs: [{job: j, timeoutInMinutes: 5}]\n"
	failsWith(t, read(t, `{"job": "j", "key": "timeoutInMinutes"}`, data), `the job "j" is unknown: azure-pipelines.yml:2: the stage's name is the template expression`)
	same(t, read(t, `{"stage": "b", "job": "j", "key": "timeoutInMinutes"}`, data), "azure-pipelines.yml:5=5")
}
