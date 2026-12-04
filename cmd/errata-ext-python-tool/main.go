// Command errata-ext-python-tool is errata's Python tool configuration
// plugin: errata runs it once for each request of plugin protocol 1, with
// the request on stdin, and reads the reply from stdout
// (docs/plugin-protocol.md). The kind it provides is
// internal/ext/python-tool's.
package main

import (
	"os"

	pythontool "github.com/f-klement/errata/internal/ext/python-tool"
)

func main() { os.Exit(pythontool.Main(os.Stdin, os.Stdout, os.Stderr)) }
