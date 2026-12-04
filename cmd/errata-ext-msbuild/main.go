// Command errata-ext-msbuild is errata's MSBuild extractor plugin, speaking plugin
// protocol 3 (docs/plugin-protocol.md) for the kind internal/ext/msbuild provides.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/msbuild"
)

func main() { os.Exit(msbuild.Main(os.Stdin, os.Stdout, os.Stderr)) }
