// Command errata-ext-jvm is errata's JVM application configuration plugin,
// speaking plugin protocol 3 (docs/plugin-protocol.md) for the kind
// internal/ext/jvm provides: a Spring Boot property under a profile set,
// and a Logback or Log4j 2 logger's level and appenders and an appender's
// file.
package main

import (
	"os"

	"github.com/f-klement/errata/internal/ext/jvm"
)

func main() { os.Exit(jvm.Main(os.Stdin, os.Stdout, os.Stderr)) }
