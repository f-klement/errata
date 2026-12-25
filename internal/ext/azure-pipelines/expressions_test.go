package azurepipelines

import "testing"

// nodePipeline is the pipeline the tests of the three syntaxes read: a variable,
// and a step whose version input reads it in each syntax.
const nodePipeline = `variables:
  NODE_VERSION: 20.11.1
  RUNTIME: $[ variables.NODE_VERSION ]
steps:
- checkout: self
- task: UseNode@1
  name: macro
  inputs:
    version: $(NODE_VERSION)
- task: UseNode@1
  name: template
  inputs:
    version: ${{ variables.NODE_VERSION }}
- task: UseNode@1
  name: runtime
  inputs:
    version: $[ variables.NODE_VERSION ]
- task: UseNode@1
  name: parameter
  inputs:
    version: ${{ parameters.node }}
`

// $(name) in a step's inputs is the variable's value at the line of the
// variable, as the gitlab-ci reader's is; so is ${{ variables.name }},
// which Azure reads at compile time. Planted breaks: expand returning n as
// written; compileVar not looking the variable up.
func TestAMacroAndATemplateVariableAreTheVariablesValue(t *testing.T) {
	same(t, read(t, `{"step": "macro", "key": "inputs.version"}`, nodePipeline), "azure-pipelines.yml:2=20.11.1")
	same(t, read(t, `{"step": "template", "key": "inputs.version"}`, nodePipeline), "azure-pipelines.yml:2=20.11.1")
}

// A runtime expression is not literal, and so is a template expression
// of a parameter, which a run may set at queue time, and a variable whose
// value is a runtime expression. Planted breaks: resolve not checking $[;
// resolve reading every ${{ }} as a variable.
func TestARuntimeExpressionAndAParameterAreNotLiteral(t *testing.T) {
	same(t, read(t, `{"step": "runtime", "key": "inputs.version"}`, nodePipeline), "azure-pipelines.yml:17=$[ variables.NODE_VERSION ] (not literal)")
	same(t, read(t, `{"step": "parameter", "key": "inputs.version"}`, nodePipeline), "azure-pipelines.yml:21=${{ parameters.node }} (not literal)")
	same(t, read(t, `{"variable": "RUNTIME"}`, nodePipeline), "azure-pipelines.yml:3=$[ variables.NODE_VERSION ] (not literal)")
}

// Each syntax decides an agree rule's verdict: the value the step's input
// gets agrees with .nvmrc's 20.11.1 through $(name) and ${{ variables }},
// and through $[ ] it is not literal, so the rule is unknown, not false.
// The rule's side is TestErrataRunsThePluginFromItsPin's, in the command's
// package; here the three values the rule compares.
func TestEachSyntaxDecidesTheVerdict(t *testing.T) {
	for step, want := range map[string]string{
		"macro":    "azure-pipelines.yml:2=20.11.1",
		"template": "azure-pipelines.yml:2=20.11.1",
		"runtime":  "azure-pipelines.yml:17=$[ variables.NODE_VERSION ] (not literal)",
	} {
		same(t, read(t, `{"step": "`+step+`", "key": "inputs.version"}`, nodePipeline), want)
	}
}

// A macro with text around it is the text with the variable's value in
// its place, at the line of the input; a macro of a variable no file sets,
// or of a predefined variable, leaves the input as written, not literal,
// since the pipeline's settings or the agent set it. A macro outside a
// step's inputs, env and script, and outside a job's pool, is not
// expanded by the agent, so it is not literal. Planted breaks: expand
// dropping the text after the last macro; isPredefined matching Build
// without its dot.
func TestAMacroAmongTextAndOneOfAVariableNoFileSets(t *testing.T) {
	data := `variables:
  V: "18"
  Build: mine
steps:
- script: echo node-$(V)-$(Build) on $(V)
  name: s
  displayName: build $(V)
  env:
    A: $(Build.SourceVersion)
    B: $(UNSET)
    C: x$(V)
    D: $($(V))
`
	same(t, read(t, `{"step": "s", "key": "script"}`, data), "azure-pipelines.yml:5=echo node-18-mine on 18")
	same(t, read(t, `{"step": "s", "key": "env[*]"}`, data),
		"azure-pipelines.yml:9=$(Build.SourceVersion) (not literal)",
		"azure-pipelines.yml:10=$(UNSET) (not literal)",
		"azure-pipelines.yml:11=x18",
		"azure-pipelines.yml:12=$($(V)) (not literal)")
	same(t, read(t, `{"step": "s", "key": "displayName"}`, data), "azure-pipelines.yml:7=build $(V) (not literal)")
}

// A variable whose own value holds a macro or an expression is not
// literal, and so is a macro of it: errata does not expand one variable
// into another. Planted break: valueOf not checking for $(.
func TestAVariableThatNamesAnotherIsNotLiteral(t *testing.T) {
	data := `variables:
  A: "1"
  B: $(A).2
  C: ${{ variables.A }}
steps:
- script: echo $(B)
  name: s
`
	same(t, read(t, `{"variable": "B"}`, data), "azure-pipelines.yml:3=$(A).2 (not literal)")
	same(t, read(t, `{"variable": "C"}`, data), "azure-pipelines.yml:4=${{ variables.A }} (not literal)")
	same(t, read(t, `{"step": "s", "key": "script"}`, data), "azure-pipelines.yml:6=echo $(B) (not literal)")
}

// A step that may set a variable before the step read makes a macro of a
// variable unknown: a task, a script that names setvariable, or a step a
// template expression decides. A checkout and a script that names none do
// not, nor does anything after the step read. Planted breaks: maySet
// ignoring tasks; stepKey passing every step as before.
func TestAStepBeforeThatMaySetTheVariableMakesItUnknown(t *testing.T) {
	head := "variables:\n  V: \"1\"\nsteps:\n- checkout: self\n"
	tail := "- script: echo $(V)\n  name: read\n- task: Later@1\n"
	same(t, read(t, `{"step": "read", "key": "script"}`, head+"- bash: echo hi\n"+tail), "azure-pipelines.yml:6=echo 1")
	for before, want := range map[string]string{
		"- task: Cache@2\n": `the task "Cache@2" at azure-pipelines.yml:5 runs before it`,
		"- pwsh: Write-Host '##vso[task.setVariable variable=V]2'\n": "the pwsh step at azure-pipelines.yml:5 names setvariable",
		"- publish: out\n":                      "the step at azure-pipelines.yml:5 runs a task before it",
		"- ${{ if true }}:\n  - script: echo\n": "a step before it is unknown",
	} {
		failsWith(t, read(t, `{"step": "read", "key": "script"}`, head+before+tail), want)
	}
}

// A job's pool expands macros, as Azure's schema shows a matrix choosing
// vmImage, and a container resource does not. Planted break: jobKey
// expanding macros under every key.
func TestWhereTheAgentExpandsMacros(t *testing.T) {
	data := `variables:
  IMG: ubuntu-24.04
resources:
  containers:
  - container: build
    image: node:$(IMG)
pool:
  vmImage: $(IMG)
jobs:
- job: test
  container: $(IMG)
  steps:
  - script: echo
`
	same(t, read(t, `{"job": "test", "key": "pool.vmImage"}`, data), "azure-pipelines.yml:2=ubuntu-24.04")
	same(t, read(t, `{"job": "test", "key": "container"}`, data), "azure-pipelines.yml:11=$(IMG) (not literal)")
	same(t, read(t, `{"container": "build", "key": "image"}`, data), "azure-pipelines.yml:6=node:$(IMG) (not literal)")
}
