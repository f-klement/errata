// Command errata-ext-python-framework is errata's Python framework settings
// extractor plugin, speaking plugin protocol 7 (docs/plugin-protocol.md) for
// the kind internal/ext/python-framework provides: the settings Django,
// Flask, pydantic-settings and Celery read from Python modules, read as
// literal data and never run.
package main

import (
	"os"

	pyframework "github.com/f-klement/errata/internal/ext/python-framework"
)

func main() { os.Exit(pyframework.Main(os.Stdin, os.Stdout, os.Stderr)) }
