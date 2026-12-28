// Command errata-ext-dockerbuild is errata's Docker build configs extractor
// plugin, speaking plugin protocol 3 (docs/plugin-protocol.md) for the kind
// internal/ext/dockerbuild provides.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/dockerbuild"
)

func main() { os.Exit(dockerbuild.Main(os.Stdin, os.Stdout, os.Stderr)) }
