// Command errata-ext-gradle is errata's Gradle extractor plugin, speaking
// plugin protocol 8 (docs/plugin-protocol.md) for the kind
// internal/ext/gradle provides: what a Gradle build or settings script, or
// a version catalog, declares.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/gradle"
)

func main() { os.Exit(gradle.Main(os.Stdin, os.Stdout, os.Stderr)) }
