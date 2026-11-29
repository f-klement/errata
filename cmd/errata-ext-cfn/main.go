// Command errata-ext-cfn is errata's CloudFormation extractor plugin: errata
// runs it once for each request of plugin protocol 1, with the request on
// stdin, and reads the reply from stdout (docs/plugin-protocol.md). The kind
// it provides is internal/ext/cfn's.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/cfn"
)

func main() { os.Exit(cfn.Main(os.Stdin, os.Stdout, os.Stderr)) }
