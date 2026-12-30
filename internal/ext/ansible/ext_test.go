package ansible

import "github.com/f-klement/errata/internal/plugin/accepttest"

// ext is the plugin under test, each reply read as errata reads it.
var ext = accepttest.Plugin{Respond: Respond, Protocol: 3}
