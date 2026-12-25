package azurepipelines

import (
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// The three shapes Azure reads: a pipeline of stages, one of jobs in an
// implicit stage, and one of steps in an implicit job, each with its
// keys. Planted breaks: jobScope reading jobs before stages; inJobs
// taking the stage's name for a job's.
func TestThePipelineShapes(t *testing.T) {
	stages := "stages:\n- stage: build\n  jobs:\n  - job: test\n    pool: {vmImage: ubuntu-24.04}\n    steps: [{script: echo}]\n"
	jobs := "jobs:\n- job: test\n  pool: {vmImage: windows-2025}\n  steps: [{script: echo}]\n- deployment: ship\n  pool: {vmImage: ubuntu-24.04}\n"
	steps := "pool: {vmImage: macOS-15}\nsteps: [{script: echo}]\n"
	same(t, read(t, `{"job": "test", "key": "pool.vmImage"}`, stages), "azure-pipelines.yml:5=ubuntu-24.04")
	same(t, read(t, `{"stage": "build", "job": "test", "key": "pool.vmImage"}`, stages), "azure-pipelines.yml:5=ubuntu-24.04")
	same(t, read(t, `{"job": "test", "key": "pool.vmImage"}`, jobs), "azure-pipelines.yml:3=windows-2025")
	same(t, read(t, `{"job": "ship", "key": "pool.vmImage"}`, jobs), "azure-pipelines.yml:6=ubuntu-24.04")
	same(t, read(t, `{"key": "pool.vmImage"}`, steps), "azure-pipelines.yml:1=macOS-15")
	failsWith(t, read(t, `{"key": "pool.vmImage"}`, jobs), "azure-pipelines.yml: the pipeline has jobs; name the job to read with job")
	failsWith(t, read(t, `{"job": "test", "key": "pool.vmImage"}`, steps), "the pipeline has steps alone, one implicit job; leave out job")
	failsWith(t, read(t, `{"stage": "s", "job": "test", "key": "pool.vmImage"}`, jobs), "the pipeline has jobs and no stages; leave out stage")
	failsWith(t, read(t, `{"job": "nope", "key": "pool"}`, jobs), `azure-pipelines.yml holds no job "nope"`)
	failsWith(t, read(t, `{"key": "pool"}`, "trigger: none\n"), "holds no stages, jobs, steps or extends")
}

// A job that sets no pool runs in its stage's, else the pipeline's.
// Planted break: jobStart skipping the stage's pool.
func TestAJobRunsInTheNearestPool(t *testing.T) {
	data := "pool: {vmImage: root}\nstages:\n- stage: a\n  pool: {vmImage: stage}\n  jobs: [{job: j, steps: [{script: x}]}]\n- stage: b\n  jobs: [{job: k, steps: [{script: x}]}]\n"
	same(t, read(t, `{"job": "j", "key": "pool.vmImage"}`, data), "azure-pipelines.yml:4=stage")
	same(t, read(t, `{"job": "k", "key": "pool.vmImage"}`, data), "azure-pipelines.yml:1=root")
}

// Two stages that hold a job of one name need stage to tell them apart.
// Planted break: pick taking the first of two jobs.
func TestTwoJobsOfOneNameNeedTheirStage(t *testing.T) {
	data := "stages:\n- stage: a\n  jobs: [{job: j, timeoutInMinutes: 5}]\n- stage: b\n  jobs: [{job: j, timeoutInMinutes: 9}]\n"
	failsWith(t, read(t, `{"job": "j", "key": "timeoutInMinutes"}`, data), `azure-pipelines.yml:3 and azure-pipelines.yml:5 both hold a job "j"; name its stage with stage`)
	same(t, read(t, `{"stage": "b", "job": "j", "key": "timeoutInMinutes"}`, data), "azure-pipelines.yml:5=9")
}

// A step is selected by its name, its id, or else by its displayName when
// one step alone has it. Planted break: stepAt taking the first of two
// displayNames.
func TestAStepIsSelectedByNameOrDisplayName(t *testing.T) {
	data := "steps:\n- task: A@1\n  displayName: Setup\n  inputs: {v: a}\n- task: B@1\n  name: setup\n  inputs: {v: b}\n- task: C@1\n  displayName: Twice\n- task: D@1\n  displayName: Twice\n"
	same(t, read(t, `{"step": "setup", "key": "task"}`, data), "azure-pipelines.yml:5=B@1")
	same(t, read(t, `{"step": "Setup", "key": "inputs.v"}`, data), "azure-pipelines.yml:4=a")
	failsWith(t, read(t, `{"step": "Twice", "key": "task"}`, data), "azure-pipelines.yml:8 and azure-pipelines.yml:10 both have the displayName \"Twice\"")
	failsWith(t, read(t, `{"step": "none", "key": "task"}`, data), `the job holds no step whose name or displayName is "none"`)
}

// A step whose name or displayName a template expression writes may be
// the step named, so the step is unknown, unless a step's id is the name,
// which one step of a job alone may have. Planted breaks: stepsNamed
// passing over an expression's name; writtenName reading displayName
// alone.
func TestAStepATemplateExpressionNamesMayBeTheOneRead(t *testing.T) {
	data := "steps:\n- task: A@1\n  displayName: n\n  inputs: {v: one}\n- task: B@1\n  name: ${{ parameters.x }}\n  inputs: {v: two}\n- task: C@1\n  name: id\n  inputs: {v: three}\n"
	failsWith(t, read(t, `{"step": "n", "key": "inputs.v"}`, data), `the step "n" is unknown: azure-pipelines.yml:6: the step's name is the template expression "${{ parameters.x }}"`)
	same(t, read(t, `{"step": "id", "key": "inputs.v"}`, data), "azure-pipelines.yml:10=three")
	shown := "steps:\n- task: A@1\n  displayName: n\n  inputs: {v: one}\n- task: D@1\n  displayName: pre ${{ parameters.y }}\n"
	failsWith(t, read(t, `{"step": "n", "key": "inputs.v"}`, shown), `azure-pipelines.yml:6: the step's displayName is the template expression "pre ${{ parameters.y }}"`)
}

// stepsYML is a step template with a parameter.
const stepsYML = `parameters:
- name: node
  default: "20"
steps:
- task: UseNode@1
  name: setup_node
  inputs:
    versionSpec: ${{ parameters.node }}
    fixed: "22.1.0"
`

// A local template is read in its place, from the including file's
// directory or from the top with a leading /, and each value is at its own
// file's line; a parameter is not literal. @self names the pipeline's own
// repository, so a path before it is local. Planted breaks: templateName
// ignoring the leading /; item keeping the template: item itself;
// ownRepository reading @self as another repository.
func TestALocalTemplateIsFollowed(t *testing.T) {
	tpl := accepttest.File("ci/steps.yml", stepsYML)
	for _, ref := range []string{"ci/steps.yml", "/ci/steps.yml", "ci/steps.yml@self"} {
		data := "jobs:\n- job: test\n  steps:\n  - template: " + ref + "\n    parameters: {node: \"18\"}\n"
		same(t, read(t, `{"job": "test", "step": "setup_node", "key": "inputs.fixed", "templates": ["ci/*.yml"]}`, data, tpl), "ci/steps.yml:9=22.1.0")
		same(t, read(t, `{"job": "test", "step": "setup_node", "key": "inputs.versionSpec", "templates": ["ci/*.yml"]}`, data, tpl), "ci/steps.yml:8=${{ parameters.node }} (not literal)")
	}
	nested := accepttest.File("ci/jobs.yml", "jobs:\n- job: test\n  steps:\n  - template: steps.yml\n")
	same(t, read(t, `{"job": "test", "step": "setup_node", "key": "inputs.fixed", "templates": ["ci/*.yml"]}`, "jobs:\n- template: ci/jobs.yml\n", nested, tpl), "ci/steps.yml:9=22.1.0")
	rooted := accepttest.File("ci/jobs.yml", "jobs:\n- job: test\n  steps:\n  - template: /ci/steps.yml\n")
	same(t, read(t, `{"job": "test", "step": "setup_node", "key": "inputs.fixed", "templates": ["ci/*.yml"]}`, "jobs:\n- template: ci/jobs.yml\n", rooted, tpl), "ci/steps.yml:9=22.1.0")
}

// A template errata cannot read makes what it may hold unknown: one in
// another repository, one an expression names, one the entry does not
// send, and one it lists that is not there. A value it cannot hold is
// still known. Planted breaks: template reading a name with @ as local;
// pick passing a job an unknown list may hold.
func TestATemplateErrataCannotReadMakesWhatItHoldsUnknown(t *testing.T) {
	for ref, want := range map[string]string{
		"steps.yml@templates":     `azure-pipelines.yml:5: the template "steps.yml@templates" is in the repository resource after the @`,
		"${{ parameters.which }}": `is named by an expression`,
		"ci/other.yml":            `the template ci/other.yml is not sent; add ci/other.yml to templates`,
		"ci/gone.yml":             `the template ci/gone.yml is not in the repository, and Azure Pipelines refuses the run`,
		"../../outside.yml":       `names a file outside the repository`,
	} {
		data := "jobs:\n- job: test\n  steps:\n  - script: echo\n  - template: " + ref + "\n  - task: UseNode@1\n    name: after\n    inputs: {v: \"1\"}\n"
		failsWith(t, read(t, `{"job": "test", "step": "missing", "key": "task", "templates": ["ci/gone.yml"]}`, data), want)
		same(t, read(t, `{"job": "test", "step": "after", "key": "inputs.v", "templates": ["ci/gone.yml"]}`, data), "azure-pipelines.yml:8=1")
	}
	failsWith(t, read(t, `{"job": "test", "key": "pool"}`, "jobs:\n- template: jobs.yml@central\n"), `the job "test" is unknown: azure-pipelines.yml:2: the template "jobs.yml@central"`)
}

// A conditional insertion decides what a list or a mapping holds, so a
// value it may set or a job it may hold is unknown. Planted break: item
// reading a ${{ if }} item as a step.
func TestAConditionalInsertionMakesWhatItMaySetUnknown(t *testing.T) {
	data := `variables:
  V: "1"
  ${{ if eq(variables['Build.SourceBranch'], 'refs/heads/main') }}:
    W: "2"
jobs:
- job: test
  pool:
    vmImage: ubuntu-latest
    ${{ if true }}:
      demands: x
  steps: [{script: echo}]
- ${{ if true }}:
  - job: other
`
	failsWith(t, read(t, `{"job": "test", "variable": "W"}`, data), `the variable W is unknown: azure-pipelines.yml:3: the template expression`)
	failsWith(t, read(t, `{"job": "test", "key": "pool.vmImage"}`, data), `azure-pipelines.yml:9: the template expression "${{ if true }}" may set the keys below it`)
	failsWith(t, read(t, `{"job": "other", "key": "pool"}`, data), `the job "other" is unknown: azure-pipelines.yml:12: the template expression`)
}

// A pipeline that extends a template runs the template's stages, with the
// pipeline's variables and the template's; one both set is unknown.
// Planted breaks: readPipeline not following extends; inRoots taking the
// first root that sets a variable.
func TestAPipelineThatExtendsATemplateRunsIt(t *testing.T) {
	base := accepttest.File("base.yml", "variables:\n  T: t\n  BOTH: b\nresources:\n  repositories:\n  - repository: tools\n    type: git\n    name: p/tools\n    ref: refs/tags/v2\nstages:\n- stage: s\n  jobs:\n  - job: j\n    pool: {vmImage: ubuntu-24.04}\n")
	data := "variables:\n  P: p\n  BOTH: a\nextends:\n  template: base.yml\n  parameters: {x: 1}\n"
	spec := func(rest string) string { return `{"templates": ["base.yml"], ` + rest + `}` }
	same(t, read(t, spec(`"job": "j", "key": "pool.vmImage"`), data, base), "base.yml:14=ubuntu-24.04")
	same(t, read(t, spec(`"job": "j", "variable": "P"`), data, base), "azure-pipelines.yml:2=p")
	same(t, read(t, spec(`"job": "j", "variable": "T"`), data, base), "base.yml:2=t")
	failsWith(t, read(t, spec(`"job": "j", "variable": "BOTH"`), data, base), "azure-pipelines.yml:3 and base.yml:3 both set the variable BOTH")
	same(t, read(t, spec(`"repository": "tools", "key": "ref"`), data, base), "base.yml:9=refs/tags/v2")
	failsWith(t, read(t, `{"job": "j", "key": "pool"}`, "extends:\n  template: base.yml@central\n"), `the template "base.yml@central" is in the repository resource`)
}

// Resources are read by alias, a container's image and a repository's ref
// and endpoint. Planted break: resourcesOf matching on the list's name.
func TestResourcesAreReadByAlias(t *testing.T) {
	data := `resources:
  containers:
  - container: linux
    image: ubuntu:24.04
    endpoint: registry
  repositories:
  - repository: templates
    type: github
    name: org/templates
    ref: refs/tags/v1.0
    endpoint: github
steps: [{script: echo}]
`
	same(t, read(t, `{"container": "linux", "key": "image"}`, data), "azure-pipelines.yml:4=ubuntu:24.04")
	same(t, read(t, `{"repository": "templates", "key": "ref"}`, data), "azure-pipelines.yml:10=refs/tags/v1.0")
	same(t, read(t, `{"repository": "templates", "key": "endpoint"}`, data), "azure-pipelines.yml:11=github")
	failsWith(t, read(t, `{"container": "windows", "key": "image"}`, data), `azure-pipelines.yml declares no container resource "windows"`)
}

// A list item that is a template expression, as `- ${{ parameters.pre }}`
// in Azure's Template parameters page, inserts items errata cannot see:
// what it may hold is unknown, and a step, job or stage found by its name
// after it is read, since Azure refuses two of one name, as is a variable
// set after it, the last setting winning. Planted break: item refusing a
// scalar item as no mapping.
func TestAnItemThatIsATemplateExpressionIsUnknown(t *testing.T) {
	steps := "steps:\n- ${{ parameters.pre }}\n- task: UseNode@1\n  name: s1\n  inputs: {v: \"1\"}\n- script: echo\n  displayName: shown\n"
	same(t, read(t, `{"step": "s1", "key": "inputs.v"}`, steps), "azure-pipelines.yml:5=1")
	failsWith(t, read(t, `{"step": "shown", "key": "script"}`, steps), `the step "shown" is unknown: azure-pipelines.yml:2: the template expression "${{ parameters.pre }}" inserts items of steps`)

	jobs := "jobs:\n- ${{ parameters.jobs }}\n- job: test\n  pool: {vmImage: ubuntu-24.04}\n  steps: [{script: echo}]\n"
	same(t, read(t, `{"job": "test", "key": "pool.vmImage"}`, jobs), "azure-pipelines.yml:4=ubuntu-24.04")
	failsWith(t, read(t, `{"job": "other", "key": "pool"}`, jobs), `the job "other" is unknown: azure-pipelines.yml:2: the template expression "${{ parameters.jobs }}" inserts items of jobs`)

	stages := "stages:\n- ${{ parameters.stages }}\n- stage: a\n  jobs:\n  - job: test\n    pool: {vmImage: ubuntu-24.04}\n    steps: [{script: echo}]\n"
	same(t, read(t, `{"stage": "a", "job": "test", "key": "pool.vmImage"}`, stages), "azure-pipelines.yml:6=ubuntu-24.04")
	failsWith(t, read(t, `{"job": "test", "key": "pool"}`, stages), `the job "test" is unknown: azure-pipelines.yml:2: the template expression "${{ parameters.stages }}" inserts items of stages`)

	vars := "variables:\n- {name: B, value: \"0\"}\n- ${{ parameters.vars }}\n- {name: A, value: \"1\"}\nsteps: [{script: echo}]\n"
	same(t, read(t, `{"variable": "A"}`, vars), "azure-pipelines.yml:4=1")
	failsWith(t, read(t, `{"variable": "B"}`, vars), `the variable B is unknown: azure-pipelines.yml:3: the template expression "${{ parameters.vars }}" inserts items of variables`)
}

// An extends whose template a template expression decides names the
// expression, not a missing template. Planted break: extended skipping the
// check of its keys.
func TestAnExtendsAnExpressionDecidesNamesIt(t *testing.T) {
	failsWith(t, read(t, `{"job": "j", "key": "pool"}`, "extends:\n  ${{ if true }}:\n    template: u.yml\n  ${{ else }}:\n    template: t.yml\n"), `azure-pipelines.yml:2: the template expression "${{ if true }}" decides the template extends names`)
	failsWith(t, read(t, `{"job": "j", "key": "pool"}`, "extends: ${{ parameters.base }}\n"), `azure-pipelines.yml:1: extends is the template expression "${{ parameters.base }}"`)
	failsWith(t, read(t, `{"job": "j", "key": "pool"}`, "extends: {parameters: {x: 1}}\n"), "extends names no template")
}
