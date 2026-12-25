// Command errata-ext-helmfile is errata's Helmfile extractor plugin,
// speaking plugin protocol 1 (docs/plugin-protocol.md) for the kind
// internal/ext/helmfile provides: the releases, repositories and
// environments of a Helmfile state file.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/helmfile"
)

func main() { os.Exit(helmfile.Main(os.Stdin, os.Stdout, os.Stderr)) }
