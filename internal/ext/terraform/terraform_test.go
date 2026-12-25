package terraform

import (
	"testing"
)

// Terraform's documentation, Input variables, "Variable definition
// precedence" (developer.hashicorp.com/terraform/language/values/variables),
// lists the sources a variable's value comes from, later ones taking
// precedence over earlier ones:
//
//  1. Environment variables (TF_VAR_name)
//  2. The terraform.tfvars file, if present.
//  3. The terraform.tfvars.json file, if present.
//  4. Any *.auto.tfvars or *.auto.tfvars.json files, processed in lexical
//     order of their filenames.
//  5. Any -var and -var-file options on the command line, in the order
//     they are provided.
//
// Below them all is the variable's default. errata reads the default and
// layers 2 to 4 from the module's directory, and the -var-file arguments
// from var_files; TF_VAR_ and -var are outside its view. Each test below
// adds one layer on top of the ones before it and holds the value to that
// layer's file and line. testdata/oracle.txtar holds what terraform
// console and tofu console made of generated modules.

// The base of the layer tests: a variable with a default, on line 2.
const layerTF = "variable \"region\" {\n  default = \"eu-west-1\"\n}\n"

const regionSpec = `{"dir": "infra", "variable": "region"}`

// Layer 0: the default alone.
func TestLayerDefault(t *testing.T) {
	got := read(t, regionSpec, files("infra/main.tf", layerTF)...)
	if want := "infra/main.tf:2=eu-west-1"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// Layer 2: terraform.tfvars over the default.
func TestLayerTerraformTfvars(t *testing.T) {
	got := read(t, regionSpec, files("infra/main.tf", layerTF, "infra/terraform.tfvars", "# a\nregion = \"us-east-1\"\n")...)
	if want := "infra/terraform.tfvars:2=us-east-1"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// Layer 3: terraform.tfvars.json over terraform.tfvars, whichever order
// the request sends them in.
func TestLayerTerraformTfvarsJSON(t *testing.T) {
	got := read(t, regionSpec, files("infra/main.tf", layerTF, "infra/terraform.tfvars.json", "{\n  \"region\": \"ap-south-1\"\n}\n",
		"infra/terraform.tfvars", "region = \"us-east-1\"\n")...)
	if want := "infra/terraform.tfvars.json:2=ap-south-1"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// Layer 4: the auto files over terraform.tfvars.json, in the order of
// their names' bytes, .auto.tfvars and .auto.tfvars.json together: b
// after a.json, and Z before both, since upper case sorts first.
func TestLayerAutoFilesInLexicalOrder(t *testing.T) {
	got := read(t, regionSpec, files("infra/main.tf", layerTF, "infra/terraform.tfvars.json", `{"region": "ap-south-1"}`,
		"infra/b.auto.tfvars", "region = \"from-b\"\n",
		"infra/a.auto.tfvars.json", `{"region": "from-a"}`,
		"infra/Z.auto.tfvars", "region = \"from-Z\"\n")...)
	if want := "infra/b.auto.tfvars:1=from-b"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// Layer 5: each var file over the auto files, the later over the
// earlier, in the order the entry lists them, relative to dir.
func TestLayerVarFilesInTheirOrder(t *testing.T) {
	spec := `{"dir": "infra", "variable": "region", "var_files": ["envs/prod.tfvars", "envs/last.tfvars.json"]}`
	fs := files("infra/main.tf", layerTF, "infra/z.auto.tfvars", "region = \"auto\"\n",
		"infra/envs/prod.tfvars", "\nregion = \"prod\"\n", "infra/envs/last.tfvars.json", `{"other": 1}`)
	if got, want := read(t, spec, fs...), "infra/envs/prod.tfvars:2=prod"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	spec = `{"dir": "infra", "variable": "region", "var_files": ["envs/last.tfvars.json", "envs/prod.tfvars"]}`
	fs[len(fs)-1].Data = []byte(`{"region": "last"}`)
	if got, want := read(t, spec, fs...), "infra/envs/prod.tfvars:2=prod"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// OpenTofu reads main.tofu in place of main.tf, and Terraform reads
// main.tf alone; an entry that names no tool is refused, since the two
// read different modules.
func TestATofuFileReplacesTheTfFileOfItsName(t *testing.T) {
	fs := files("infra/main.tf", layerTF, "infra/main.tofu", "variable \"region\" {\n\n  default = \"tofu-1\"\n}\n")
	if got, want := read(t, `{"dir": "infra", "variable": "region", "tool": "opentofu"}`, fs...), "infra/main.tofu:3=tofu-1"; got != want {
		t.Errorf("opentofu: got %q, want %q", got, want)
	}
	if got, want := read(t, `{"dir": "infra", "variable": "region", "tool": "terraform"}`, fs...), "infra/main.tf:2=eu-west-1"; got != want {
		t.Errorf("terraform: got %q, want %q", got, want)
	}
	if got, want := read(t, regionSpec, fs...), "error: infra/main.tofu: OpenTofu reads it and Terraform does not; set tool to terraform or opentofu"; got != want {
		t.Errorf("no tool: got %q, want %q", got, want)
	}
}
