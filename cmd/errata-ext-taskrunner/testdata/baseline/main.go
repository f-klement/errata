// Command baseline is what the taskrunner plugin may link of the packages that
// reach out of a request, and no more: it reads stdin, decodes JSON, writes
// stdout and stderr, exits with os.Exit and imports path/filepath, as core
// does. TestTheExecutableLinksNothingThatReachesOut builds it with the
// plugin and holds the two to the same functions of those packages. It is
// built by the toolchain that builds the plugin, so a Go release that
// changes what every program links changes both alike, and the test needs
// no edit on a toolchain bump. Add nothing here that the plugin does not
// do: what this program links, the plugin may link.
package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
)

var sep = filepath.Separator

func main() {
	b, _ := io.ReadAll(os.Stdin)
	var v any
	if json.Unmarshal(b, &v) != nil {
		// Write, not WriteString: the plugin links no WriteString, and
		// Go 1.26 links one for this call in a build without inlining.
		_, _ = os.Stderr.Write([]byte("not JSON\n"))
		os.Exit(1)
	}
	out, _ := json.Marshal(v)
	_, _ = os.Stdout.Write(out)
	_ = sep
	os.Exit(0)
}
