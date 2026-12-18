// Command errata-ext-firewall is errata's firewall ruleset extractor plugin,
// speaking plugin protocol 1 (docs/plugin-protocol.md) for the kind
// internal/ext/firewall provides.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/firewall"
)

func main() { os.Exit(firewall.Main(os.Stdin, os.Stdout, os.Stderr)) }
