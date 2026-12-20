package truenas

import "slices"

// Methods are the middleware's methods a read may call, the read list:
// each one returns state and changes none. An object that names a method
// off it is refused when the config loads, naming the list. The list is
// this plugin's, not the protocol's: a method joins it in a release of
// the plugin, after a person has read in the middleware's source that it
// changes nothing, and the lock's pin of that release is what lets a
// repository call it.
//
// system.version returns the release the host runs, as a JSON string.
var Methods = []string{"system.version"}

// isMethod reports whether m is on the read list.
func isMethod(m string) bool { return slices.Contains(Methods, m) }
