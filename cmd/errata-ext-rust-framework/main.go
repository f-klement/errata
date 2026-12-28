// Command errata-ext-rust-framework is errata's Rust framework
// configuration plugin: errata runs it once for each request of plugin
// protocol 3, with the request on stdin, and reads the reply from stdout
// (docs/plugin-protocol.md). The kind it provides is
// internal/ext/rust-framework's.
package main

import (
	"os"

	rustframework "github.com/f-klement/errata/internal/ext/rust-framework"
)

func main() { os.Exit(rustframework.Main(os.Stdin, os.Stdout, os.Stderr)) }
