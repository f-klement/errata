// Command errata-ext-azure-pipelines is errata's Azure Pipelines
// extractor plugin: errata runs it once for each request of plugin
// protocol 3, with the request on stdin, and reads the reply from stdout
// (docs/plugin-protocol.md). The kind it provides is
// internal/ext/azure-pipelines's.
package main

import (
	"os"

	azurepipelines "github.com/f-klement/errata/internal/ext/azure-pipelines"
)

func main() { os.Exit(azurepipelines.Main(os.Stdin, os.Stdout, os.Stderr)) }
