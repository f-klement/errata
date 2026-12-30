package terraform

import (
	"os"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// fixture is testdata/lock/name, sent as path.
func fixture(t *testing.T, name, path string) wire.File {
	t.Helper()
	data, err := os.ReadFile("testdata/lock/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return wire.File{Path: path, Data: data}
}

// The lock files terraform providers lock (Terraform 1.17.3) and tofu
// providers lock (OpenTofu 1.13.13) wrote for testdata/lock/main.tf, read
// as each pins hashicorp/random: its version, its constraints, which the
// tools write normalised (">= 3.5, < 4.0" became ">= 3.5.0, < 4.0.0"), and
// each of its hashes, 15 and 30, each on its own line. The short address
// matches both registries; a full one only its own.
func TestTheLockFilesTheToolsWrote(t *testing.T) {
	for _, c := range []struct{ fixture, provider, version, constraints string }{
		{"terraform.lock.hcl", "hashicorp/random", "infra/.terraform.lock.hcl:26=3.9.1", "infra/.terraform.lock.hcl:27=>= 3.5.0, < 4.0.0"},
		{"tofu.lock.hcl", "hashicorp/random", "infra/.terraform.lock.hcl:32=3.9.1", "infra/.terraform.lock.hcl:33=>= 3.5.0, < 4.0.0"},
		{"terraform.lock.hcl", "Registry.Terraform.io/HashiCorp/Null", "infra/.terraform.lock.hcl:5=3.2.4", "infra/.terraform.lock.hcl:6=~> 3.2.0"},
		{"tofu.lock.hcl", "registry.opentofu.org/hashicorp/null", "infra/.terraform.lock.hcl:5=3.2.4", "infra/.terraform.lock.hcl:6=~> 3.2.0"},
	} {
		lock := fixture(t, c.fixture, "infra/.terraform.lock.hcl")
		spec := func(key string) string {
			return `{"dir": "infra", "provider": "` + c.provider + `", "key": "` + key + `"}`
		}
		if got := read(t, spec("version"), lock); got != c.version {
			t.Errorf("%s %s version: got %q, want %q", c.fixture, c.provider, got, c.version)
		}
		if got := read(t, spec("constraints"), lock); got != c.constraints {
			t.Errorf("%s %s constraints: got %q, want %q", c.fixture, c.provider, got, c.constraints)
		}
	}
	hashes := shown(ext.Extract(t, `{"dir": "infra", "provider": "hashicorp/random", "key": "hashes"}`, fixture(t, "tofu.lock.hcl", "infra/.terraform.lock.hcl")))
	if len(hashes) != 30 || hashes[0] != "infra/.terraform.lock.hcl:35=h1:38E2VQmQDhws/3AL3D/EzBGuCseepyZRIswAOx8CqoQ=" {
		t.Errorf("got %d hashes, the first %q", len(hashes), hashes[0])
	}
	other := read(t, `{"dir": "infra", "provider": "registry.terraform.io/hashicorp/random", "key": "version"}`, fixture(t, "tofu.lock.hcl", "infra/.terraform.lock.hcl"))
	if want := "no value: infra/.terraform.lock.hcl pins no version of the provider registry.terraform.io/hashicorp/random"; other != want {
		t.Errorf("another registry: got %q, want %q", other, want)
	}
}

// requiredTF is a module that declares two providers, one in the old
// form, a module call, two terraform blocks and a backend.
const requiredTF = `terraform {
  required_version = ">= 1.5"
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 5.0"
    }
    google = "~> 6.1"
    mine = {
      source = "example.com/me/mine"
    }
  }
  backend "s3" {
    bucket = "state"
    key    = var.key
  }
}

terraform {
  required_version = "< 2.0.0"
}

module "vpc" {
  source  = "terraform-aws-modules/vpc/aws"
  version = "5.1.2"
}
`

// required_providers gives each provider's constraint and source, the
// old form's constraint under the source Terraform implies; every
// terraform block's required_version; a module call's source and version;
// the backend's type and a setting of it, not literal where it refers to
// a variable.
func TestTheModulesKeys(t *testing.T) {
	fs := files("m/main.tf", requiredTF)
	for spec, want := range map[string]string{
		`{"dir": "m", "provider": "hashicorp/aws", "key": "constraint"}`:                   "m/main.tf:6=~> 5.0",
		`{"dir": "m", "provider": "registry.terraform.io/hashicorp/aws", "key": "source"}`: "m/main.tf:5=hashicorp/aws",
		`{"dir": "m", "provider": "hashicorp/google", "key": "constraint"}`:                "m/main.tf:8=~> 6.1",
		`{"dir": "m", "provider": "hashicorp/google", "key": "source"}`:                    "no value: the required_providers of m set no source for the provider hashicorp/google",
		`{"dir": "m", "provider": "example.com/me/mine", "key": "source"}`:                 "m/main.tf:10=example.com/me/mine",
		`{"dir": "m", "provider": "me/mine", "key": "source"}`:                             "no value: the required_providers of m set no source for the provider me/mine",
		`{"dir": "m", "key": "required_version"}`:                                          "m/main.tf:2=>= 1.5\nm/main.tf:20=< 2.0.0",
		`{"dir": "m", "module": "vpc", "key": "source"}`:                                   "m/main.tf:24=terraform-aws-modules/vpc/aws",
		`{"dir": "m", "module": "vpc", "key": "version"}`:                                  "m/main.tf:25=5.1.2",
		`{"dir": "m", "module": "eks", "key": "version"}`:                                  "no value: no module block eks is declared in m",
		`{"dir": "m", "key": "backend"}`:                                                   "m/main.tf:13=s3",
		`{"dir": "m", "key": "backend.bucket"}`:                                            "m/main.tf:14=state",
		`{"dir": "m", "key": "backend.key"}`:                                               "m/main.tf:15=var.key (not literal)",
		`{"dir": "m", "key": "cloud.organization"}`:                                        "no value: m declares no cloud block",
	} {
		if got := read(t, spec, fs...); got != want {
			t.Errorf("%s: got %q, want %q", spec, got, want)
		}
	}
}

// Override files merge as Terraform documents (Override files): an
// override's required_version takes the place of every other, its backend
// the place of the backend, its required_providers entry the place of the
// entry of that name, and each argument of a module call or a variable the
// place of that argument alone. Override files merge after every primary
// file, in the order of their names, so z_override.tf wins over
// override.tf, which sorts first.
func TestOverrideFilesMergeAsTerraformDocuments(t *testing.T) {
	fs := files("m/main.tf", requiredTF+"variable \"region\" {\n  type    = string\n  default = \"eu\"\n}\n",
		"m/z_override.tf", "module \"vpc\" {\n  version = \"6.0.0\"\n}\nvariable \"region\" {\n  default = \"us\"\n}\n",
		"m/override.tf", "terraform {\n  required_version = \"~> 1.9\"\n  required_providers {\n    aws = { version = \"~> 6.0\" }\n  }\n  backend \"gcs\" {}\n}\nvariable \"region\" {\n  default = \"ap\"\n}\n")
	for spec, want := range map[string]string{
		`{"dir": "m", "key": "required_version"}`:                        "m/override.tf:2=~> 1.9",
		`{"dir": "m", "key": "backend"}`:                                 "m/override.tf:6=gcs",
		`{"dir": "m", "key": "backend.bucket"}`:                          "no value: the backend block sets no bucket",
		`{"dir": "m", "provider": "hashicorp/aws", "key": "constraint"}`: "m/override.tf:4=~> 6.0",
		`{"dir": "m", "module": "vpc", "key": "version"}`:                "m/z_override.tf:2=6.0.0",
		`{"dir": "m", "module": "vpc", "key": "source"}`:                 "m/main.tf:24=terraform-aws-modules/vpc/aws",
		`{"dir": "m", "variable": "region"}`:                             "m/z_override.tf:5=us",
	} {
		if got := read(t, spec, fs...); got != want {
			t.Errorf("%s: got %q, want %q", spec, got, want)
		}
	}
}

// A value converts to the variable's type as Terraform converts it, a
// number in its shortest form; a type the kind does not convert leaves
// the value not literal; and a value the type refuses, a default that
// refers to anything, and a tfvars file that calls a function for any
// declared variable, make Terraform refuse the module, so the read is an
// error naming the line.
func TestValuesAsTerraformTakesThem(t *testing.T) {
	for _, c := range []struct{ tf, tfvars, want string }{
		{"variable \"v\" {\n  type = string\n  default = 1.50\n}\n", "", "main.tf:3=1.5"},
		{"variable \"v\" {\n  default = 1e3\n}\n", "", "main.tf:2=1000"},
		{"variable \"v\" {\n  type = number\n}\n", "v = \"07\"\n", "terraform.tfvars:1=7"},
		{"variable \"v\" {\n  type = bool\n}\n", "v = \"true\"\n", "terraform.tfvars:1=true"},
		{"variable \"v\" {\n  type = list(string)\n}\n", "v = \"a\"\n", "terraform.tfvars:1=a (not literal)"},
		{"variable \"v\" {\n}\n", "v = \"${\"a\"}\"\n", "terraform.tfvars:1=\"${\"a\"}\" (not literal)"},
		{"variable \"v\" {\n}\n", "v = null\n", "terraform.tfvars:1=null (not literal)"},
		{"variable \"v\" {\n  type = number\n  default = \"x\"\n}\n", "", "error: main.tf:3: Terraform refuses the value of the variable v: a number is required"},
		{"variable \"v\" {\n  default = var.w\n}\n", "", "error: main.tf:2: Variables not allowed: Variables may not be used here."},
		{"variable \"v\" {\n  default = \"a\"\n}\nvariable \"w\" {}\n", "w = upper(\"a\")\n", "error: terraform.tfvars:1: Function calls not allowed: Functions may not be called here."},
		{"variable \"v\" {\n}\n", "v = [\"a\"]\n", "error: terraform.tfvars:1: the variable v is a list, which is no value to compare"},
		{"variable \"v\" {\n}\n", "", "no value: the variable v has no default and no file sets it; Terraform asks for it, or takes it from -var or TF_VAR_v"},
	} {
		fs := files("main.tf", c.tf)
		if c.tfvars != "" {
			fs = append(fs, files("terraform.tfvars", c.tfvars)...)
		}
		if got := read(t, `{"dir": ".", "variable": "v"}`, fs...); got != c.want {
			t.Errorf("%q with %q: got %q, want %q", c.tf, c.tfvars, got, c.want)
		}
	}
}

// What Terraform refuses to load, errata refuses to read: a variable
// declared twice, an override of a variable no primary file declares, a
// backend beside a cloud block, and a var file that is not there. A
// hidden .tf file is not the module's, so its second declaration is not
// one.
func TestWhatTerraformRefuses(t *testing.T) {
	v := "variable \"v\" {\n  default = \"a\"\n}\n"
	for _, c := range []struct {
		fs   []wire.File
		spec string
		want string
	}{
		{files("a.tf", v, "b.tf", "\n"+v), `{"dir": ".", "variable": "v"}`, "error: b.tf:2: Terraform refuses the variable v declared twice; it is declared at a.tf:1 too"},
		{files("a.tf", v, ".b.tf", "\n"+v), `{"dir": ".", "variable": "v"}`, "a.tf:2=a"},
		{files("a.tf", v, "x_override.tf", "variable \"w\" {}\n"), `{"dir": ".", "variable": "v"}`, "error: x_override.tf:1: Terraform refuses an override of the variable w, which no primary file declares"},
		{files("a.tf", "terraform {\n  backend \"s3\" {}\n}\nterraform {\n  cloud {}\n}\n"), `{"dir": ".", "key": "backend"}`, "error: a.tf:2: Terraform refuses a backend beside the cloud block at a.tf:5"},
		{files("a.tf", v), `{"dir": ".", "variable": "v", "var_files": ["prod.tfvars"]}`, "error: prod.tfvars: the var file is not there, and Terraform refuses a -var-file it cannot read"},
		{files("a.tf", "variable \"v\" {"), `{"dir": ".", "variable": "v"}`, "error: a.tf:1: Unclosed configuration block: There is no closing brace for this block before the end of the file. This may be caused by incorrect brace nesting elsewhere in this file."},
		{files("other/a.tf", v), `{"dir": ".", "variable": "v"}`, "no value: the root holds no .tf or .tf.json file, so it is no Terraform module"},
	} {
		if got := read(t, c.spec, c.fs...); got != c.want {
			t.Errorf("%s over %s: got %q, want %q", c.spec, c.fs[len(c.fs)-1].Path, got, c.want)
		}
	}
}

// On a file system that ignores case Terraform opens Terraform.tfvars for
// terraform.tfvars, and on one that does not it never does, so a value a
// file of that name may set is not literal; and so is the lock file's,
// beside a lock file of another case.
func TestAFileOfAnotherCaseMakesItsValueNotLiteral(t *testing.T) {
	fs := files("main.tf", "variable \"v\" {\n  default = \"a\"\n}\n", "Terraform.tfvars", "v = \"b\"\n")
	if got, want := read(t, `{"dir": ".", "variable": "v"}`, fs...), "main.tf:2=a (not literal)"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	lock := fixture(t, "terraform.lock.hcl", ".terraform.lock.hcl")
	got := read(t, `{"dir": ".", "provider": "hashicorp/null", "key": "version"}`, lock, wire.File{Path: ".Terraform.lock.hcl", Data: lock.Data})
	if want := ".terraform.lock.hcl:5=3.2.4 (not literal)"; got != want {
		t.Errorf("lock: got %q, want %q", got, want)
	}
}

// The description searches the directory for every file Terraform and
// OpenTofu read there, the var files beside them, and in any case the
// files Terraform opens by name; errata refuses none of it.
func TestTheDescriptionSearchesTheModulesDirectory(t *testing.T) {
	b := ext.Build(t, `{"dir": "infra/prod/", "variable": "region", "var_files": ["envs/prod.tfvars", "terraform.tfvars"]}`)
	if b.Error != nil {
		t.Fatal(*b.Error)
	}
	if err := b.Description.CheckSearches(wire.Protocol3); err != nil {
		t.Fatal(err)
	}
	s := b.Description.Searches
	got := *s[0].Dir + " " + strings.Join(s[0].Names, ",") + " " + strings.Join(s[0].Patterns, ",") + " | " + strings.Join(s[1].Patterns, ",")
	want := "infra/prod .terraform.lock.hcl,terraform.tfvars,terraform.tfvars.json,envs/prod.tfvars *.tf,*.tf.json,*.tofu,*.tofu.json,*.auto.tfvars,*.auto.tfvars.json | .terraform.lock.hcl,terraform.tfvars,terraform.tfvars.json,envs/prod.tfvars"
	if got != want || !s[1].Fold || string(b.Spec) != `{"dir":"infra/prod","variable":"region","var_files":["envs/prod.tfvars","terraform.tfvars"]}` {
		t.Errorf("got %s fold %v spec %s\nwant %s", got, s[1].Fold, b.Spec, want)
	}
}

// A spec that names no fact, two, a key its fact lacks, or a path errata
// cannot search is refused, saying what to write.
func TestSpecsAreRefused(t *testing.T) {
	for spec, want := range map[string]string{
		`{"variable": "v"}`:                                    "dir is required: the root module's directory, such as infra/prod, or . for the root",
		`{"dir": "../x", "variable": "v"}`:                     `dir is "../x"; write the module's directory below the root, such as infra/prod, with / between names and no . or .. as a name, or . for the root`,
		`{"dir": ".", "variable": "v", "module": "m"}`:         "name one of provider, module and variable, not two",
		`{"dir": ".", "provider": "aws", "key": "version"}`:    `provider is "aws"; write a source address, such as hashicorp/aws or registry.terraform.io/hashicorp/aws`,
		`{"dir": ".", "provider": "hashicorp/aws"}`:            "key is left out; a provider takes version, constraints, hashes, constraint, source",
		`{"dir": ".", "module": "m", "key": "count"}`:          `key is "count"; a module takes source, version`,
		`{"dir": ".", "variable": "v", "key": "default"}`:      "a variable takes no key: its value is what the entry reads",
		`{"dir": ".", "variable": "v", "var_files": ["../a"]}`: `the var file "../a" is not a path below dir; write it as terraform -chdir=<dir> reads -var-file, with / between names, no . or .. as a name, and no * or {`,
		`{"dir": ".", "key": "versions"}`:                      `key is "versions"; write required_version, backend, backend.<argument> or cloud.<argument>`,
		`{"dir": "."}`:                                         "key is required: required_version, backend, backend.<argument> or cloud.<argument>, or name a provider, a module or a variable",
		`{"dir": ".", "tool": "pulumi", "key": "backend"}`:     `tool is "pulumi"; write terraform or opentofu`,
		`{"dir": ".", "var_files": ["a"], "key": "backend"}`:   "var_files sets a variable's value, so it goes with variable",
	} {
		if got := ext.Refusal(t, spec); got != want {
			t.Errorf("%s: got %q, want %q", spec, got, want)
		}
	}
}

// A .tf.json file declares what a .tf file does, its blocks as JSON
// objects: required_providers' entries, and the cloud block with its
// nested workspaces block. In the native syntax an entry's key may be
// quoted, and a key the file computes names nothing, so its value is not
// the entry's version.
func TestJSONFilesAndQuotedKeys(t *testing.T) {
	fs := files("m/main.tf.json", `{"terraform": {
  "required_providers": {"aws": {"source": "hashicorp/aws", "version": "~> 5.0"}},
  "cloud": {"organization": "acme", "workspaces": {"name": "prod"}}
}}
`, "m/b.tf", "terraform {}\nlocals {\n  k = \"version\"\n}\n")
	for spec, want := range map[string]string{
		`{"dir": "m", "provider": "hashicorp/aws", "key": "constraint"}`: "m/main.tf.json:2=~> 5.0",
		`{"dir": "m", "key": "cloud.workspaces.name"}`:                   "m/main.tf.json:3=prod",
		`{"dir": "m", "key": "cloud.organization"}`:                      "m/main.tf.json:3=acme",
		`{"dir": "m", "key": "cloud.workspaces.tags"}`:                   "no value: the cloud block sets no workspaces.tags",
	} {
		if got := read(t, spec, fs...); got != want {
			t.Errorf("%s: got %q, want %q", spec, got, want)
		}
	}
	native := files("main.tf", "terraform {\n  required_providers {\n    aws = {\n      \"source\" = \"hashicorp/aws\"\n      (local.k) = \"~> 1.0\"\n    }\n    gcp = {\n      source = \"hashicorp/google\"\n      \"version\" = \"~> 6.0\"\n    }\n  }\n}\n")
	if got, want := read(t, `{"dir": ".", "provider": "hashicorp/aws", "key": "constraint"}`, native...), "no value: the required_providers of the root set no constraint for the provider hashicorp/aws"; got != want {
		t.Errorf("computed key: got %q, want %q", got, want)
	}
	if got, want := read(t, `{"dir": ".", "provider": "hashicorp/google", "key": "constraint"}`, native...), "main.tf:9=~> 6.0"; got != want {
		t.Errorf("quoted key: got %q, want %q", got, want)
	}
}

// More of what Terraform refuses, and of what a read finds nothing in:
// two backends, two required_providers blocks, a module call twice, an
// override file with two cloud blocks or of a module no file declares; no
// lock file, a provider the lock file does not pin, a lock file that does
// not parse, hashes that are no list, a module whose version a variable
// sets, and a source the file computes, which names no provider.
func TestMoreRefusalsAndNothings(t *testing.T) {
	lock := "provider \"registry.terraform.io/hashicorp/aws\" {\n  version = \"5.0.0\"\n  hashes = local.h\n}\n"
	for _, c := range []struct {
		fs   []wire.File
		spec string
		want string
	}{
		{files("a.tf", "terraform {\n  backend \"s3\" {}\n}\n", "b.tf", "terraform {\n  backend \"gcs\" {}\n}\n"), `{"dir": ".", "key": "backend"}`, "error: b.tf:2: Terraform refuses a backend declared twice; it is declared at a.tf:2 too"},
		{files("a.tf", "terraform {\n  required_providers {}\n}\n", "b.tf", "terraform {\n  required_providers {}\n}\n"), `{"dir": ".", "key": "required_version"}`, "error: b.tf:2: Terraform refuses a required_providers block declared twice; it is declared at a.tf:2 too"},
		{files("a.tf", "module \"m\" {}\n", "b.tf", "module \"m\" {}\n"), `{"dir": ".", "module": "m", "key": "source"}`, "error: b.tf:1: Terraform refuses the module m declared twice; it is declared at a.tf:1 too"},
		{files("a.tf", "terraform {}\n", "override.tf", "terraform {\n  cloud {}\n  cloud {}\n}\n"), `{"dir": ".", "key": "cloud.x"}`, "error: override.tf: Terraform refuses an override file with two backends or two cloud blocks"},
		{files("a.tf", "terraform {}\n", "override.tf", "module \"m\" {}\n"), `{"dir": ".", "module": "m", "key": "source"}`, "error: override.tf:1: Terraform refuses an override of the module m, which no primary file declares"},
		{files("a.tf", "module \"m\" {\n  version = var.v\n}\n"), `{"dir": ".", "module": "m", "key": "version"}`, "a.tf:2=var.v (not literal)"},
		{files("a.tf", "module \"m\" {}\n"), `{"dir": ".", "module": "m", "key": "version"}`, "no value: the module block m sets no version"},
		{files("a.tf", "terraform {\n  required_providers {\n    aws = { source = local.s }\n  }\n}\n"), `{"dir": ".", "provider": "hashicorp/aws", "key": "source"}`, "no value: the required_providers of the root set no source for the provider hashicorp/aws"},
		{files("a.tf", ""), `{"dir": ".", "provider": "hashicorp/aws", "key": "version"}`, "no value: the root holds no .terraform.lock.hcl; terraform init writes it"},
		{files(".terraform.lock.hcl", lock), `{"dir": ".", "provider": "hashicorp/null", "key": "version"}`, "no value: .terraform.lock.hcl pins no version of the provider hashicorp/null"},
		{files(".terraform.lock.hcl", lock), `{"dir": ".", "provider": "hashicorp/aws", "key": "hashes"}`, ".terraform.lock.hcl:3=local.h (not literal)"},
		{files(".terraform.lock.hcl", "provider {"), `{"dir": ".", "provider": "hashicorp/aws", "key": "version"}`, "error: .terraform.lock.hcl:1: Unclosed configuration block: There is no closing brace for this block before the end of the file. This may be caused by incorrect brace nesting elsewhere in this file."},
		{files(".terraform.lock.hcl", "provider \"a/b/c/d\" {}\nprovider {}\n"), `{"dir": ".", "provider": "a/b", "key": "version"}`, "error: .terraform.lock.hcl:2: Missing address for provider: All provider blocks must have 1 labels (address)."},
	} {
		if got := read(t, c.spec, c.fs...); got != c.want {
			t.Errorf("%s over %s: got %q, want %q", c.spec, c.fs[len(c.fs)-1].Path, got, c.want)
		}
	}
	if got, want := ext.Refusal(t, `{"dir": ".", "module": "a b", "key": "source"}`), `module is "a b"; write the name of a module block`; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// In a JSON file a string that holds ${ or %{ is not literal, though both
// tools read it as written (testdata/generated.txtar): errata does not
// rest a literal on JSON's reading of a template. One without them is.
func TestAJSONStringWithATemplateIsNotLiteral(t *testing.T) {
	main := accepttest.File("main.tf", "variable \"v\" {}\n")
	for data, want := range map[string]string{
		`{"v": "${\"x\"}"}`: `terraform.tfvars.json:1="${\"x\"}" (not literal)`,
		`{"v": "%{if a}"}`:  `terraform.tfvars.json:1="%{if a}" (not literal)`,
		`{"v": "$x{}"}`:     `terraform.tfvars.json:1=$x{}`,
	} {
		if got := read(t, `{"dir": ".", "variable": "v"}`, main, accepttest.File("terraform.tfvars.json", data)); got != want {
			t.Errorf("%s: got %q, want %q", data, got, want)
		}
	}
}

// A short version reads as Terraform reads it (writtenOut): written out
// to three numbers bare and after =, <= and >, as is in the other
// comparators, and a ~> of one number not literal where hashicorp/go-version
// reads it, as a lower bound alone, though a provider's go-versions reads
// it as RubyGems does. Planted breaks: writtenOut padding after >=;
// threeNumbers adding one zero only; versions leaving required_version
// out; coreReader's ~> test passing a ~> of one number.
func TestAShortVersionIsWrittenOut(t *testing.T) {
	tf := `terraform {
  required_version = "1.14"
  required_providers {
    a = { source = "x/a", version = "= 1.2" }
    b = { source = "x/b", version = ">= 1.2, <= 2, > 1, < 3.1, != 1.5, ~> 1" }
    c = { source = "x/c", version = "v1.2.3, 1.2-beta" }
  }
}
terraform {
  required_version = "~> 1"
}
module "m" {
  source  = "x/m/aws"
  version = "~> 1.2"
}
module "n" {
  source  = "x/n/aws"
  version = "~> 2"
}
`
	lock := `provider "registry.terraform.io/x/a" {
  version     = "1.2"
  constraints = "1"
}
`
	fs := files("m/main.tf", tf, "m/.terraform.lock.hcl", lock)
	for spec, want := range map[string]string{
		`{"dir": "m", "key": "required_version"}`:               "m/main.tf:2=1.14.0\nm/main.tf:10=~> 1 (not literal)",
		`{"dir": "m", "provider": "x/a", "key": "constraint"}`:  "m/main.tf:4== 1.2.0",
		`{"dir": "m", "provider": "x/b", "key": "constraint"}`:  "m/main.tf:5=>= 1.2, <= 2.0.0, > 1.0.0, < 3.1, != 1.5, ~> 1",
		`{"dir": "m", "provider": "x/c", "key": "constraint"}`:  "m/main.tf:6=v1.2.3, 1.2-beta",
		`{"dir": "m", "module": "m", "key": "version"}`:         "m/main.tf:14=~> 1.2",
		`{"dir": "m", "module": "n", "key": "version"}`:         "m/main.tf:18=~> 2 (not literal)",
		`{"dir": "m", "provider": "x/a", "key": "version"}`:     "m/.terraform.lock.hcl:2=1.2.0",
		`{"dir": "m", "provider": "x/a", "key": "constraints"}`: "m/.terraform.lock.hcl:3=1.0.0",
	} {
		if got := read(t, spec, fs...); got != want {
			t.Errorf("%s: got %q, want %q", spec, got, want)
		}
	}
}
