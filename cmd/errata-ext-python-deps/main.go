// Command errata-ext-python-deps is errata's Python package manifest
// plugin: errata runs it once for each request of plugin protocol 1, with
// the request on stdin, and reads the reply from stdout
// (docs/plugin-protocol.md). The kind it provides is
// internal/ext/python-deps's.
package main

import (
	"os"

	pythondeps "github.com/f-klement/errata/internal/ext/python-deps"
)

func main() { os.Exit(pythondeps.Main(os.Stdin, os.Stdout, os.Stderr)) }
