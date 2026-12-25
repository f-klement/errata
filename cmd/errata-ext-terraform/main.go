// Command errata-ext-terraform is errata's Terraform and OpenTofu
// extractor plugin, speaking plugin protocol 3 (docs/plugin-protocol.md)
// for the kind internal/ext/terraform provides: the provider versions a
// lock file pins, required_providers, module calls, required_version, the
// backend, and the value a variable takes from its default and the
// tfvars files.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/terraform"
)

func main() { os.Exit(terraform.Main(os.Stdin, os.Stdout, os.Stderr)) }
