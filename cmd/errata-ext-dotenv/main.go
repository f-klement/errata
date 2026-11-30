// Command errata-ext-dotenv is errata's dotenv extractor plugin: errata runs
// it once for each request of plugin protocol 1, with the request on stdin,
// and reads the reply from stdout (docs/plugin-protocol.md). The kind it
// provides is internal/ext/dotenv's.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/dotenv"
)

func main() { os.Exit(dotenv.Main(os.Stdin, os.Stdout, os.Stderr)) }
