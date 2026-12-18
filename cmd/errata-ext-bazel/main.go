// Command errata-ext-bazel is errata's Bazel extractor plugin, speaking
// plugin protocol 1 (docs/plugin-protocol.md) for the kind
// internal/ext/bazel provides.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/bazel"
)

func main() { os.Exit(bazel.Main(os.Stdin, os.Stdout, os.Stderr)) }
