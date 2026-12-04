//go:build mutation

package kubernetes

// Gremlins builds the tests with the mutation tag (.gremlins.yaml), and the
// watchdog stops a test binary whose heap passes the cap, so a mutant that
// makes a test allocate without limit is killed instead of the whole run.
import _ "github.com/f-klement/errata/internal/heapcap"

// underMutation is true under the mutation tag, whose heap cap a test of a
// render past the heap bound would pass.
const underMutation = true
