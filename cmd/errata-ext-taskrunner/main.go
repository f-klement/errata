// Command errata-ext-taskrunner is errata's task runner extractor plugin,
// speaking plugin protocol 1 (docs/plugin-protocol.md) for the kind
// internal/ext/taskrunner provides: the variables of a justfile, a
// Taskfile and a build.ninja.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/taskrunner"
)

func main() { os.Exit(taskrunner.Main(os.Stdin, os.Stdout, os.Stderr)) }
