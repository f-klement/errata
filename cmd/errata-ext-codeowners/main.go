// Command errata-ext-codeowners is errata's CODEOWNERS extractor plugin,
// speaking plugin protocol 3 (docs/plugin-protocol.md) for the kind
// internal/ext/codeowners provides.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/codeowners"
)

func main() { os.Exit(codeowners.Main(os.Stdin, os.Stdout, os.Stderr)) }
