package dockerbuild

import (
	"strconv"
	"strings"
	"testing"
)

// bakeHCL is a bake file of variables, a top level attribute, a base
// target and one that inherits it.
const bakeHCL = `variable "TAG" {
  default = "1.0"
}
variable "N" {
  type    = number
  default = "1.50"
}
variable "FROM_ENV" {}
REGISTRY = "r.example"
target "base" {
  args      = { A = "a", B = null }
  platforms = ["linux/amd64"]
}
target "app" {
  inherits = ["base"]
  tags = [
    "${REGISTRY}/app:${TAG}",
    "${REGISTRY}/app:${TAG}",
    "",
    "n${N}",
  ]
  args     = { C = 1.50, D = true, E = "$${x}" }
  contexts = { src = "./src", gone = "" }
}
`

// A target's attributes are what bake resolves: the inherited args merged
// key by key under its own, null dropped; tags with ${var} from the
// literal defaults, a typed default converted to its type, repeats and ""
// dropped; contexts without ""; and context and dockerfile at bake's
// defaults, at the target's line. Every tag holds under the variables of
// all, since the environment may change which bake drops. Planted breaks:
// merge replacing a map as a whole, which lost A; the type left
// unconverted, which gave n1.50; deduped leaving each tag its own
// variables.
func TestATargetIsWhatBakeResolves(t *testing.T) {
	f := file("docker-bake.hcl", bakeHCL)
	same(t, ext.Extract(t, `{"target": "app", "key": "tags[*]"}`, f),
		"docker-bake.hcl:17=r.example/app:1.0 key tags when target.app.tags[0], "+bakeEnv+"N, N_JSON, TAG or TAG_JSON",
		"docker-bake.hcl:20=n1.5 key tags when target.app.tags[1], "+bakeEnv+"N, N_JSON, TAG or TAG_JSON")
	same(t, ext.Extract(t, `{"target": "app", "key": "args[*]"}`, f),
		"docker-bake.hcl:11=a key A when target.app.args.A",
		"docker-bake.hcl:22=1.5 key C when target.app.args.C",
		"docker-bake.hcl:22=true key D when target.app.args.D",
		"docker-bake.hcl:22=${x} key E when target.app.args.E")
	same(t, ext.Extract(t, `{"target": "app", "key": "platforms[0]"}`, f), "docker-bake.hcl:12=linux/amd64 key platforms")
	same(t, ext.Extract(t, `{"target": "app", "key": "contexts[*]"}`, f), "docker-bake.hcl:23=./src key src when target.app.contexts.src")
	same(t, ext.Extract(t, `{"target": "*", "key": "context"}`, f),
		"docker-bake.hcl:10=. key context when target.base.context",
		"docker-bake.hcl:14=. key context when target.app.context")
	same(t, ext.Extract(t, `{"target": "app", "key": "dockerfile"}`, f), "docker-bake.hcl:14=Dockerfile key dockerfile")
}

// A variable's value is its default, converted to its type; one with no
// default is not literal, since only the environment sets it, and a top
// level attribute is a variable too. Planted break: a variable with no
// default read as "", literal, which buildx's empty string would be.
func TestAVariableIsItsDefault(t *testing.T) {
	f := file("docker-bake.hcl", bakeHCL)
	same(t, ext.Extract(t, `{"variable": "*"}`, f),
		"docker-bake.hcl:2=1.0 key TAG when variable.TAG, "+bakeEnv+"TAG or TAG_JSON",
		"docker-bake.hcl:6=1.5 key N when variable.N, "+bakeEnv+"N or N_JSON",
		"docker-bake.hcl:8= (not literal) key FROM_ENV when variable.FROM_ENV, "+bakeEnv+"FROM_ENV or FROM_ENV_JSON",
		"docker-bake.hcl:9=r.example key REGISTRY when variable.REGISTRY")
	same(t, ext.Extract(t, `{"variable": "TAG"}`, f), "docker-bake.hcl:2=1.0 key TAG when "+bakeEnv+"TAG or TAG_JSON")
}

// A value the file computes is not literal, and so is every tag of a list
// that holds one, since bake may drop any of them as a repeat; a variable
// with no default leaves what interpolates it not literal. Planted break:
// deduped keeping the literal tags literal beside a computed one.
func TestAComputedValueIsNotLiteral(t *testing.T) {
	f := file("docker-bake.hcl", `variable "V" {}
target "t" {
  tags = ["a", upper("b")]
  args = { X = "${V}", Y = "y" }
  dockerfile = "${V}.Dockerfile"
}
`)
	same(t, ext.Extract(t, `{"target": "t", "key": "tags[*]"}`, f),
		`docker-bake.hcl:3=a (not literal) key tags when target.t.tags[0]`,
		`docker-bake.hcl:3=upper("b") (not literal) key tags when target.t.tags[1]`)
	same(t, ext.Extract(t, `{"target": "t", "key": "args[*]"}`, f),
		`docker-bake.hcl:4="${V}" (not literal) key X when target.t.args.X, `+bakeEnv+"V or V_JSON",
		`docker-bake.hcl:4=y key Y when target.t.args.Y`)
	same(t, ext.Extract(t, `{"target": "t", "key": "dockerfile"}`, f), `docker-bake.hcl:5="${V}.Dockerfile" (not literal) key dockerfile when `+bakeEnv+"V or V_JSON")
}

// A JSON bake file reads as HCL's JSON syntax reads it, each string an HCL
// template, and two files are one definition: a target two files define
// is merged, the later's tags replacing the earlier's. Planted break: the
// files read each alone, which left the override's tags out.
func TestFilesAreOneDefinition(t *testing.T) {
	j := file("docker-bake.json", `{
  "variable": {"T": {"default": "2"}},
  "target": {
    "app": {"tags": ["x:${T}"], "args": {"N": 1.5}}
  }
}
`)
	o := file("docker-bake.override.hcl", "target \"app\" {\n  tags = [\"y:${T}\"]\n}\n")
	same(t, ext.Extract(t, `{"target": "app", "key": "tags[*]"}`, j), "docker-bake.json:4=x:2 key tags when target.app.tags[0], "+bakeEnv+"T or T_JSON")
	same(t, ext.Extract(t, `{"target": "app", "key": "tags[*]"}`, j, o), "docker-bake.override.hcl:2=y:2 key tags when target.app.tags[0], "+bakeEnv+"T or T_JSON")
	same(t, ext.Extract(t, `{"target": "app", "key": "args.N"}`, j, o), "docker-bake.json:4=1.5 key N")
}

// What bake refuses makes the rule unknown, naming the file and the line:
// an attribute bake does not know, a matrix, which the kind does not
// expand, a parent no file defines, a variable that refers to itself, and
// a list where bake takes a string. Planted break: target not checking
// the attributes, which read the file.
func TestWhatBakeRefusesIsAnError(t *testing.T) {
	for text, want := range map[string]string{
		"target \"t\" {\n  tag = [\"a\"]\n}\n":                                         "docker-bake.hcl:1: the target t sets tag, an attribute bake does not know",
		"target \"t\" {\n  matrix = { v = [\"a\"] }\n}\n":                              "has a matrix",
		"target \"t\" {\n  inherits = [\"p\"]\n}\n":                                    `inherits "p", which no file defines`,
		"variable \"A\" {\n  default = \"${A}\"\n}\ntarget \"t\" {\n  tags = [A]\n}\n": "refers to itself",
		"target \"t\" {\n  context = [\"a\"]\n}\n":                                     "sets context to a list, where bake takes a string",
		"target \"t\" {\n": "docker-bake.hcl:",
	} {
		got := ext.Extract(t, `{"target": "t", "key": "tags[*]"}`, file("docker-bake.hcl", text))
		failsWith(t, got, want)
	}
}

// A spec is refused at load for no selector, two, a key a selector does
// not take, a target with no key, and a key that starts at no attribute
// the kind reads. Planted break: parseSpec taking the first selector set.
func TestASpecIsRefused(t *testing.T) {
	for spec, want := range map[string]string{
		`{}`:                                       "set one of",
		`{"target": "a", "variable": "b"}`:         "set one of",
		`{"directive": "syntax", "key": "x"}`:      "key is for target and variable alone",
		`{"target": "a"}`:                          "key is required with target",
		`{"target": "a", "key": "output"}`:         "starts at no attribute the kind reads",
		`{"target": "a.b", "key": "tags"}`:         "is no name bake takes",
		`{"directive": "nope"}`:                    "is none BuildKit reads",
		`{"ignored": "all"}`:                       `ignored is "all"`,
		`{"ignored": "patterns", "context": "a"}`:  "context is for ignored: copies alone",
		`{"ignored": "copies", "context": "../a"}`: "write a directory from the root",
	} {
		if got := ext.Refusal(t, spec); !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want %q", spec, got, want)
		}
	}
}

// key reads below a variable whose default is a list or an object, each
// item at its own line, a typed list converted item by item; a key at the
// list itself is refused, since a rule needs a value. Planted break:
// variables ignoring the steps, which gave the list's text.
func TestAKeyReadsBelowAVariable(t *testing.T) {
	f := file("docker-bake.hcl", "variable \"L\" {\n  type = list(string)\n  default = [\n    1,\n    \"b\",\n  ]\n}\nO = { k = \"v\" }\n")
	same(t, ext.Extract(t, `{"variable": "L", "key": "[*]"}`, f),
		"docker-bake.hcl:4=1 key L when variable.L[0], "+bakeEnv+"L or L_JSON",
		"docker-bake.hcl:5=b key L when variable.L[1], "+bakeEnv+"L or L_JSON")
	same(t, ext.Extract(t, `{"variable": "O", "key": "k"}`, f), "docker-bake.hcl:8=v key k")
	failsWith(t, ext.Extract(t, `{"variable": "L"}`, f), "docker-bake.hcl:3:")
}

// A variable with a type and no default is null to bake, as the
// environment leaves it: read alone it is not literal, and a template or a
// list of strings that holds it is refused, as bake refuses it. Planted
// break: defaultOf leaving it not literal, which read the tag as a value.
func TestATypedVariableWithNoDefaultIsNull(t *testing.T) {
	f := file("docker-bake.hcl", "variable \"V\" {\n  type = bool\n}\ntarget \"t\" {\n  tags = [\"x-${V}\"]\n}\ntarget \"u\" {\n  platforms = [V]\n}\n")
	same(t, ext.Extract(t, `{"variable": "V"}`, f), "docker-bake.hcl:1= (not literal) key V when "+bakeEnv+"V or V_JSON")
	failsWith(t, ext.Extract(t, `{"target": "t", "key": "tags[*]"}`, f), "docker-bake.hcl:5: bake refuses a null in a string template")
	failsWith(t, ext.Extract(t, `{"target": "u", "key": "platforms[*]"}`, f), "docker-bake.hcl:8: the target u sets in platforms null")
}

// A typed default of a map, an object or a set converts as bake converts
// it, each value at its own line, a set's at the default's; one with a
// part the file computes is not literal. Planted break: member giving a
// map's value the default's line, which named line 3 for 4.
func TestATypedDefaultConvertsPartByPart(t *testing.T) {
	f := file("docker-bake.hcl", `variable "M" {
  type = map(string)
  default = {
    a = 1
  }
}
variable "O" {
  type = object({ b = bool })
  default = { b = "true" }
}
variable "S" {
  type = set(string)
  default = ["y", "x", "y"]
}
variable "C" {
  type = list(string)
  default = ["a", upper("b")]
}
`)
	same(t, ext.Extract(t, `{"variable": "M", "key": "a"}`, f), "docker-bake.hcl:4=1 key a when "+bakeEnv+"M or M_JSON")
	same(t, ext.Extract(t, `{"variable": "O", "key": "b"}`, f), "docker-bake.hcl:9=true key b when "+bakeEnv+"O or O_JSON")
	same(t, ext.Extract(t, `{"variable": "S", "key": "[*]"}`, f),
		"docker-bake.hcl:13=x key S when variable.S[0], "+bakeEnv+"S or S_JSON",
		"docker-bake.hcl:13=y key S when variable.S[1], "+bakeEnv+"S or S_JSON")
	same(t, ext.Extract(t, `{"variable": "C", "key": "[*]"}`, f), `docker-bake.hcl:17=["a", upper("b")] (not literal) key C when variable.C, `+bakeEnv+"C or C_JSON")
	failsWith(t, ext.Extract(t, `{"variable": "M"}`, file("docker-bake.hcl", "variable \"M\" {\n  type = number\n  default = [1]\n}\n")), "docker-bake.hcl:1: the default of the variable M is no number, which bake refuses")
}

// inherits is a list of names: null inherits nothing, a list with a name
// the file computes or a value it computes leaves every value of the
// target not literal, and a string is refused, as bake's decode refuses
// it. Planted break: inherited taking a computed list as literal, which
// read the tag as literal.
func TestInheritsIsAListOfNames(t *testing.T) {
	for text, want := range map[string]string{
		"inherits = null":         "docker-bake.hcl:3=a key tags",
		`inherits = [upper("p")]`: "docker-bake.hcl:3=a (not literal) key tags",
		`inherits = upper("p")`:   "docker-bake.hcl:3=a (not literal) key tags",
		`inherits = "p"`:          "error: docker-bake.hcl:2: the target t inherits a value that is no list of names",
		`inherits = [["p"]]`:      "docker-bake.hcl:3=a (not literal) key tags",
	} {
		f := file("docker-bake.hcl", "target \"t\" {\n  "+text+"\n  tags = [\"a\"]\n}\ntarget \"p\" {}\n")
		if got := strings.Join(shown(ext.Extract(t, `{"target": "t", "key": "tags[0]"}`, f)), "\n"); !strings.HasPrefix(got, want) {
			t.Errorf("%s: got %q, want %q", text, got, want)
		}
	}
}

// A file named neither .hcl nor .json is read as HCL, else as JSON, as
// bake reads it, and one that is neither refuses HCL's error. Only
// variable, target, group and function blocks are read, each with one
// label. Planted break: file not falling back to JSON, which refused the
// JSON file.
func TestAFileOfAnotherNameAndItsBlocks(t *testing.T) {
	same(t, ext.Extract(t, `{"variable": "A"}`, file("bake", "A = \"1\"\ngroup \"g\" {}\nfunction \"f\" {}\n")), "bake:1=1 key A")
	same(t, ext.Extract(t, `{"variable": "A"}`, file("bake", `{"variable": {"A": {"default": "2"}}}`)), "bake:1=2 key A when "+bakeEnv+"A or A_JSON")
	failsWith(t, ext.Extract(t, `{"variable": "A"}`, file("bake", "A = \n")), "bake:")
	failsWith(t, ext.Extract(t, `{"variable": "A"}`, file("docker-bake.hcl", "image \"x\" {}\n")), "docker-bake.hcl:1: a image block is none bake reads")
	failsWith(t, ext.Extract(t, `{"variable": "A"}`, file("docker-bake.hcl", "target {}\n")), "docker-bake.hcl:1: a target block takes one label")
}

// An object's key is a bare name or a quoted string; one with a template
// the file computes makes the whole map not literal, and a key written
// twice keeps the later value, as HCL does. Planted break: node keeping a
// map whose key the file computes, which read labels as literal.
func TestAnObjectKeyTheFileComputes(t *testing.T) {
	f := file("docker-bake.hcl", "V = \"k\"\ntarget \"t\" {\n  args = { \"q\" = \"1\", a = \"2\", a = \"3\" }\n  labels = { \"${V}\" = \"x\" }\n  contexts = { (V) = \"y\" }\n}\n")
	same(t, ext.Extract(t, `{"target": "t", "key": "args[*]"}`, f),
		"docker-bake.hcl:3=1 key q when target.t.args.q",
		"docker-bake.hcl:3=3 key a when target.t.args.a")
	same(t, ext.Extract(t, `{"target": "t", "key": "labels[*]"}`, f), `docker-bake.hcl:4={ "${V}" = "x" } (not literal) key labels when target.t.labels`)
	same(t, ext.Extract(t, `{"target": "t", "key": "contexts[*]"}`, f), `docker-bake.hcl:5={ (V) = "y" } (not literal) key contexts when target.t.contexts`)
}

// A value read through a variable block holds unless the environment
// docker buildx bake runs in sets the variable, or the variable with _JSON
// appended, which replaces even a top level attribute of the same name; a
// bare top level attribute the environment leaves as it is. buildx
// v0.39.1 ran c04 with TAG, V and W set to fromenv and printed the one tag
// img:fromenv and both args fromenv, and ran c20 with REG set and kept
// docker.io/x. Planted breaks: overrides naming a bare attribute too, which
// gave REG's tag a condition; variable not recording a block an attribute
// shadows, which left TAG out of the tags' condition; a name_JSON block
// left out of the reckoning, which named V_JSON.
func TestTheEnvironmentReplacesAVariable(t *testing.T) {
	c04 := file("docker-bake.hcl", `TAG = "attr"
variable "V" { default = "d" }
variable "TAG" { default = "blockdefault" }
variable "W" {}
target "t" {
  tags = ["img:${TAG}", "img:${V}"]
  args = { W = W, V = V }
}
`)
	same(t, ext.Extract(t, `{"target": "t", "key": "tags[*]"}`, c04),
		"docker-bake.hcl:6=img:attr key tags when target.t.tags[0], "+bakeEnv+"TAG, TAG_JSON, V or V_JSON",
		"docker-bake.hcl:6=img:d key tags when target.t.tags[1], "+bakeEnv+"TAG, TAG_JSON, V or V_JSON")
	same(t, ext.Extract(t, `{"target": "t", "key": "args[*]"}`, c04),
		"docker-bake.hcl:7=W (not literal) key W when target.t.args.W, "+bakeEnv+"W or W_JSON",
		"docker-bake.hcl:7=d key V when target.t.args.V, "+bakeEnv+"V or V_JSON")
	same(t, ext.Extract(t, `{"variable": "TAG"}`, c04), "docker-bake.hcl:1=attr key TAG when "+bakeEnv+"TAG or TAG_JSON")
	c20 := file("docker-bake.hcl", "REG = \"docker.io\"\ntarget \"t\" { tags = [\"${REG}/x\"] }\n")
	same(t, ext.Extract(t, `{"target": "t", "key": "tags[0]"}`, c20), "docker-bake.hcl:2=docker.io/x key tags")
	same(t, ext.Extract(t, `{"variable": "REG"}`, c20), "docker-bake.hcl:1=docker.io key REG")
	both := file("docker-bake.json", `{"variable": {"V": {"default": "a"}, "V_JSON": {"default": "b"}}, "target": {"t": {"tags": ["${V}"]}}}`)
	same(t, ext.Extract(t, `{"target": "t", "key": "tags[0]"}`, both), "docker-bake.json:1=a key tags when "+bakeEnv+"V")
}

// What a variable decides beyond its own value holds under it too: a value
// a null of it lets through from a parent, a default bake fills in for an
// empty string of it, and every value of a target that inherits through
// it. Planted breaks: merge skipping the null without its variables, which
// gave the parent's dockerfile alone; withDefaults dropping them, which
// gave the context alone; block leaving out the inherits' variables.
func TestWhatAVariableDecidesHoldsUnderIt(t *testing.T) {
	f := file("docker-bake.hcl", `variable "D" { type = string }
variable "E" { default = "" }
variable "P" { default = "p" }
target "p" { dockerfile = "p.Dockerfile" }
target "t" {
  inherits = ["p"]
  dockerfile = D
  context = E
}
target "u" {
  inherits = [P]
}
`)
	same(t, ext.Extract(t, `{"target": "t", "key": "dockerfile"}`, f), "docker-bake.hcl:4=p.Dockerfile key dockerfile when "+bakeEnv+"D or D_JSON")
	same(t, ext.Extract(t, `{"target": "t", "key": "context"}`, f), "docker-bake.hcl:5=. key context when "+bakeEnv+"E or E_JSON")
	same(t, ext.Extract(t, `{"target": "u", "key": "dockerfile"}`, f), "docker-bake.hcl:4=p.Dockerfile key dockerfile when "+bakeEnv+"P or P_JSON")
}

// A top level attribute a later file sets again is the later file's, as
// buildx merges the files and drops HCL's error for it: c10 printed
// args.A = "2". Planted break: attr keeping the first file's.
func TestALaterFileSetsAnAttributeAgain(t *testing.T) {
	base := file("docker-bake.hcl", "A = \"1\"\ntarget \"t\" { args = { A = A } }\n")
	over := file("docker-bake.override.hcl", "A = \"2\"\n")
	same(t, ext.Extract(t, `{"target": "t", "key": "args.A"}`, base, over), "docker-bake.hcl:2=2 key A")
	same(t, ext.Extract(t, `{"variable": "A"}`, base, over), "docker-bake.override.hcl:1=2 key A")
}

// A null bake leaves unset, which the environment may replace, comes as
// the text the file wrote, not literal, under the variable, so the key has
// a value: buildx v0.39.1 printed target "false" with V0=0 set (case 302
// of the corpus). A null nothing replaces gives none. Planted break: walk
// dropping every null, which said the key had no value.
func TestANullTheEnvironmentMayReplaceIsAValue(t *testing.T) {
	f := file("docker-bake.hcl", "variable \"V0\" {\n  type = bool\n}\ntarget \"t\" {\n  target = \"${V0}\"\n  args = { A = V0, B = null }\n}\n")
	same(t, ext.Extract(t, `{"target": "t", "key": "target"}`, f), `docker-bake.hcl:5="${V0}" (not literal) key target when `+bakeEnv+"V0 or V0_JSON")
	same(t, ext.Extract(t, `{"target": "t", "key": "args[*]"}`, f), "docker-bake.hcl:6=V0 (not literal) key A when target.t.args.A, "+bakeEnv+"V0 or V0_JSON")
}

// A key that ends at a list or a map is refused naming the path to it,
// with no key or with one; a variable with nothing to give says so
// without a key it does not have. Planted break: end naming the entry's
// key, which is empty without one.
func TestAListOrAMapIsNamedByItsPath(t *testing.T) {
	f := file("docker-bake.hcl", "L = [\"a\"]\nM = { k = \"v\" }\ntarget \"t\" {\n  tags = L\n}\n")
	failsWith(t, ext.Extract(t, `{"variable": "*"}`, f), "docker-bake.hcl:1: variable.L is a list, which is no value to compare; end the key in [*] for every item")
	failsWith(t, ext.Extract(t, `{"variable": "M"}`, f), "docker-bake.hcl:2: variable.M is a map, which is no value to compare; end the key in one of its keys")
	failsWith(t, ext.Extract(t, `{"target": "t", "key": "tags"}`, f), "docker-bake.hcl:4: target.t.tags is a list")
	same(t, ext.Extract(t, `{"variable": "N"}`, f), `no value: no variable of docker-bake.hcl, "N", has a value`)
	same(t, ext.Extract(t, `{"variable": "M", "key": "x"}`, f), `no value: no variable of docker-bake.hcl, "M", has a value at the key x`)
}

// A platform bake refuses makes the rule unknown at its line; one it takes
// reads as the file writes it. docker buildx bake v0.39.1 --print ran each
// of these in a pod (fix seat of #96) and refused exactly the ones marked
// so. Planted breaks: platformRefusal dropping the lone component's
// lookup, which took foo; escapesDecode taking any %, which took %2; the
// comma split left out, which refused two platforms; the count of
// components checked before the components, as containerd does not, which
// gave linux/arm/v7/ the count's reason for its empty component's.
func TestAPlatformBakeRefusesIsAnError(t *testing.T) {
	for p, refused := range map[string]bool{
		"linux/amd64": false, "linux/x y": true, "linux": false, "amd64": false, "X86_64": false,
		"foo": true, "linux/amd64/v2/x": true, "linux/*": true, "LOCAL": false,
		"linux/amd64,linux/arm64": false, "linux/amd64,foo": true,
		"windows(10.0.17763%2)/amd64": true, "windows(10.0.17763%41)/amd64": false,
		"Linux/AMD64": false, "linux/arm/v7": false, "macos": false, "windows(10.0+win32k)/amd64": false,
		"linux/amd64,": true, "linux(x": true, " linux/amd64": true, "linux/amd64/": true,
		"freebsd/riscv64/v1": false, "plan9(1)": false, "amd64(1)": true, "aarch64": false, "Darwin": false,
		"linux/arm/v7/": true,
	} {
		f := file("docker-bake.hcl", "target \"t\" {\n  platforms = [\n    \"linux/arm64\",\n    "+strconv.Quote(p)+",\n  ]\n}\n")
		got := ext.Extract(t, `{"target": "t", "key": "platforms[0]"}`, f)
		want := "docker-bake.hcl:3=linux/arm64 key platforms"
		if refused {
			want = "error: docker-bake.hcl:4: the target t sets the platform " + strconv.Quote(p) + ", which bake refuses: "
		}
		if g := strings.Join(shown(got), "\n"); !strings.HasPrefix(g, want) {
			t.Errorf("%q: got %q, want %q", p, g, want)
		}
	}
	for p, why := range map[string]string{
		"linux/arm/v7/":    `"" is no component containerd takes`,
		"linux/amd64/v2/x": "containerd takes an OS, an architecture and a variant at most",
	} {
		f := file("docker-bake.hcl", "target \"t\" {\n  platforms = ["+strconv.Quote(p)+"]\n}\n")
		failsWith(t, ext.Extract(t, `{"target": "t", "key": "platforms[0]"}`, f), "which bake refuses: "+why)
	}
}

// A JSON bake file's top keys are what HCL's JSON syntax gives bake: a
// group, a function and a // comment hold nothing the kind reads, another
// key is a variable as a top level attribute is, and variable or target
// that is no object of blocks is refused. Planted break: jsonTop reading a
// group as a variable, which gave it a value.
func TestAJSONFileTopKeys(t *testing.T) {
	f := file("docker-bake.json", `{"//": "c", "group": {"default": {"targets": ["t"]}}, "function": {}, "A": "1", "target": {"t": {"tags": ["${A}"]}}}`)
	same(t, ext.Extract(t, `{"variable": "*"}`, f), "docker-bake.json:1=1 key A when variable.A")
	same(t, ext.Extract(t, `{"target": "t", "key": "tags[0]"}`, f), "docker-bake.json:1=1 key tags")
	failsWith(t, ext.Extract(t, `{"variable": "*"}`, file("docker-bake.json", `{"variable": ["A"]}`)), "docker-bake.json:1: variable is an object of blocks by name")
}
